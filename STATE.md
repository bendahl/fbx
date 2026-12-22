# FBX development state

## Current focus

The approved startup refactor is implemented in
`pkg/manager/{firecracker,start,assets}.go`. `start` coordinates six focused
helpers for the owner's asset root, exclusive jail stage creation, boot asset
copying, disk mounting, TAP creation/attachment and jailed process launch.
`configureAndStartFirecracker` now names its final boot action explicitly.
Acquisition order, the shared startup context, rollback ownership and registration
after boot acceptance are preserved. Tests additionally verify console descriptor
handoff and closure. The maintainer approved committing and pushing this refactor.

The Firecracker unit-test sequence under [FBX-010](BACKLOG.md#fbx-010) was
completed and committed through step 8 before this refactor; see
[the plan](pkg/manager/firecracker_test_plan.md). The pre-existing in-root symlink
policy discrepancy remains tracked in [FBX-014](BACKLOG.md#fbx-014). No policy
fix or broader test expansion is authorized.

FBX is an experimental early alpha. Tag pushes now publish standalone
`fbx-linux-amd64` and `fbx-linux-arm64` binaries to the tagged GitHub Release,
with separate checksum and license assets. The workflow creates new releases or
replaces its named assets on reruns, recovering a draft after successful upload.
The workflow change was committed and pushed as `00c9fa3`, then tagged
`v0.2.0` and pushed at the maintainer's request. The
[hosted workflow](https://github.com/bendahl/fbx/actions/runs/50803526977)
succeeded and published the [release](https://github.com/bendahl/fbx/releases/tag/v0.2.0).
Both downloaded binaries passed architecture, Go 1.27.5, CGO-disabled and exact
tag/revision metadata checks. Their SHA-256 checksums and the license files
matched. FBX-013 is complete. Pre-commit formatting, build, tests, coverage,
vet and vulnerability checks passed; the known local sandbox socket test
limitation remains. Host integration tests were not run for this release.

VM YAML entries accept an optional ordered `taskfiles` list alongside `image`.
Both stack provisioning flows execute files in listed order, including
duplicates, resolving relative paths from the stack file. A file failure stops
that VM's remaining files while other VMs are attempted. `vm provision` still
takes one explicit taskfile. The maintainer confirmed stack provisioning before
the list change; multi-file host verification remains pending. Inline tasks
remain deferred under [FBX-012](BACKLOG.md#fbx-012).

## Implementation status

- One Go executable provides the Cobra CLI and the explicitly started systemd manager. The manager authenticates Unix peers, scopes definitions by UID, persists registrations and launches each VM through the jailer and a private Firecracker API socket.
- Tagged image templates, independent writable ext4 disks, named shared subnets, fixed or automatic addresses, NAT, cloud-init and ordered SSH provisioning are implemented. See [ARCHITECTURE.md](ARCHITECTURE.md) and [README.md](README.md).
- The CLI lifecycle split reuses the existing manager protocol and ownership checks. File operations create networks, images and VMs in sorted order within each kind; deletion runs VMs, networks and images. Stack creation stops on its first error and retains earlier work. `vm start` does not stage missing disks; `stack start` prepares them through creation before startup. Retry VM/stack creation or stack startup to complete an interrupted reservation.
- Earlier work added version reporting, manager replacement with a separate restart confirmation, disk command injection and expanded disk, configuration and digest tests. Boot assets have explicit readable modes inside the private jail; the maintainer has now confirmed successful guest boot.
- Apache 2.0 licensing and the copyright notice are included. Generated sandbox SSH key files are ignored. The example guest password is deliberately public and not reused; displaying newly generated passwords is an intentional design choice.
- `.github/workflows/tag-build.yml` runs unit tests on tag pushes and builds raw Linux amd64 and arm64 binaries through `build.sh` with CGO disabled. The workflow publishes separate GitHub Release assets for each binary, `SHA256SUMS`, `LICENSE` and `NOTICE`. The hosted workflow and all five assets were verified for `v0.2.0`.

## Verification

| Evidence | Result |
| --- | --- |
| Startup responsibility refactor | Go 1.27.5: formatting, build, full tests, coverage, vet, govulncheck and focused startup race detection passed. Full tests ran outside the sandbox with no skips. All six new helpers and the renamed configuration/boot helper have 100% statement coverage; `start` has 97.8%, with the same unforced inner-jail creation failure as before. Manager coverage is 51.0%, overall 49.9%. Console ownership regressions verify the file stays open through API configuration and closes after success or failure. Govulncheck found no affected symbols or imported packages, with 17 module advisories without affected calls. No host integration checks were run. The maintainer approved the refactor's commit and push. |
| Firecracker unit tests, steps 1–8 | Go 1.27.5: formatting, build, full tests, coverage, vet, govulncheck and focused startup race detection passed. `start` has 98.7% statement coverage, every other function in firecracker.go and all extracted startup helpers have 100%. The unforced startup branch is inner-jail directory creation failure after exclusive stage creation. Manager coverage is 49.7%, overall 49.6%. Full tests and coverage ran outside the sandbox without socket skips. Tests use real files, descriptors and an owned child, with privileged effects replaced and virtual time for startup deadlines/polling. No host mounts, TAPs or ACLs were changed; host integration checks were not run. Govulncheck found no affected symbols or imported packages, with 17 module advisories without affected calls. The final startup commit and push are maintainer-approved; the agreed test sequence is complete. See the test plan and Git for individual steps. |
| Ordered stack taskfiles | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 38.4% overall, 74.7% CLI, 100% configuration. Stack constructors are 100%; provisioning orchestration is 94.7%. Tests cover decoding/default preservation, listed file order across VMs, duplicate paths, absolute/relative paths, both provisioning flows, omitted/empty lists, blank strings, stopping a VM's later files after failure while attempting others, file-specific errors, legacy/scalar/invalid shapes, manager JSON exclusion, phase gating and offline multi-file/example plans. Documentation targets and diff checks passed. The existing manager Unix-socket test skips because the sandbox denies socket setup; no live host operations were run. |
| Provisioning tasks YAML key | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 37.3% overall, 72.8% CLI, 100% configuration. Command tests verify task ordering, all provisioner types, become flags, relative host paths, missing/empty/null lists, obsolete/singular keys, unknown fields, wrong types, multiple documents and invalid tasks. All three examples plan offline without a manager or SSH. Documentation link targets and diff checks passed. The existing manager Unix-socket test skips because the sandbox denies socket setup; live provisioning was not run. |
| Stack start/stop and lifecycle regressions | Go 1.27.5: formatting, build, full tests, coverage and vet passed. Coverage: 35.5% overall, 64.4% CLI; stack constructors, shared startup/shutdown helpers and VM-name loading/validation are 100%. Tests cover both file flags, creation before startup, creation failures preventing startup, network/image-only startup, collected startup errors, stop selection and resource retention, missing/stopped/deleted VMs, manager failures, ignored creation settings on stop, invalid files/flags, help/completion and existing VM operations. Changed documentation links and sandbox Bash syntax passed. The manager Unix-socket test skips because the sandbox denies socket setup; no live host operations were run. |
| Public-preview code review | Formatting, build, tests, coverage and vet passed with Go 1.27.5. Overall statement coverage was 26.4%; configuration and digest were 100%, disk 94.3%, manager 7.3% and release 24.6%. See [FBX-010](BACKLOG.md#fbx-010) for test gaps. |
| Go 1.27 upgrade | The official Go download metadata confirmed 1.27.5 as the latest stable Go 1.27 release. Formatting, build, full tests, coverage and vet passed with that exact toolchain after updating `go.mod`. The manager Unix-socket test skipped because the sandbox denied socket setup; manager coverage was 4.8% with that test skipped. Documentation paths, backlog anchors and Bash syntax passed. |
| Vulnerability check | Rechecked before the release workflow commit with Go 1.27.5: no affected symbols or imported packages, with 17 module advisories without affected calls. |
| Credential and publication privacy review | Refreshed review covered 150 distinct reachable file versions and commit messages. No private keys, recognizable provider tokens or credential-bearing URLs were detected. All bcrypt matches refer to the same deliberate example hash. Current work notes contain no credentials or confidential host details. Older example revisions retain account-specific home paths in Git history; current examples use relative paths or placeholders. Generated sandbox key paths are ignored. Hosted Actions logs and artifacts were not reviewed. |
| Tag workflow and release builds | Workflow YAML structure and embedded Bash syntax passed. Local unit tests and Linux amd64/arm64 cross-builds passed in a clean tagged checkout. Mocked publishing covered new and existing releases, draft recovery, quoted tag handling and create/upload/publish failures. The hosted `v0.2.0` workflow succeeded at `00c9fa3`; the release contains exactly the two raw binaries, `SHA256SUMS`, `LICENSE` and `NOTICE`. Downloads passed ELF architecture, Go 1.27.5, CGO-disabled, exact tag/revision, SHA-256 and license-content checks. This closes FBX-013. |
| Maintainer-reported stack provisioning | The maintainer confirmed stack provisioning works as expected before the ordered taskfiles-list change. Multi-file ordering and failure behavior still need host evidence. |
| Maintainer-reported file creation check | The maintainer confirmed the former apply operation works and reviewed the implementation before its move to stack create. File deletion and the separated startup flow remain pending host checks. |
| Maintainer-reported host checks | Both VMs booted, accepted SSH logins, reached an internet hostname and communicated by ping. Provisioning from a separate taskfile worked. The maintainer confirmed disk and IP persistence across a node reboot and closed FBX-001. Cleanup remains unverified. |

## Known limitations and next steps

- Remaining host checks: verify ordered multi-file execution, per-file guest sudo prompts, duplicates and failure handling with `stack provision -f` and `stack start --provision -f`. The prior stack provisioning flow is maintainer-confirmed. Verify plain `stack start -f` with missing and existing resources, including retrying partial creation and preserving existing disks. Verify `stack stop -f` and `vm stop -f` stop only listed running VMs and preserve definitions, disks and IPs. File-selected VM startup and `stack delete -f` also need host evidence, including protection of unlisted VMs and referenced networks. The sandbox YAML requires a public key in each new VM definition before creation/startup.
- Recovery, boot diagnostics, SSH host authentication and request serialization remain tracked in [FBX-002](BACKLOG.md#fbx-002), [FBX-003](BACKLOG.md#fbx-003), [FBX-004](BACKLOG.md#fbx-004) and [FBX-005](BACKLOG.md#fbx-005). Other ideas remain in the backlog.
- Inline task definitions remain deferred under [FBX-012](BACKLOG.md#fbx-012); per-VM references to separate taskfiles are implemented. Do not add inline tasks without authorization. Cleanup verification remains separate outstanding host evidence.
