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

The manager can persist a reservation before client-side staging succeeds. Deletion can release the registry entry before the CLI removes its disk. Review retry and recovery behavior in `pkg/virtualmachine/start.go`, `pkg/manager/server.go` and `cmd/infrastructure.go`.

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

### FBX-010

**Expand lifecycle and privileged-manager tests** · In progress for Firecracker unit tests; other expansion remains Idea

The maintainer authorized function-by-function tests for `pkg/manager/firecracker.go`
and small extractions with narrow dependency injection where necessary. Follow
the [test plan](pkg/manager/firecracker_test_plan.md), including numeric boundaries,
state transitions and partial cleanup. Implement one function, verify it, prepare
its commit and wait for confirmation before committing and pushing; then proceed
to the next function. Comment helpers to explain their purpose. Steps 1 through
6 (`isRunning`, `copyBootAsset`, `api`, `freeIdentity`, `acl`, `close`) were
committed and pushed as `f3e1721`, `55b9f37`, `2ceb2a7`, `6d85ae1`, `c95e220`
and `c7ed727`. Step 7 (`stop`) is implemented and verified, awaiting commit
confirmation; startup remains pending.

The initial public-preview review measured 26.4% overall statement coverage and 7.3%
for `pkg/manager`. Image operations, VM orchestration and the SSH client had
0% package coverage. Prioritize peer authorization, per-user ownership,
persistence failures, partial-start cleanup and retry behavior when further
test work is authorized. See `pkg/manager`, `pkg/images`,
`pkg/virtualmachine` and `pkg/sshclient`.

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
