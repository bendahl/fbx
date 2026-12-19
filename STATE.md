# FBX development state

This rolling handover covers the FBX prototype through the jailed boot-file permissions fix. It was prepared from the shared prototype and reported host tests. On first use, compare it with the local checkout and replace stale findings.

## Current focus

Verify that two VMs boot on one named network after deploying the corrected manager. The last reported live startup reached Firecracker's `/boot-source` endpoint and failed while opening the kernel. See [FBX-001](BACKLOG.md#fbx-001).

## Implementation status

- The CLI and the on-demand `fbx.service` manager share one executable. The manager uses a local Unix socket, tracks VM and network definitions by UID, and starts a jailed Firecracker process per VM.
- Tagged raw-image templates support independent writable ext4 disks. Named subnets support multiple VMs, fixed or automatic addresses, and outbound NAT.
- CLI flags and explicitly selected YAML files configure VMs. The manager persists registrations in `/var/lib/fbx/state.json`. A per-user default configuration file was deferred.
- Guest setup uses cloud-init, SSH public keys and bcrypt. Ordered provisioning supports Bash, scripts, uploads and downloads. See [ARCHITECTURE.md](ARCHITECTURE.md) for package boundaries and runtime paths.

## Recent changes

- `pkg/guest/account.go` generates bcrypt hashes in Go at cost 10.
- `pkg/release/install.go` activates a verified release through the `current` symlink, fixing the installer directory collision.
- `pkg/manager/firecracker.go` explicitly sets the staged kernel, initramfs and seed ISO to mode `0444` inside the private jail. The service umask previously removed access needed by the jail identity.

## Verification and blockers

| Evidence | Result |
| --- | --- |
| Last prototype build | Go tests, vet and Linux amd64/arm64 builds passed. The boot-file regression test ran under umask `0027`. |
| Restricted test environment | The Unix socket integration test skipped because socket creation was denied. Live KVM and TAP testing was unavailable. |
| User-reported host checks | Service startup and CLI socket access worked after refreshing group membership. VM startup subsequently reached the Firecracker API. |
| Outstanding evidence | Live boot after the permissions fix, SSH, provisioning, shared networking, persistence and cleanup. Coverage percentage and `govulncheck` results are unrecorded. |

These results describe the earlier prototype. Record the local commit and fresh results when checks are next run.

## Pending decisions

No design decision blocks the boot check. The ideas in [BACKLOG.md](BACKLOG.md) remain discussion items.

## Next steps

1. On an authorized KVM test host, confirm that the service runs the corrected `/usr/local/libexec/fbx`. Rebuilding the CLI alone leaves the installed manager at its previous version.
2. Check active `fbx` group membership and `net.ipv4.ip_forward`. Retry startup with the local configuration and inspect `fbx vm list -v`.
3. Record the result against FBX-001. If boot fails, capture the failing API endpoint and sanitized error promptly. Normal jail cleanup removes the console log.
