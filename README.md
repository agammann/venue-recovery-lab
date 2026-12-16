# Venue Recovery Lab

[![Recovery drills](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml/badge.svg?branch=main)](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml)

A backup can be corrupt. A snapshot task can finish while the VM still has the wrong settings. These two independent drills check the state **after** recovery and show what to do when it differs from the target.

| Pick a drill | What went wrong | What counts as recovery |
| --- | --- | --- |
| [Schedule restore](#schedule-restore) · PowerShell | Curtain time changed from 20:00 to 03:00. | The file matches its original SHA-256 hash and both show cues are correct. |
| [VM rollback](#vm-rollback) · Go | A resize doubled CPU and memory. | Both values match the baseline. The snapshot and temporary VM are gone. |

**Preview without installing anything** · [Recorded VM result](vsphere/example.json) · [Windows and Linux runs](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml)

## Get the lab

```sh
git clone https://github.com/agammann/venue-recovery-lab.git
cd venue-recovery-lab
```

You can also [download the ZIP](https://github.com/agammann/venue-recovery-lab/archive/refs/heads/main.zip) and extract it. Run the commands below from the folder containing `windows` and `vsphere`. Each drill needs only its own runtime.

## Schedule restore

Use **PowerShell 7** (`pwsh`) with a writable temporary directory. The script creates a fictional *Harbor Lights* schedule and a backup in a new folder. It only modifies its own temporary files.

### Run the checks

```powershell
pwsh -NoProfile -File ./windows/Test-RestoreDrill.ps1
```

Expect `{"status":"passed","cases":3}`. The [tests](windows/Test-RestoreDrill.ps1) cover a valid backup, a corrupted backup and a failure while parsing the restored file.

### Inspect a successful restore

```powershell
$run = pwsh -NoProfile -File ./windows/Invoke-RestoreDrill.ps1 | ConvertFrom-Json
$run | Select-Object status, event, cues, backupVerified, restored
$run.finalHash -eq $run.originalHash
```

Look for `restored`, the event *Harbor Lights*, and the cues `19:00 Doors` and `20:00 Curtain`. Both flags and the last comparison should be `True`.

The [script](windows/Invoke-RestoreDrill.ps1) hashes the original file before changing it. It checks the backup and a staged copy, replaces the schedule, then reads the file again. It reports success only after checking the hash, event, cue order and cleanup.

### Try a corrupt backup

This command deliberately returns **exit 1**. The drill should refuse to replace the schedule.

```powershell
$bad = pwsh -NoProfile -File ./windows/Invoke-RestoreDrill.ps1 -CorruptBackup | ConvertFrom-Json
$LASTEXITCODE
$bad | Select-Object status, backupVerified, restored
$bad.finalHash -eq $bad.driftHash
```

A status of `rejected` with both flags set to `False` is correct here. The final comparison should be `True` because the live file still contains the changed schedule. The operator would need another verified copy.

| Exit from `Invoke-RestoreDrill.ps1` | Interpretation |
| ---: | --- |
| 0 | The restored bytes and schedule match the original. |
| 1 | The deliberately corrupted backup was rejected. The schedule still needs recovery. |
| 2 | An unexpected check, file operation or cleanup failed. Treat the restore as unconfirmed. Check temporary folder access and rerun the three tests. |

The backup shares a disk with the source. This exercise tests file recovery and cannot demonstrate recovery from a lost disk.

## VM rollback

Use **Go 1.25+**. The first run downloads the [pinned dependencies](vsphere/go.mod). The [program](vsphere/main.go) starts a temporary [govmomi VPX simulator](https://github.com/vmware/govmomi/tree/v0.56.2/simulator) on loopback. It requires no vCenter address, credentials or guest OS image.

```sh
go -C vsphere test -count=1 -v ./...
go -C vsphere run .
```

Expect five passing tests followed by JSON with `"ok": true`. Compare your output with [the recorded run](vsphere/example.json).

| JSON field | vCPUs | Memory (MB) |
| --- | ---: | ---: |
| `baseline` | 2 | 4096 |
| `changed` | 4 | 8192 |
| `after_snapshot_revert` | 4 | 8192 |
| `restored` | 2 | 4096 |

**Why are the middle rows identical?** In govmomi v0.56.2, the snapshot revert task finishes but the simulated VM keeps the resized hardware. The program records that observation, calls `Reconfigure` and reads both settings again. The report credits `explicit_reconfigure` for restoring the resources.

Check `snapshot.removal_verified` and `vm_removal_verified` as well. Both should be `true`. Any mismatch or cleanup error makes the program exit unsuccessfully. The Windows Server guest identifier is metadata. The simulator never boots Windows.

## How the checks catch mistakes

- The [lifecycle test](vsphere/main_test.go) runs with different resource values from the CLI example. Replaying the saved output would fail.
- The [snapshot tests](vsphere/revert_test.go) check the order of the actual SDK requests and the identity of the snapshot. One test restores CPU but leaves memory doubled. It requires a rollback error and successful cleanup.
- The [workflow](.github/workflows/recovery.yml) runs the PowerShell drill on Windows Server 2022 and the VM drill on Ubuntu. The Linux job checks the module, runs `go vet` and the tests, then compares the JSON with the recorded example. If a dependency update changes that result, inspect the intermediate settings before updating the example.
