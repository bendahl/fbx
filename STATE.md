# FBX development state

## Current focus

Review readability and maintainability module by module. Tests for `pkg/digest`, `pkg/config` and `pkg/disk/disk.go` are complete. Disk operations now inject a private command runner. Further refactoring remains a discussion item. Live jailed boot and shared-network verification remain pending under [FBX-001](BACKLOG.md#fbx-001).

## Implementation status

- The CLI and the explicitly started `fbx.service` manager share one executable. The manager uses a local Unix socket, tracks VM and network definitions by UID, and starts a jailed Firecracker process per VM.
- Tagged raw-image templates support independent writable ext4 disks. Named subnets support multiple VMs, fixed or automatic addresses, and outbound NAT.
- Cobra handles commands, flags, help and completion in `cmd/`. Explicit YAML files configure VMs. The manager persists registrations in `/var/lib/fbx/state.json`.
- Guest setup uses cloud-init, SSH public keys and bcrypt. Ordered provisioning supports Bash, scripts, uploads and downloads. See [ARCHITECTURE.md](ARCHITECTURE.md) for package boundaries and runtime paths.

## Recent changes

- `pkg/disk/command.go` centralizes tool lookup, execution, working directories, locale, accepted exit codes and diagnostics. Public disk signatures are unchanged. Expanded `disk_test.go` covers parsing, import, resize ordering, kernel checks, boot extraction and fstab adaptation; `command_test.go` exercises the process adapter through the test binary. Partial imports retain the existing caller-owned staging contract. See [FBX-009](BACKLOG.md#fbx-009) for deferred diagnostic guidance.
- `pkg/config/config_test.go` tests naming, VM defaults and validation, strict YAML loading, error propagation and password exclusion from JSON through the public API. `provisioner_test.go` adds step validation, constructor selection and errors, offline planning, elevation, transfer direction and YAML fields. Fixtures use temporary files, recording remotes and synthetic placeholders. Runtime code is unchanged.
- `pkg/digest/digest_test.go` tests the public API from `digest_test`: supported algorithms, known checksums, normalization, malformed input, length boundaries, error results and independent hashers. Runtime code is unchanged.
- `fbx version` reads CLI and installed manager build metadata. Use `./build.sh install` to preserve the nearest tag for development builds.
- `fbx manager upgrade` installs the invoking CLI as the manager after confirmation. A different running build triggers a separate restart prompt. Restarting stops supervised VMs.
- The README covers checkout installation and explicit service startup. The sandbox uses the original example bcrypt hash and guest-relative transfer paths.
- `pkg/guest/account.go` generates bcrypt hashes in Go at cost 10.
- `pkg/release/install.go` activates a verified release through the `current` symlink, fixing the installer directory collision.
- `pkg/manager/firecracker.go` explicitly sets the staged kernel, initramfs and seed ISO to mode `0444` inside the private jail. The service umask previously removed access needed by the jail identity.

## Verification and blockers

| Evidence | Result |
| --- | --- |
| Disk runner and tests | Package statement coverage increased from 18.9% to 94.3%. Formatting, build, full tests, coverage and vet passed. The vulnerability scan found no affected symbols or imported packages, with 17 module advisories without affected calls. All disk tests ran using temporary files, fakes and the test binary, requiring no root or disk utilities. The existing manager Unix-socket test skipped under sandbox restrictions. Real disk-tool interoperability and live KVM checks were not run. |
| Configuration and provisioner-step unit tests | Both source files in `pkg/config` have 100% statement coverage. Formatting, build, full tests, coverage and vet passed. The vulnerability scan found no affected symbols or imported packages, with the same 17 module advisories without affected calls. The existing manager Unix-socket test skipped under sandbox restrictions; all configuration tests ran. Remote operations were simulated; live provisioning remains pending. |
| Digest unit tests | 100% statement coverage using only in-memory fixtures and the standard library. Formatting, build, full tests, coverage and vet passed. The vulnerability scan found no affected symbols or imported packages; it reported 17 module advisories without affected calls. The existing manager Unix-socket test skipped because the sandbox denied socket creation. |
| Version command | Verified untagged, release and post-release builds in a temporary Git repository, plus a temporary CLI installation. Formatting, build, tests, coverage, vet and vulnerability checks passed. The host has no installed manager. |
| Manager upgrade | Formatting, build, tests, coverage, vet and vulnerability checks passed. Tested replacement in a temporary directory, PID and binary comparison, and simulated restart decisions and failures. Live systemd replacement and restart remain unverified. |
| Documentation and examples | Verified checkout installation with a temporary `GOBIN`, VM YAML loading and validation, all three provisioning plans, local link targets and Bash syntax. Live provisioning remains pending. |
| Cobra migration on top of `60396f1` | Formatting, build, tests, coverage and vet passed. CLI coverage was 30.9%. The sandbox skipped the Unix socket test. Bash completion syntax and a provisioning plan passed. The vulnerability scan found no affected calls. |
| Last prototype build | Go tests, vet and Linux amd64/arm64 builds passed. The boot-file regression test ran under umask `0027`. |
| Restricted test environment | The Unix socket integration test skipped because socket creation was denied. Live KVM and TAP testing was unavailable. |
| User-reported host checks | Service startup and CLI socket access worked after refreshing group membership. VM startup subsequently reached the Firecracker API. |
| Outstanding evidence | Live boot after the permissions fix, SSH, provisioning, shared networking, persistence and cleanup. |

## Pending decisions

No design decision blocks the boot check. The ideas in [BACKLOG.md](BACKLOG.md) remain discussion items.

## Next steps

1. Discuss refactoring of the reviewed modules or the next test review with the user before implementing further changes.
2. For FBX-001, on an authorized KVM test host, run the updated CLI's `manager upgrade` command as root. Confirm the service runs the corrected manager before testing.
3. Check active `fbx` group membership and `net.ipv4.ip_forward`. Retry startup with the local configuration and inspect `fbx vm list -a -v`.
4. Record the result against FBX-001. If boot fails, capture the failing API endpoint and sanitized error promptly. Normal jail cleanup removes the console log.
