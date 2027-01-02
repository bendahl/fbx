# FBX development state

## Current focus

Network and image deletion name completion is implemented on top of `db6a9b6`.
The working tree was clean at implementation start. The maintainer authorized
committing and pushing this work to `main`; consult Git history and remote refs
for the published revision. The preceding VM completion change was committed
and pushed as `db6a9b6`. No live resource operation was requested or performed.

`cmd/completion.go` now shares the existing VM completion mechanics across VM,
network and image callbacks: selector guards, prefix filtering, sorting,
error/no-file directives and command-context deadlines.

- `network delete` suggests the user's registered network names through the
  existing peer-scoped `network-list` API. Referenced networks remain subject to
  the existing manager deletion guard; completion does not check VM references.
- `image delete` uses `images.List` to suggest valid local `name:tag` directories
  without contacting the manager. Missing/empty registries yield no candidates;
  listing errors return the error/no-file directives without source diagnostics.
- Names and explicit `--all` selectors suppress further candidates without a
  lookup. Manager queries retain a one-second maximum. VM state filtering and
  `--file` selection/YAML flag-value completion are preserved.
- `newNetworkCommand` receives the existing CLI operations dependency; production
  network commands still use `manager.Call`. Image listing stays local. No new
  dependencies, manager operations or deletion behavior were introduced.

Relevant files: `cmd/completion{,_test}.go`, `cmd/{image,network,root}.go` and
`cmd/vm_completion{,_test}.go`. Tests exercise the actual Cobra protocol with
fake manager responses and disposable image directories, including tag prefixes,
invalid/staging entries, empty/error states, selectors, existing flags and
virtual-time deadlines. README.md and ARCHITECTURE.md describe the behavior.

## Verification

Go 1.27.5 checks were rerun before the authorized commit and passed:
`gofmt -l .` (no findings), `go build ./...`,
`go test ./...`, `go test -cover ./...`, `go vet ./...` and `govulncheck ./...`.
Govulncheck found no vulnerabilities. The focused completion suite has 100%
statement coverage for `completeNames`, `completeNetworkNames`,
`completeImageNames` and `completeVMNames`; full CLI package coverage is 75.8%.
Broader existing coverage gaps remain under [FBX-010](BACKLOG.md#fbx-010).

Full uncached JSON tests and coverage ran outside the sandbox to allow the
existing local Unix-socket tests. The JSON run passed 1,219 cases/subtests with
zero skipped tests; packages without tests are reported separately by Go.
No root, KVM, systemd or running manager was needed. Live shell/manager-host
acceptance was not performed. Documentation paths/anchors, diff whitespace and
changed/new files were reviewed, including sensitive-data checks.

## Backlog and next step

The requested network/image completion work is complete, including authorization
to commit and push. No new outstanding backlog item was identified and no
existing item is closed. No further implementation or live host checks were
requested. Preserve running VMs and services; the agent shell is inside a guest
and manager-host operations must run on the manager host.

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
