# Venue Recovery Lab

[![Recovery drills](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml/badge.svg)](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml)

A show schedule now lists curtain time as 03:00. The approved time was 20:00. Meanwhile, a VM resize needs to be rolled back. How can an operator tell whether either recovery worked?

This lab runs two independent drills. The Windows job checks the actual file contents after a restore. The VMware job reads the VM configuration after a snapshot revert and corrects any remaining difference. Both use fictional data.

| Drill | Where it runs | Proof of recovery |
| --- | --- | --- |
| [Schedule restore](windows/Invoke-RestoreDrill.ps1) | PowerShell 7 on the Windows Server 2022 runner | SHA-256 matches the original and both cues match the approved schedule |
| [VM rollback](vsphere/main.go) | Go with the [govmomi VPX simulator](https://github.com/vmware/govmomi/tree/v0.56.2/simulator) on Linux | Resource values match the baseline and the snapshot and VM are gone after cleanup |

## 1. Recover the schedule

From the repository root, run the following in PowerShell 7. The test compares the JSON and exit codes for a valid and a corrupted backup against independently computed expectations. It also forces a failure when parsing the restored file. The drill reports `restored: true` only after verification and cleanup both succeed.

```powershell
pwsh -NoProfile -File ./windows/Test-RestoreDrill.ps1
pwsh -NoProfile -File ./windows/Invoke-RestoreDrill.ps1
pwsh -NoProfile -File ./windows/Invoke-RestoreDrill.ps1 -CorruptBackup
```

The script creates a new temporary directory and backs up a fictional *Harbor Lights* schedule before changing the curtain time. It verifies the backup and a staged copy before replacing the schedule. It then reads the file again and checks the event, both cue times and the original hash. It removes its working directory when the run ends.

| Exit | Status | What to check |
| --- | --- | --- |
| 0 | `restored` | `finalHash` equals `originalHash`. Doors open at 19:00 and the curtain rises at 20:00. |
| 1 | `rejected` | Expected for the last command. The corrupted backup was refused. `finalHash` equals `driftHash`, so the changed file was left untouched. |
| 2 | `error` | An unexpected check, file operation or cleanup failed. Treat recovery as unconfirmed. |

A rejected backup leaves the incident open. An operator would need another verified copy before resuming the show. The temporary copy here tests the recovery procedure only. It shares a disk with the original.

## 2. Roll back a simulated VM resize

Use Go 1.25 or later. The first run downloads dependencies listed in [go.mod](vsphere/go.mod). The program starts its own temporary simulator on loopback and accepts no remote server address or credentials.

```sh
cd vsphere
go test -count=1 -v ./...
go run .
```

[Recorded example](vsphere/example.json) from govmomi v0.56.2

| Observed configuration | vCPUs | Memory (MB) |
| --- | ---: | ---: |
| Provisioned and snapshotted | 2 | 4096 |
| After resize | 4 | 8192 |
| Immediately after the revert task completed | 4 | 8192 |
| After explicit reconfiguration | 2 | 4096 |

The revert task completed, yet the simulator retained the resized hardware. The program records that intermediate state, calls `Reconfigure` when needed and reads the values again. It also verifies snapshot removal and checks the inventory after deleting the VM. A mismatch or cleanup failure returns a nonzero exit code.

The Windows Server guest identifier is metadata. The simulator never boots a guest OS. These results describe the pinned simulator and make no prediction about a live vCenter deployment. The Windows schedule test runs separately.

## Review a run

Open [GitHub Actions](https://github.com/agammann/venue-recovery-lab/actions/workflows/recovery.yml) and select a run. The Windows log contains the two JSON results. The Linux job compares the CLI output with the recorded example. The [lifecycle test](vsphere/main_test.go) uses different CPU and memory values so replaying that example cannot pass.

The [snapshot tests](vsphere/revert_test.go) trace the SDK requests to the local simulator. They verify that the resize precedes the revert, the same snapshot is removed afterward, and a partial restore produces a rollback error even when the reconfiguration task completes. If a simulator update changes revert behavior, inspect the intermediate values before updating the example.
