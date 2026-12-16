Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$pwsh = Join-Path $PSHOME ($IsWindows ? 'pwsh.exe' : 'pwsh')
$drill = Join-Path $PSScriptRoot 'Invoke-RestoreDrill.ps1'

function Get-ExpectedHash([string]$Text) {
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $bytes = $sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($Text))
        [BitConverter]::ToString($bytes).Replace('-', '')
    } finally {
        $sha.Dispose()
    }
}

$original = Get-ExpectedHash '{"event":"Harbor Lights","cues":["19:00 Doors","20:00 Curtain"]}'
$changed = Get-ExpectedHash '{"event":"Harbor Lights","cues":["19:00 Doors","03:00 Curtain"]}'
$bad = Get-ExpectedHash '{}'

foreach ($corrupt in $false, $true) {
    $options = @()
    if ($corrupt) { $options += '-CorruptBackup' }
    $lines = @(& $pwsh -NoLogo -NoProfile -NonInteractive -File $drill @options)
    $code = $LASTEXITCODE
    if ($code -ne [int]$corrupt -or $lines.Count -ne 1 -or $lines[0] -cnotmatch '^\{.*\}$') {
        throw "CorruptBackup=$corrupt returned exit $code and $($lines.Count) output lines"
    }

    $actual = $lines[0] | ConvertFrom-Json -AsHashtable
    $expected = @{
        platform = $PSVersionTable.Platform
        powershell = $PSVersionTable.PSVersion.ToString()
        status = $corrupt ? 'rejected' : 'restored'
        originalHash = $original
        driftHash = $changed
        driftDetected = $true
        backupHash = $corrupt ? $bad : $original
        backupVerified = !$corrupt
        restored = !$corrupt
        finalHash = $corrupt ? $changed : $original
        event = $corrupt ? $null : 'Harbor Lights'
        cues = $corrupt ? $null : @('19:00 Doors', '20:00 Curtain')
    }
    if ($actual.Count -ne $expected.Count) { throw 'Unexpected evidence fields' }
    foreach ($key in $expected.Keys) {
        # Compare JSON values so strings cannot pass as booleans or arrays.
        $want = ConvertTo-Json -Compress -InputObject $expected[$key]
        $got = ConvertTo-Json -Compress -InputObject $actual[$key]
        if (!$actual.Contains($key) -or $got -cne $want) {
            throw "CorruptBackup=$corrupt failed check for $key"
        }
    }
}
'{"status":"passed","cases":2}'
exit 0
