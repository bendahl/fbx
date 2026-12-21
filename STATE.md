# FBX development state

## Current focus

FBX is an experimental early alpha. VM YAML entries accept an optional
`taskfiles` list alongside `image`. Each VM's files run sequentially from top to
bottom exactly as listed, including duplicate paths. VMs still run in name order.
Absolute paths are used directly; relative paths resolve from the stack file's
directory. Omitted or empty lists skip provisioning. Blank path strings fail;
a failed file stops that VM's remaining files while other VMs are attempted.
Errors identify the VM and failing file or list entry.

Both `stack provision -f` and `stack start --provision -f` use this behavior.
Creation/startup failure gating, provisioning options and client-only JSON
exclusion are preserved. `vm provision` still takes one explicit taskfile;
provisioner implementations are unchanged. Configuration and command tests now
compare VM settings with slice-aware equality. Documentation and examples use
the list format without migration notes.

Full local checks passed with Go 1.27.5. The maintainer confirmed stack
provisioning works before this ordered-list change. New multi-file ordering,
duplicates and failure handling have unit/offline plan coverage; host verification
of the list behavior remains pending. Inline tasks remain deferred under
[FBX-012](BACKLOG.md#fbx-012).

## Implementation status

- One Go executable provides the Cobra CLI and the explicitly started systemd manager. The manager authenticates Unix peers, scopes definitions by UID, persists registrations and launches each VM through the jailer and a private Firecracker API socket.
- Tagged image templates, independent writable ext4 disks, named shared subnets, fixed or automatic addresses, NAT, cloud-init and ordered SSH provisioning are implemented. See [ARCHITECTURE.md](ARCHITECTURE.md) and [README.md](README.md).
- The CLI lifecycle split reuses the existing manager protocol and ownership checks. File operations create networks, images and VMs in sorted order within each kind; deletion runs VMs, networks and images. Stack creation stops on its first error and retains earlier work. `vm start` does not stage missing disks; `stack start` prepares them through creation before startup. Retry VM/stack creation or stack startup to complete an interrupted reservation.
- Earlier work added version reporting, manager replacement with a separate restart confirmation, disk command injection and expanded disk, configuration and digest tests. Boot assets have explicit readable modes inside the private jail; the maintainer has now confirmed successful guest boot.
- Apache 2.0 licensing and the copyright notice are included. Generated sandbox SSH key files are ignored. The example guest password is deliberately public and not reused; displaying newly generated passwords is an intentional design choice.
- `.github/workflows/tag-build.yml` runs unit tests on tag pushes and builds Linux amd64 and arm64 archives through `build.sh` with CGO disabled. The `fbx-linux` workflow artifact includes the executables, license notices and checksums. Hosted build results and artifacts for `v0.1.0` remain unverified.

## Verification

| Evidence | Result |
| --- | --- |
| Ordered stack taskfiles | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 38.4% overall, 74.7% CLI, 100% configuration. Stack constructors are 100%; provisioning orchestration is 94.7%. Tests cover decoding/default preservation, listed file order across VMs, duplicate paths, absolute/relative paths, both provisioning flows, omitted/empty lists, blank strings, stopping a VM's later files after failure while attempting others, file-specific errors, legacy/scalar/invalid shapes, manager JSON exclusion, phase gating and offline multi-file/example plans. Documentation targets and diff checks passed. The existing manager Unix-socket test skips because the sandbox denies socket setup; no live host operations were run. |
| Provisioning tasks YAML key | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 37.3% overall, 72.8% CLI, 100% configuration. Command tests verify task ordering, all provisioner types, become flags, relative host paths, missing/empty/null lists, obsolete/singular keys, unknown fields, wrong types, multiple documents and invalid tasks. All three examples plan offline without a manager or SSH. Documentation link targets and diff checks passed. The existing manager Unix-socket test skips because the sandbox denies socket setup; live provisioning was not run. |
| Stack start/stop and lifecycle regressions | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 35.5% overall, 64.4% CLI; stack constructors, shared startup/shutdown helpers and VM-name loading/validation are 100%. Tests cover both file flags, creation before startup, creation failures preventing startup, network/image-only startup, collected startup errors, stop selection and resource retention, missing/stopped/deleted VMs, manager failures, ignored creation settings on stop, invalid files/flags, help/completion and existing VM operations. Changed documentation links and sandbox Bash syntax passed. The manager Unix-socket test skips because the sandbox denies socket setup; no live host operations were run. |
| Public-preview code review | Formatting, build, tests, coverage and vet passed with Go 1.27.5. Overall statement coverage was 26.4%; configuration and digest were 100%, disk 94.3%, manager 7.3% and release 24.6%. See [FBX-010](BACKLOG.md#fbx-010) for test gaps. |
| Go 1.27 upgrade | The official Go download metadata confirmed 1.27.5 as the latest stable Go 1.27 release. Formatting, build, full tests, coverage and vet passed with that exact toolchain after updating `go.mod`. The manager Unix-socket test skipped because the sandbox denied socket setup; manager coverage was 4.8% with that test skipped. Documentation paths, backlog anchors and Bash syntax passed. |
| Vulnerability check | Rechecked after ordered stack taskfiles with Go 1.27.5: no affected symbols or imported packages, with 17 module advisories without affected calls. |
| Credential and publication privacy review | Refreshed review covered 150 distinct reachable file versions and commit messages. No private keys, recognizable provider tokens or credential-bearing URLs were detected. All bcrypt matches refer to the same deliberate example hash. Current work notes contain no credentials or confidential host details. Older example revisions retain account-specific home paths in Git history; current examples use relative paths or placeholders. Generated sandbox key paths are ignored. Hosted Actions logs and artifacts were not reviewed. |
| Tag workflow and release builds | The workflow reads Go 1.27.5 from `go.mod`. Local Linux amd64 and arm64 cross-builds passed ELF target, Go 1.27.5 compiler and CGO-disabled metadata checks; the amd64 binary ran successfully. Earlier archive checks covered executable modes, tag metadata, license contents and checksums. Hosted tag artifacts using the updated toolchain remain unverified. |
| Maintainer-reported stack provisioning | The maintainer confirmed stack provisioning works as expected before the ordered taskfiles-list change. Multi-file ordering and failure behavior still need host evidence. |
| Maintainer-reported file creation check | The maintainer confirmed the former apply operation works and reviewed the implementation before its move to stack create. File deletion and the separated startup flow remain pending host checks. |
| Maintainer-reported host checks | Both VMs booted, accepted SSH logins, reached an internet hostname and communicated by ping. Provisioning from a separate taskfile worked. The maintainer confirmed disk and IP persistence across a node reboot and closed FBX-001. Cleanup remains unverified. |

## Known limitations and next steps

- Remaining host checks: verify ordered multi-file execution, per-file guest sudo prompts, duplicates and failure handling with `stack provision -f` and `stack start --provision -f`. The prior stack provisioning flow is maintainer-confirmed. Verify plain `stack start -f` with missing and existing resources, including retrying partial creation and preserving existing disks. Verify `stack stop -f` and `vm stop -f` stop only listed running VMs and preserve definitions, disks and IPs. File-selected VM startup and `stack delete -f` also need host evidence, including protection of unlisted VMs and referenced networks. The sandbox YAML requires a public key in each new VM definition before creation/startup.
- Recovery, boot diagnostics, SSH host authentication and request serialization remain tracked in [FBX-002](BACKLOG.md#fbx-002), [FBX-003](BACKLOG.md#fbx-003), [FBX-004](BACKLOG.md#fbx-004) and [FBX-005](BACKLOG.md#fbx-005). Other ideas remain in the backlog.
- Inline task definitions remain deferred under [FBX-012](BACKLOG.md#fbx-012); per-VM references to separate taskfiles are implemented. Do not add inline tasks without authorization. Cleanup verification remains separate outstanding host evidence.
- Complete FBX-013 by verifying the hosted `v0.1.0` tag workflow and both architecture archives before distributing binaries. Further implementation remains subject to the user's requested scope.
