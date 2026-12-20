# FBX backlog

Track open work here. [STATE.md](STATE.md) holds the current handover. [ARCHITECTURE.md](ARCHITECTURE.md) describes implemented behavior.

## How to maintain this file

- Assign the next unused `FBX-NNN` ID. Keep IDs stable and use Git history to avoid reuse.
- Use **Idea** for discussion, **Agreed** for accepted requirements, **In progress** for explicitly authorized work, **Needs verification** for implemented changes awaiting evidence, and **Deferred** for parked items.
- The user's current request controls implementation scope. An entry, status or priority alone grants no permission to begin work.
- Add a priority when agreed. Record the observed behavior and acceptance criteria for actionable work. Include relevant source paths when useful.
- When acceptance criteria are met, record verification in the handover and remove the completed entry. Git preserves its history.

## Verification and defects

### FBX-001

**Verify jailed boot and shared networking** · Needs verification

Firecracker returned HTTP 400 at `/boot-source` because the jail identity could not read the kernel. The fix in `pkg/manager/firecracker.go` passed a permissions regression test. Live confirmation is pending.

- [ ] Start two disposable VMs on one named subnet using the updated installed manager.
- [ ] Confirm distinct VM IPs, SSH from the host, guest-to-guest connectivity and internet access.
- [ ] Run a provisioning task and verify its effect inside the guest.
- [ ] Stop and restart one VM. Verify its IP and disk contents persist and the other VM stays reachable.

## Improvements and technical debt

### FBX-002

**Recover cleanly from interrupted VM creation and deletion** · Idea

The manager can persist a reservation before client-side staging succeeds. Deletion can release the registry entry before the CLI removes its disk. Review retry and recovery behavior in `pkg/virtualmachine/start.go`, `pkg/manager/server.go` and `cmd/vm.go`.

### FBX-003

**Preserve useful boot failure diagnostics** · Idea

Jail cleanup removes `console.log`. Decide which failure details should remain available, who can read them and when they expire.

### FBX-004

**Review provisioning host authentication** · Idea

The OpenSSH client skips host-key verification. Evaluate how to authenticate disposable guests before sending privileged provisioning commands or guest sudo credentials.

### FBX-005

**Review manager request serialization** · Idea

A single mutex covers dispatch, including potentially slow VM starts and stops. Measure the impact on independent requests before changing the locking model.

### FBX-009

**Correct outdated kernel error guidance** · Idea

`pkg/disk/disk.go` recommends `vm.kernel` when boot assets or the kernel header are unsupported, but `config.VM` has no such field. Update the messages to give an implemented recovery path without implying that this configuration setting exists. No kernel configuration feature is agreed.

## Features under consideration

### FBX-006

**Routed connectivity between FBX hosts** · Idea

Explore forwarding rules and NAT exemptions for distinct VM subnets connected over WireGuard. Decide which network policies belong in FBX and which are managed externally.

### FBX-007

**Additional VM data disks** · Idea

Consider attaching extra block devices and defining their ownership and deletion rules. Guest-mounted NFS was also discussed for shared storage.

### FBX-008

**Per-user configuration defaults** · Deferred

The current workflow uses CLI-created networks, explicit YAML files and the manager registry. Revisit automatic home configuration only on request.
