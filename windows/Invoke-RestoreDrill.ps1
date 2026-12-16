param([switch]$CorruptBackup)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Get-ScheduleHash([string]$Path) {
    (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
}

$result = [ordered]@{
    platform = $PSVersionTable.Platform
    powershell = $PSVersionTable.PSVersion.ToString()
    status = 'error'
    originalHash = $null
    driftHash = $null
    driftDetected = $false
    backupHash = $null
    backupVerified = $false
    restored = $false
    finalHash = $null
    event = $null
    cues = $null
}
$root = $null
$code = 2
try {
    $name = 'restore-drill-' + [guid]::NewGuid().ToString('N')
    $root = New-Item -ItemType Directory -Path ([IO.Path]::GetTempPath()) -Name $name
    $live = Join-Path $root.FullName 'schedule.json'
    $folder = $root.CreateSubdirectory('backup')
    $backup = Join-Path $folder.FullName 'schedule.json'
    $stage = Join-Path $root.FullName 'candidate.json'

    $schedule = '{"event":"Harbor Lights","cues":["19:00 Doors","20:00 Curtain"]}'
    [IO.File]::WriteAllText($live, $schedule)
    $result.originalHash = Get-ScheduleHash $live
    [IO.File]::Copy($live, $backup)

    [IO.File]::WriteAllText($live, $schedule.Replace('20:00', '03:00'))
    $result.driftHash = Get-ScheduleHash $live
    $result.driftDetected = $result.driftHash -ne $result.originalHash
    if (!$result.driftDetected) { throw 'Expected drift' }

    if ($CorruptBackup) { [IO.File]::WriteAllText($backup, '{}') }
    $result.backupHash = Get-ScheduleHash $backup
    $result.backupVerified = $result.backupHash -eq $result.originalHash

    if (!$result.backupVerified) {
        $result.finalHash = Get-ScheduleHash $live
        if (!$CorruptBackup -or $result.finalHash -ne $result.driftHash) {
            throw 'Unexpected integrity failure'
        }
        $result.status = 'rejected'
        $code = 1
    } else {
        if ($CorruptBackup) { throw 'Corruption went undetected' }
        # Verify the staged bytes before replacing the live file on the same volume.
        [IO.File]::Copy($backup, $stage)
        if ((Get-ScheduleHash $stage) -ne $result.originalHash) { throw 'Invalid candidate' }
        [IO.File]::Move($stage, $live, $true)
        $result.restored = $true

        $result.finalHash = Get-ScheduleHash $live
        $show = [IO.File]::ReadAllText($live) | ConvertFrom-Json
        if ($result.finalHash -ne $result.originalHash -or
            $show.event -cne 'Harbor Lights' -or $show.cues.Count -ne 2 -or
            $show.cues[0] -cne '19:00 Doors' -or $show.cues[1] -cne '20:00 Curtain') {
            throw 'Invalid restored schedule'
        }
        $result.event = $show.event
        $result.cues = $show.cues
        $result.status = 'restored'
        $code = 0
    }
} catch {
    $code = 2
} finally {
    if ($null -ne $root) {
        try { $root.Delete($true) } catch { $code = 2 }
    }
}
if ($code -eq 2) { $result.status = 'error' }
$result | ConvertTo-Json -Compress
exit $code
