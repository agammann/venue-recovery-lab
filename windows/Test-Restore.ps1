#Requires -Version 7.0
$ErrorActionPreference = 'Stop'
$tool = Join-Path $PSScriptRoot 'Restore-VenueFile.ps1'
$source = Join-Path (Split-Path $PSScriptRoot) 'data/events.csv'

function Get-Digest([string] $Path) {
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $bytes = $sha.ComputeHash([IO.File]::ReadAllBytes($Path))
        return [BitConverter]::ToString($bytes).Replace('-', '')
    } finally { $sha.Dispose() }
}

function Test-Run([string] $Name, [int] $Code, [string] $Status, [string[]] $Parameters,
                  [string] $Digest, [switch] $Relative) {
    $start = [Diagnostics.ProcessStartInfo]::new((Get-Process -Id $PID).Path)
    $start.UseShellExecute = $false
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $start.WorkingDirectory = $work
    $cli = @('-NoLogo', '-NoProfile', '-NonInteractive')
    if ($Relative) {
        # Change only the PowerShell location after the child starts.
        $start.Environment['TEST_TOOL'] = $tool
        $start.Environment['TEST_HASH'] = $hash
        $cli += '-Command', 'Set-Location -LiteralPath "./[venue] files" -ErrorAction Stop
            & $env:TEST_TOOL -Backup "./input [1]" -ExpectedSha256 $env:TEST_HASH -Destination "./output [2]"
            exit $LASTEXITCODE'
    } else {
        $cli += '-File', $tool
        $cli += $Parameters
    }
    foreach ($arg in $cli) { $start.ArgumentList.Add($arg) }

    $child = [Diagnostics.Process]::Start($start)
    try {
        $stdout = $child.StandardOutput.ReadToEndAsync()
        $stderr = $child.StandardError.ReadToEndAsync()
        if (!$child.WaitForExit(30000)) {
            $child.Kill()
            throw "$Name timed out"
        }
        $line = $stdout.Result.TrimEnd("`r", "`n")
        if ($child.ExitCode -ne $Code -or $stderr.Result -or $line -notmatch '\A\{[^\r\n]*\}\z') {
            throw "$Name returned $($child.ExitCode) with stdout '$line' and stderr '$($stderr.Result)'"
        }
        $json = ConvertFrom-Json -InputObject $line
        if ($json.status -cne $Status -or ($Digest -and $json.sha256 -ne $Digest) -or
            ($Code -ne 0 -and [string]::IsNullOrWhiteSpace($json.message))) {
            throw "$Name returned unexpected JSON '$line'"
        }
    } finally { $child.Dispose() }
}

$hash = Get-Digest $source
$other = Get-Digest $tool
if ($hash -eq $other) { throw 'Tests need two distinct files.' }

$work = Join-Path ([IO.Path]::GetTempPath()) "restore-$([guid]::NewGuid())"
$null = New-Item -ItemType Directory -Path $work
try {
    $valid = @('-Backup', $source, '-ExpectedSha256', $hash.ToLowerInvariant())
    $wrong = @('-Backup', $source, '-ExpectedSha256', $other)
    $dest = Join-Path $work 'new [1] file'
    $to = @('-Destination', $dest)

    Test-Run 'verify' 0 verified $valid $hash
    Test-Run 'filesystem provider' 0 verified @('-ExpectedSha256', $hash, '-Backup', "FileSystem::$source") $hash
    Test-Run 'wrong hash' 1 mismatch $wrong $hash
    Test-Run 'wrong restore hash' 1 mismatch ($wrong + $to) $hash
    Test-Run 'no arguments' 2 error @()
    Test-Run 'missing backup' 2 error @('-ExpectedSha256', $hash)
    Test-Run 'missing hash' 2 error @('-Backup', $source)
    Test-Run 'short hash' 2 error @('-Backup', $source, '-ExpectedSha256', $hash.Substring(1))
    Test-Run 'nonhex hash' 2 error @('-Backup', $source, '-ExpectedSha256', ('x' + $hash.Substring(1)))
    Test-Run 'unknown option' 2 error ($valid + '-Unknown')
    Test-Run 'stray positional' 2 error ($valid + $dest)
    Test-Run 'help option' 2 error @('-?')
    Test-Run 'duplicate' 2 error ($valid + @('-Backup', $source))
    Test-Run 'missing value' 2 error ($valid + '-Destination')
    Test-Run 'empty destination' 2 error ($valid + @('-Destination', ''))
    Test-Run 'directory input' 2 error @('-Backup', $work, '-ExpectedSha256', $hash)
    Test-Run 'missing input' 2 error @('-Backup', $dest, '-ExpectedSha256', $hash)
    Test-Run 'directory target' 2 error ($valid + @('-Destination', $work))
    Test-Run 'absent parent' 2 error ($valid + @('-Destination', (Join-Path $dest 'child')))
    Test-Run 'provider' 2 error ($valid + @('-Destination', 'Env:INVALID'))
    Test-Run 'stream' 2 error ($valid + @('-Destination', "${dest}:stream"))
    Test-Run 'device' 2 error ($valid + @('-Destination', '\\.\NUL'))
    if ($IsWindows) {
        Test-Run 'reserved name' 2 error ($valid + @('-Destination', (Join-Path $work 'NUL.txt')))
    }
    # A name too long for the filesystem can fail after staging.
    Test-Run 'overlong name' 2 error ($valid + @('-Destination', (Join-Path $work ('a' * 300))))
    if ([IO.Directory]::GetFileSystemEntries($work).Length) { throw 'Unexpected output or staging residue.' }

    Test-Run 'restore' 0 restored ($valid + $to) $hash
    if ((Get-Digest $dest) -ne $hash) { throw 'Restored bytes differ.' }
    Test-Run 'no overwrite' 2 error (@('-Backup', $tool, '-ExpectedSha256', $other) + $to)
    if ((Get-Digest $dest) -ne $hash) { throw 'Existing file changed.' }

    $folder = Join-Path $work '[venue] files'
    $null = [IO.Directory]::CreateDirectory($folder)
    $copy = Join-Path $folder 'input [1]'
    [IO.File]::Copy($source, $copy, $false)
    if (!$IsWindows) {
        $private = [IO.UnixFileMode]::UserRead -bor [IO.UnixFileMode]::UserWrite
        [IO.File]::SetUnixFileMode($copy, $private)
    }
    Test-Run 'literal relative paths' 0 restored -Digest $hash -Relative
    if (!$IsWindows -and [IO.File]::GetUnixFileMode((Join-Path $folder 'output [2]')) -ne $private) {
        throw 'Restored file must be owner-only.'
    }
    if ((Get-Digest (Join-Path $folder 'output [2]')) -ne $hash -or (Get-Digest $copy) -ne $hash) {
        throw 'Relative file contents changed.'
    }
    if ([IO.Directory]::GetFileSystemEntries($work).Length -ne 2 -or
        [IO.Directory]::GetFileSystemEntries($folder).Length -ne 2) { throw 'Unexpected residue.' }
    if ((Get-Digest $source) -ne $hash -or (Get-Digest $tool) -ne $other) { throw 'Input changed.' }
} finally {
    [IO.Directory]::Delete($work, $true)
}
"PASS using $source and $tool"
