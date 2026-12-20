# FBX development state

## Current focus

FBX is an experimental early alpha. `fbx vm start` and `fbx vm stop` accept
exactly one selector: a name, `--all`, or `--file` (`-f`). They share selector
validation and strict YAML VM-name loading in `cmd/vm_selection.go`. File stop
lists the user's VMs once, stops only listed running names alphabetically,
skips missing/stopped instances and tolerates deletion between listing and
stopping. Other stop failures are combined while remaining VMs are attempted.
No VM definitions, disks, IP reservations, images or networks are deleted;
normal per-launch shutdown cleanup still runs. Named stop retains its missing-VM
error, and named/`--all` operations retain their existing valid-selector behavior.

File-selected stop, shared helpers, tests and documentation are complete.
Full local checks passed with Go 1.27.5. Earlier file-selected startup and the
create/start split are committed; the maintainer confirmed apply works and
reviewed that implementation. The file-selected start/stop and file deletion
flows still need host verification. Further work remains subject to the user's
requested scope.

## Implementation status

- One Go executable provides the Cobra CLI and the explicitly started systemd manager. The manager authenticates Unix peers, scopes definitions by UID, persists registrations and launches each VM through the jailer and a private Firecracker API socket.
- Tagged image templates, independent writable ext4 disks, named shared subnets, fixed or automatic addresses, NAT, cloud-init and ordered SSH provisioning are implemented. See [ARCHITECTURE.md](ARCHITECTURE.md) and [README.md](README.md).
- The CLI lifecycle split reuses the existing manager protocol and ownership checks. File operations create networks, images and VMs in sorted order within each kind; deletion runs VMs, networks and images. Apply stops on its first error and retains earlier work. Startup no longer stages missing disks; retry creation/apply to complete an interrupted reservation.
- Earlier work added version reporting, manager replacement with a separate restart confirmation, disk command injection and expanded disk, configuration and digest tests. Boot assets have explicit readable modes inside the private jail; the maintainer has now confirmed successful guest boot.
- Apache 2.0 licensing and the copyright notice are included. Generated sandbox SSH key files are ignored. The example guest password is deliberately public and not reused; displaying newly generated passwords is an intentional design choice.
- `.github/workflows/tag-build.yml` runs unit tests on tag pushes and builds Linux amd64 and arm64 archives through `build.sh` with CGO disabled. The `fbx-linux` workflow artifact includes the executables, license notices and checksums. Hosted build results and artifacts for `v0.1.0` remain unverified.

## Verification

| Evidence | Result |
| --- | --- |
| File-selected VM stop and shared selection | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 34.9% overall, 62.6% CLI; start, stop, delete command handlers and shared selection helpers are 100%. Tests cover running/stopped/missing and unlisted VMs, sorted selection, missing VMs after listing, combined stop errors, manager-list failures, selector conflicts, invalid files, ignored creation settings, and absence of all-VM requests or disk cleanup in file mode. Existing start and deletion regressions passed. Help/completion and documentation targets passed. The manager Unix-socket test still skips because the sandbox denies socket setup; no live VMs were stopped. |
| File-selected VM startup | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 33.9% overall, 59.8% CLI, and 100% for the updated start handler. Tests cover selector conflicts, invalid/empty files, name validation before startup, ignored creation settings, sorted selection, all-missing and mixed missing/failed/successful VMs, and absence of creation operations. Generated help/completion, changed documentation targets and sandbox Bash syntax passed. The manager Unix-socket test still skips because the sandbox denies socket setup. No live VMs were started. |
| CLI lifecycle split and file operations | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 33.0% overall, 56.6% CLI, 64.3% VM package; new command handlers are 100%, creation orchestration over 97% and startup orchestration 100%. The manager Unix-socket test skipped because the sandbox denied socket setup. Generated help/completion, changed documentation links and sandbox Bash syntax passed. No live manager, KVM or systemd operations were run. |
| Public-preview code review | Formatting, build, tests, coverage and vet passed with Go 1.27.5. Overall statement coverage was 26.4%; configuration and digest were 100%, disk 94.3%, manager 7.3% and release 24.6%. See [FBX-010](BACKLOG.md#fbx-010) for test gaps. |
| Go 1.27 upgrade | The official Go download metadata confirmed 1.27.5 as the latest stable Go 1.27 release. Formatting, build, full tests, coverage and vet passed with that exact toolchain after updating `go.mod`. The manager Unix-socket test skipped because the sandbox denied socket setup; manager coverage was 4.8% with that test skipped. Documentation paths, backlog anchors and Bash syntax passed. |
| Vulnerability check | Rechecked after file-selected stop with Go 1.27.5: no affected symbols or imported packages, with 17 module advisories without affected calls. The scan required network access outside the sandbox to query the vulnerability database. |
| Credential and publication privacy review | Refreshed review covered 150 distinct reachable file versions and commit messages. No private keys, recognizable provider tokens or credential-bearing URLs were detected. All bcrypt matches refer to the same deliberate example hash. Current work notes contain no credentials or confidential host details. Older example revisions retain account-specific home paths in Git history; current examples use relative paths or placeholders. Generated sandbox key paths are ignored. Hosted Actions logs and artifacts were not reviewed. |
| Tag workflow and release builds | The workflow reads Go 1.27.5 from `go.mod`. Local Linux amd64 and arm64 cross-builds passed ELF target, Go 1.27.5 compiler and CGO-disabled metadata checks; the amd64 binary ran successfully. Earlier archive checks covered executable modes, tag metadata, license contents and checksums. Hosted tag artifacts using the updated toolchain remain unverified. |
| Maintainer-reported apply check | The maintainer confirmed that apply works and reviewed the implementation. File deletion and the separated startup flow remain pending host checks. |
| Maintainer-reported host checks | Both VMs booted, accepted SSH logins, reached an internet hostname and communicated by ping. Provisioning from a separate taskfile worked. The maintainer confirmed disk and IP persistence across a node reboot and closed FBX-001. Cleanup remains unverified. |

## Known limitations and next steps

- Remaining host checks: confirm `vm stop -f` stops only listed running VMs, ignores missing/stopped entries and preserves definitions, disks and IPs. Also verify file-selected startup and `delete -f`, including protection of unlisted VMs and referenced networks. The sandbox YAML requires a public key in each VM definition before applying.
- Recovery, boot diagnostics, SSH host authentication and request serialization remain tracked in [FBX-002](BACKLOG.md#fbx-002), [FBX-003](BACKLOG.md#fbx-003), [FBX-004](BACKLOG.md#fbx-004) and [FBX-005](BACKLOG.md#fbx-005). Other ideas remain in the backlog.
- Inline provisioning is deferred under [FBX-012](BACKLOG.md#fbx-012); the README explicitly documents the separate taskfile and command requirement. Do not implement yet. Cleanup verification remains separate outstanding host evidence.
- Complete FBX-013 by verifying the hosted `v0.1.0` tag workflow and both architecture archives before distributing binaries. Further implementation remains subject to the user's requested scope.
