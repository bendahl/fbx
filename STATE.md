# FBX development state

## Current focus

VM lifecycle name completion is implemented on top of `c79c198`. The working
tree was clean at implementation start. The maintainer authorized committing
and pushing this work to `main`; consult Git history and remote refs for the
published revision. No live VM operation was requested or performed.

Previously, Cobra generated command/flag completion and YAML flag-value
completion, but lifecycle commands had no dynamic argument callbacks.
`cmd/vm_completion.go` now supplies the shared callback, wired into `vm start`,
`vm stop` and `vm delete` in `cmd/vm.go`:

- Start suggests stopped registrations; stop suggests running ones; delete
  suggests both. Names are sorted and filtered by the typed prefix.
- The existing `vm-list` API provides live state scoped to the Unix peer. There
  is no new manager operation or filesystem/host-identity lookup.
- A supplied name or explicit `--all`/`--file` suppresses further VM suggestions
  without querying the manager. YAML flag-value completion remains intact.
- Queries inherit the command context with a one-second maximum. Errors return
  Cobra error/no-file directives without printing manager errors or suggesting
  filesystem entries. Completion never executes lifecycle operations.

`cmd/vm_completion_test.go` covers the actual Cobra completion protocol, mixed
and empty states, prefixes, sorting, selectors, existing flag completions,
manager failures and virtual-time deadline propagation. README.md and
ARCHITECTURE.md describe the behavior. No dependencies or lifecycle semantics
changed, and no new outstanding backlog item was identified.

## Verification

Go 1.27.5 checks were rerun before the authorized commit and passed:
`gofmt -l .` (no findings), `go build ./...`,
`go test ./...`, `go test -cover ./...`, `go vet ./...` and `govulncheck ./...`.
Govulncheck was installed under `/tmp` and found no vulnerabilities. The focused
completion tests passed with 100% statement coverage for `completeVMNames`;
full CLI package coverage is 74.9%. Broader existing coverage gaps remain under
[FBX-010](BACKLOG.md#fbx-010).

An additional JSON test run exposed sandbox restrictions: Unix-socket creation
was blocked, causing one existing missing-socket test to fail and 24 API/socket
cases to skip. The rerun outside the sandbox passed 1,204 cases/subtests with
zero skipped tests; packages without tests are reported separately by Go.
Full uncached coverage was also rerun outside the sandbox. Tests use disposable
filesystems and injected operations; no root, KVM, systemd or running manager
was needed. Live shell/manager-host acceptance was not performed.

## Backlog and next step

The requested completion work is complete, including authorization to commit
and push. No further implementation or live host checks were requested. No
backlog entry is closed by this task. Preserve running VMs and services; the
agent shell is inside a guest and manager-host operations must run on the
manager host.

The preceding SSH host-key work is complete and maintainer-confirmed, including
injection, restart, deletion and manual public-metadata migration of one legacy
VM. Public-only `host.json` records accompany prepared disks; legacy startup
and provisioning require matching public metadata from a trusted source, with
no automatic migration or network-trust fallback. Creation/start repair missing
managed known-hosts registration and reject conflicts. Deletion journals public
identity before manager release and removes matching managed trust and VM files
before the journal. Missing metadata with remaining managed trust blocks
deletion; ordinary unmarked known-hosts entries remain untouched.

For separately authorized disposable-VM acceptance, use matching CLI/manager
builds and [the manual host checks](doc/vm.md#verify-host-key-handling-on-a-host).
Detailed cloud-init, manager-service restart, provisioning, IP reuse and
interrupted-deletion host checks were not separately reported. Broader lifecycle
recovery remains under [FBX-002](BACKLOG.md#fbx-002).

## Other retained context

- The baseline includes the approved manager startup/network test work and the
  startup responsibility refactor; privileged host acceptance remains separate.
  Route/firewall and asset-symlink policies remain unchanged under
  [FBX-015](BACKLOG.md#fbx-015) and [FBX-014](BACKLOG.md#fbx-014).
- The standalone-binary tag workflow/release work is complete in Git history.
- Ordered stack taskfiles are implemented. The maintainer confirmed the earlier
  stack provisioning flow; ordered multi-file host acceptance remains pending.
  Inline tasks remain deferred under [FBX-012](BACKLOG.md#fbx-012).
