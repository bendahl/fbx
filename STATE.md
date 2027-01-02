# FBX development state

## Current focus

The maintainer approved the changelog draft and explicitly authorized adding,
committing and pushing it. `CHANGELOG.md` contains that draft unchanged, based
on `4d9bb6d`; consult Git history and remote refs for the published revision.
The working tree was clean at task start. Only CHANGELOG.md and STATE.md are
changed by this documentation task. No live resource operation was requested
or performed.

The changelog follows Keep a Changelog 1.0.0, covers every existing tag
(`v0.1.0`, `v0.2.0`, `v0.3.0`) in descending order, and uses annotated tag dates.
The tag inventory was checked against the remote during draft review.
Completion additions since `v0.3.0` remain under Unreleased. Entries describe
user-visible features, fixes, security improvements and breaking changes;
internal refactors, tests and dependency updates are omitted. Upgrade notes
cover the `0.2.0` creation/start split and taskfile format change, plus `0.3.0`
SSH trust and legacy public-metadata requirements. Version comparison links are
included, with the initial release linked to its tagged source.

## Verification

The approved changelog was checked against tagged source and existing user
behavior. All tag headings, annotated dates, ordering, section names and version
comparison link targets were verified. Diff whitespace and changed/new files
were reviewed, including sensitive-data checks.

Go 1.27.5 checks were rerun before the authorized commit and passed:
`gofmt -l .` (no findings), `go build ./...`, `go test ./...`,
`go test -cover ./...`, `go vet ./...` and `govulncheck ./...`.
Govulncheck found no vulnerabilities. Full uncached JSON tests and coverage ran
outside the sandbox to allow local Unix sockets. The JSON run passed 1,219
cases/subtests with zero skipped tests; packages without tests are reported
separately by Go. Full CLI package coverage remains 75.8%; the preceding
completion suite measured 100% statement coverage for all completion helpers.
Broader existing coverage gaps remain under [FBX-010](BACKLOG.md#fbx-010).
No root, KVM, systemd or running manager was needed. Live host acceptance was
not performed.

## Backlog and next step

The approved changelog work is complete, including authorization to commit and
push. No new outstanding backlog item was identified and no existing item is
closed. No further implementation or live host checks were requested. Preserve
running VMs and services; the agent shell is inside a guest and manager-host
operations must run on the manager host.

The preceding completion work is committed and pushed: VM candidates in
`db6a9b6`, network/image deletion candidates in `4d9bb6d`. Shared callbacks in
`cmd/completion.go` provide prefix filtering, sorting, selector guards and
error/no-file directives. VM/network candidates use peer-scoped manager lists
with one-second deadlines; image candidates use local `images.List` and work
without a manager. VM state filtering and YAML flag completion are retained.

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
