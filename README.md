# Venue recovery checks

[![Recovery checks](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml/badge.svg?branch=main)](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml)

Can you trust a recovered concert calendar? The [sample restore](#try-a-file-restore) compares the [16 concert listings](data/events.csv) with their [saved checksum](data/events.csv.sha256). Change a single byte and the [restore script](windows/Restore-VenueFile.ps1) stops before writing a new copy.

**[Try a calendar recovery](https://project-demos.alx21.chatgpt.site/venue-recovery-lab/)** · [Demo source](https://github.com/agammann/venue-recovery-lab/blob/main/docs/try-it.html)

| Task | What you need | Result |
| --- | --- | --- |
| [Verify or recover a file](#recover-your-own-file) | PowerShell 7.4+, a backup and a trusted SHA-256 | Check the backup or write a verified copy to a new path. |
| [Check a VM after recovery](#check-a-vm-after-recovery) | Go 1.25+, read access to vCenter and the VM’s inventory path | Capture a baseline and find configuration changes after a restore. |

[Download the ZIP](https://github.com/agammann/venue-recovery-lab/archive/refs/heads/main.zip) and extract it, or clone the repository. Start in the folder containing `windows` and `vsphere`. The two tools run independently.

## Try a file restore

The repository includes [16 Spokane Arena concert listings](data/events.csv) from the district’s [2015 Year End Report](https://www.spokanepfd.org/documents/2015yer.pdf#page=22). This is a historical calendar. The [source notes](data/README.md) explain how to reproduce the file.

In PowerShell 7.4 or later, run the following commands from the project root.

```powershell
$hash = ((Get-Content -LiteralPath ./data/events.csv.sha256 -Raw) -split '\s+')[0]
$target = Join-Path ([IO.Path]::GetTempPath()) ("concerts-" + [guid]::NewGuid() + ".csv")
pwsh -NoProfile -File ./windows/Restore-VenueFile.ps1 -Backup ./data/events.csv -ExpectedSha256 $hash -Destination $target
if ($LASTEXITCODE -ne 0) { throw 'Recovery failed' }
Get-FileHash -LiteralPath $target -Algorithm SHA256
Import-Csv -LiteralPath $target | Format-Table
```

The recovered copy stays at `$target`. Its digest should match `$hash`. A checksum shipped alongside a file can detect accidental damage. Anyone able to edit both could replace both.

## Recover your own file

Record the SHA-256 when you know the **original** is good and keep it separately from the backup. For example, run `(Get-FileHash -LiteralPath $original -Algorithm SHA256).Hash` before archiving a schedule or ticketing export. If the original is already unavailable, use a trusted backup catalog. Hashing a suspect copy and using that same hash as the expected value cannot detect earlier damage.

```powershell
$backup = Read-Host 'Path to the backup file'
$hash = Read-Host 'SHA-256 from the trusted record'
pwsh -NoProfile -File ./windows/Restore-VenueFile.ps1 -Backup $backup -ExpectedSha256 $hash
if ($LASTEXITCODE -ne 0) { throw 'Choose another backup or check the trusted hash' }

$target = Read-Host 'New filename in an existing private directory'
pwsh -NoProfile -File ./windows/Restore-VenueFile.ps1 -Backup $backup -ExpectedSha256 $hash -Destination $target
```

The [file tool](windows/Restore-VenueFile.ps1) checks the source, verifies a staged copy in the destination directory, moves it into place without overwriting existing files, and verifies the final file. Use a regular file as the backup and a private directory you control outside the checkout as the destination. The tool rejects symbolic links and reparse points as backup files. If the final check fails after publication, it leaves the new file for inspection. Inspect the recovered file with its application before returning it to service. On Unix, the staged and published copy defaults to owner-only access (0600), subject to the process umask. The check covers file contents only. It cannot recover permissions, prove a database is consistent or replace an off-site backup.

| Exit | Meaning |
| ---: | --- |
| 0 | Verification or recovery succeeded. |
| 1 | Checksum mismatch. Investigate the source and trusted digest. |
| 2 | Invalid input or operational failure. Check paths, permissions and whether the destination already exists. |

## Check a VM after recovery

The [Go client](vsphere/main.go) reads one VM from vCenter through [govmomi](https://github.com/vmware/govmomi/tree/v0.56.2). Capture a baseline **before** a planned change. After you recover the VM through your normal process, run verification against that same baseline. The client has no rollback or reconfiguration command.

Use a read-only account with visibility of the VM, its parent inventory and the requested configuration. The client requires HTTPS with a trusted certificate and the exact `/sdk` endpoint. Use a full inventory path containing `/vm/`, including the datacenter and any folders. Wildcards, templates and direct ESXi connections are unsupported.

### Build once

From the repository root in PowerShell 7.4 or later, with Go 1.25 or later installed, run the following commands. The build downloads the [pinned modules](vsphere/go.mod).

```powershell
Push-Location ./vsphere
try {
    $exe = $IsWindows ? 'venue-check.exe' : 'venue-check'
    go build -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'Build failed' }
    $check = Join-Path $PWD.Path $exe
} finally {
    Pop-Location
}
```

### Capture, then verify

Use a local terminal on a trusted computer. Choose a new JSON filename in an existing private directory outside this repository. The baseline contains infrastructure identifiers. Keep it private and protected against edits.

```powershell
$env:VCENTER_URL = Read-Host 'Trusted vCenter HTTPS URL ending in /sdk'
$env:VCENTER_USERNAME = Read-Host 'Read-only vCenter username'
$vm = Read-Host 'Absolute VM inventory path'
$baseline = Read-Host 'Absolute path to the baseline JSON file'

function Invoke-VenueCheck {
    param([ValidateSet('capture', 'verify')][string]$Mode)
    try {
        $env:VCENTER_PASSWORD = Read-Host 'vCenter password' -MaskInput
        & $check $Mode -vm $vm -baseline $baseline
    } finally {
        Remove-Item Env:VCENTER_PASSWORD -ErrorAction SilentlyContinue
    }
}

Invoke-VenueCheck capture
```

Capture refuses to overwrite an existing file. Save the baseline until the recovery check is complete. Run the next command **after** recovery in the same shell. If you start a new session, set `$check` to the built executable and repeat the setup above without the capture command.

```powershell
Invoke-VenueCheck verify
$LASTEXITCODE
```

| Exit | JSON status | What to do |
| ---: | --- | --- |
| 0 | `ok` | Capture wrote a baseline, or verification found no differences. |
| 1 | `drift` | Review the listed changes to guest OS identifier, vCPU count, memory or power state. |
| 2 | `error` | Check the input, vCenter connection, permissions and identity. The check is inconclusive. |

A changed inventory path, vCenter instance UUID or VM instance UUID prevents comparison. A restore into a new VM may therefore need a separate review. Matching settings alone cannot establish that the guest boots, the data is current or the application is serving traffic.

## Run the checks

```powershell
pwsh -NoProfile -File ./windows/Test-Restore.ps1
go -C vsphere vet ./...
go -C vsphere test -count=1 ./...
```

[GitHub Actions](.github/workflows/recovery.yml) restores the calendar on Windows Server and Ubuntu. The Go tests cover command validation, baseline handling, identity checks and change detection offline. A live end-to-end check requires your own vCenter and a baseline from the same VM.
