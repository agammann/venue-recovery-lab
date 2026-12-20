# Omit -Destination to verify only.
$ErrorActionPreference = 'Stop'
$usage = 'Supply -Backup, -ExpectedSha256 (64 hex digits) and optionally -Destination.'

function Resolve-FilePath([string] $Path) {
    $Path = $Path -replace '^(?:Microsoft\.PowerShell\.Core\\)?FileSystem::', ''
    if ([string]::IsNullOrWhiteSpace($Path) -or $Path -match '[\\/]\z' -or
        $Path -match '^[\\/]+(?:\.|\?{1,2})[\\/]' -or
        ($Path -replace '^[\w-]+:(?=[\\/])', '') -match ':') {
        throw 'Invalid file path'
    }

    $provider = $drive = $null
    $full = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath(
        $Path, [ref] $provider, [ref] $drive)
    if ($provider.Name -ne 'FileSystem' -or ![IO.Path]::IsPathFullyQualified($full)) {
        throw 'Invalid filesystem path'
    }
    if ($IsWindows) {
        foreach ($name in @($Path, $full)) {
            if ($name -match '^[\\/]+(?:\.|\?{1,2})[\\/]' -or
                ($name -replace '^[\w-]+:(?=[\\/])', '') -match '[:*?"<>|\x00-\x1f]') {
                throw 'Invalid Windows path'
            }
            foreach ($part in $name -split '[\\/]') {
                if ($part -in '.', '..') { continue }
                if ($part -match '[ .]\z|^(?:CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|(?:COM|LPT)[0-9¹²³]) *(?:\.|$)') {
                    throw 'Invalid Windows name'
                }
            }
        }
    }
    return $full
}

function Test-Bytes([string] $Path, [string] $Expected, [string] $Label) {
    $hash = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
    if (!$hash) { throw 'Cannot hash file' }
    if ($hash -ne $Expected) {
        return @{ status = 'mismatch'; sha256 = $hash; message = "$Label SHA256 differs. Check the backup and trusted hash." }
    }
}

function Invoke-VenueRestore {
    param(
        [string] $Backup,
        [string] $ExpectedSha256,
        [string] $Destination
    )
    $restore = $PSBoundParameters.ContainsKey('Destination')
    $stage = $null
    try {
        $problem = $usage
        if ($args.Count -or
            [string]::IsNullOrWhiteSpace($Backup) -or
            $ExpectedSha256 -cnotmatch '\A[0-9a-fA-F]{64}\z') {
            throw $problem
        }

        $problem = 'Choose an existing, readable regular file for -Backup.'
        $source = Resolve-FilePath $Backup
        $item = Get-Item -LiteralPath $source -Force
        if ($item -isnot [IO.FileInfo] -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
            (!$IsWindows -and $item.UnixStat.ItemType -ne 'File')) {
            throw $problem
        }

        if ($restore) {
            $problem = 'Choose a new file for -Destination in an existing directory.'
            $target = Resolve-FilePath $Destination
            $folder = [IO.Path]::GetDirectoryName($target)
            if (![IO.Directory]::Exists($folder) -or [IO.File]::Exists($target) -or [IO.Directory]::Exists($target)) {
                throw $problem
            }
        }

        $problem = 'Cannot read -Backup. Check read access.'
        $result = Test-Bytes $source $ExpectedSha256 'Backup'
        if (!$result -and $restore) {
            $problem = 'Cannot stage the copy. Check permissions and free space.'
            $candidate = [IO.Path]::Combine($folder, ".restore-$([guid]::NewGuid()).tmp")
            $options = [IO.FileStreamOptions]::new()
            $options.Mode = [IO.FileMode]::CreateNew
            $options.Access = [IO.FileAccess]::Write
            $options.Share = [IO.FileShare]::None
            if (!$IsWindows) {
                $options.UnixCreateMode = [IO.UnixFileMode]::UserRead -bor [IO.UnixFileMode]::UserWrite
            }
            $output = [IO.File]::Open($candidate, $options)
            $stage = $candidate  # Only a successful CreateNew confers ownership.
            try {
                $reader = [IO.File]::OpenRead($source)
                try { $reader.CopyTo($output) } finally { $reader.Dispose() }
            } finally {
                $output.Dispose()
            }

            $problem = 'Cannot verify the staged copy. Check read access.'
            $result = Test-Bytes $stage $ExpectedSha256 'Staged copy'
            if (!$result) {
                $problem = 'Cannot publish. Check write access and choose an unused destination.'
                [IO.File]::Move($stage, $target, $false)
                $stage = $null
                $problem = 'File published but unreadable. Check -Destination before use.'
                $result = Test-Bytes $target $ExpectedSha256 'Published file'
            }
        }
        if (!$result) {
            $status = if ($restore) { 'restored' } else { 'verified' }
            $result = @{ status = $status; sha256 = $ExpectedSha256.ToLowerInvariant() }
        }
    } catch {
        $result = @{ status = 'error'; message = $problem }
    } finally {
        if ($stage) {
            try { [IO.File]::Delete($stage) } catch {
                $result = @{ status = 'error'; message = 'Staging cleanup failed. Check destination directory permissions.' }
            }
        }
    }
    return $result
}

# Bind here so missing values and duplicate parameters also produce JSON.
try {
    # Require an explicit option name for every value, especially the destination.
    for ($i = 0; $i -lt $args.Count; $i += 2) {
        if ($args[$i] -notin '-Backup', '-ExpectedSha256', '-Destination') { throw $usage }
    }
    $result = Invoke-VenueRestore @args
} catch {
    $result = @{ status = 'error'; message = $usage }
}

ConvertTo-Json -InputObject $result -Compress
switch ($result.status) {
    'error'    { exit 2 }
    'mismatch' { exit 1 }
    default    { exit 0 }
}
