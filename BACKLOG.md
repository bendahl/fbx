# FBX backlog

Track open work here. [STATE.md](STATE.md) holds the current handover. [ARCHITECTURE.md](ARCHITECTURE.md) describes implemented behavior.

## How to maintain this file

- Assign the next unused `FBX-NNN` ID. Keep IDs stable and use Git history to avoid reuse.
- Use **Idea** for discussion, **Agreed** for accepted requirements, **In progress** for explicitly authorized work, **Needs verification** for implemented changes awaiting evidence, and **Deferred** for parked items.
- The user's current request controls implementation scope. An entry, status or priority alone grants no permission to begin work.
- Add a priority when agreed. Record the observed behavior and acceptance criteria for actionable work. Include relevant source paths when useful.
- When acceptance criteria are met, record verification in the handover and remove the completed entry. Git preserves its history.

## Improvements and technical debt

### FBX-002

**Recover cleanly from interrupted VM creation and deletion** · Idea

The manager can persist a reservation before client-side staging succeeds.
Public identity and deletion journals now cover known-hosts registration retries
and client cleanup after registry release, including lost responses and IP reuse.
Broader interrupted-creation recovery (orphan staging files/reservations) and
privileged cleanup failures remain open. Review `pkg/virtualmachine` and manager
cleanup helpers. The completed host-authentication work is recorded in STATE.md.

### FBX-003

**Preserve useful boot failure diagnostics** · Idea

Jail cleanup removes `console.log`. Decide which failure details should remain available, who can read them and when they expire.

### FBX-005

**Review manager request serialization** · Idea

A single mutex covers dispatch, including potentially slow VM starts and stops. Measure the impact on independent requests before changing the locking model.

### FBX-009

**Correct outdated kernel error guidance** · Idea

`pkg/disk/disk.go` recommends `vm.kernel` when boot assets or the kernel header are unsupported, but `config.VM` has no such field. Update the messages to give an implemented recovery path without implying that this configuration setting exists. No kernel configuration feature is agreed.

### FBX-010

**Expand lifecycle and privileged-manager tests** · Idea

The authorized eight-function Firecracker unit-test sequence is complete.
See the [test plan](pkg/manager/firecracker_test_plan.md) and
[verification evidence](STATE.md#verification). The separately authorized startup
refactor preserves those cases and adds console ownership regressions. The
separately authorized network unit tests now cover subnet/address bounds,
registration, routing conflicts, bridge/firewall setup and cleanup with injected
host effects; current results are recorded in the handover. Remaining manager and
client testing requires separate authorization, including dispatch-level network
deletion guards and real host network/firewall integration.

The initial public-preview review measured 26.4% overall statement coverage.
Focused host-identity work now covers offline key injection, private-file cleanup,
strict SSH verification, known-hosts conflicts, client staging and deletion
recovery. Broader gaps remain in image operations, peer authorization, persistence
failures and privileged lifecycle recovery. See `pkg/manager`, `pkg/images`,
`pkg/virtualmachine` and `pkg/sshclient`; current measurements are in STATE.md.

### FBX-014

**Review VM asset symlink policy** · Idea

Startup unit tests found that `os.Root.OpenFile` follows symlinks whose targets
remain inside the user's home even when passed `O_NOFOLLOW`. This predates the
startup extractions. Opened targets still require matching ownership, regular
file type and exactly one hard link; paths outside the home are rejected.
`pkg/manager/assets_test.go` characterizes that behavior. Decide whether in-root
symlinks should be accepted or rejected before changing the implementation. If
rejection is required, use a race-safe approach that preserves confinement and
descriptor validation; a separate path check before opening is insufficient.
No policy change is authorized by the current testing task.

### FBX-015

**Review route filtering and firewall lookup failures** · Idea

Network unit tests characterize two existing policies in
`pkg/manager/network.go`: an empty bridge exclusion also skips routes with no
device, including during network registration; any failed nftables table lookup
is treated as absence. Bridge setup consequently attempts installation after a
lookup error, while removal can return success with the table retained, including
on lookup timeout. Decide how missing-device routes and lookup errors should be
handled before changing these policies. No policy change is authorized by the
network testing task.

## Features under consideration

### FBX-012

**Inline provisioning in VM configuration** · Deferred

VM YAML entries can reference ordered taskfiles with a `taskfiles` list. These
files run through `stack provision`, `stack start --provision` or the explicit
`fbx vm provision <name> <taskfile>` command. Inline provisioning steps remain
unsupported and deferred. Consider allowing inline steps using the existing
`tasks` list format while retaining separate taskfiles. Inline execution timing,
rerun behavior and the command interface remain design questions. See
`pkg/config/config.go`, `pkg/config/provisioner.go` and `cmd/provision.go`.
The maintainer requested backlog tracking only; do not implement yet.

### FBX-011

**Support a shared SSH public key for batch VM creation** · Idea

`fbx stack create -f FILE` requires `ssh_pubkey` in every new VM definition.
`fbx stack start -f FILE` uses the same creation behavior and key requirement.
`fbx vm create` accepts `--ssh-pubkey` for imperative creation, while
`vm start` now starts existing instances only. A shared YAML key or default
could reduce repetition. Discuss its precedence relative to per-VM keys
before implementation; no shared-key mechanism is agreed.

### FBX-006

**Routed connectivity between FBX hosts** · Idea

Explore forwarding rules and NAT exemptions for distinct VM subnets connected over WireGuard. Decide which network policies belong in FBX and which are managed externally.

### FBX-007

**Additional VM data disks** · Idea

Consider attaching extra block devices and defining their ownership and deletion rules. Guest-mounted NFS was also discussed for shared storage.

### FBX-008

**Per-user configuration defaults** · Deferred

The current workflow uses CLI-created networks, explicit YAML files and the manager registry. Revisit automatic home configuration only on request.
