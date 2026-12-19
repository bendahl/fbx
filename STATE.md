# FBX development state

## Current focus

Verify that two VMs boot on one named network after deploying the corrected manager. The last reported live startup reached Firecracker's `/boot-source` endpoint and failed while opening the kernel. See [FBX-001](BACKLOG.md#fbx-001).

## Implementation status

- The CLI and the explicitly started `fbx.service` manager share one executable. The manager uses a local Unix socket, tracks VM and network definitions by UID, and starts a jailed Firecracker process per VM.
- Tagged raw-image templates support independent writable ext4 disks. Named subnets support multiple VMs, fixed or automatic addresses, and outbound NAT.
- Cobra handles commands, flags, help and completion in `cmd/`. Explicit YAML files configure VMs. The manager persists registrations in `/var/lib/fbx/state.json`.
- Guest setup uses cloud-init, SSH public keys and bcrypt. Ordered provisioning supports Bash, scripts, uploads and downloads. See [ARCHITECTURE.md](ARCHITECTURE.md) for package boundaries and runtime paths.

## Recent changes

- `fbx version` reads CLI and installed manager build metadata. Use `./build.sh install` to preserve the nearest tag for development builds.
- `fbx manager upgrade` installs the invoking CLI as the manager after confirmation. A different running build triggers a separate restart prompt. Restarting stops supervised VMs.
- The README covers checkout installation and explicit service startup. The sandbox uses the original example bcrypt hash and guest-relative transfer paths.
- `pkg/guest/account.go` generates bcrypt hashes in Go at cost 10.
- `pkg/release/install.go` activates a verified release through the `current` symlink, fixing the installer directory collision.
- `pkg/manager/firecracker.go` explicitly sets the staged kernel, initramfs and seed ISO to mode `0444` inside the private jail. The service umask previously removed access needed by the jail identity.

## Verification and blockers

| Evidence | Result |
| --- | --- |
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

1. On an authorized KVM test host, run the updated CLI's `manager upgrade` command as root. Confirm the service runs the corrected manager before testing.
2. Check active `fbx` group membership and `net.ipv4.ip_forward`. Retry startup with the local configuration and inspect `fbx vm list -a -v`.
3. Record the result against FBX-001. If boot fails, capture the failing API endpoint and sanitized error promptly. Normal jail cleanup removes the console log.
