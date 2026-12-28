# FBX development state

## Current focus

The SSH host-key work is complete and maintainer-confirmed. The maintainer
authorized committing and pushing these changes, then creating and pushing the
next minor-version tag using the existing format. Git history and remote refs
record publication. Preserve the running development VM and services.

For this one legacy VM, read-only guest checks and the maintainer's manager
listing established matching public identity. A public-only `host.json` was
generated and validated outside the repository; the private key was never read.
The maintainer confirms that the new SSH host-key injection, restart and deletion
work, and that this legacy VM was migrated using manually generated public
metadata (`host.json`, singular in the implementation). The SSH host-key work
is checked off; the pending host confirmation is resolved.
The agent shell is inside the guest, so manager-host commands must be run on
the manager host.
No VM-specific identifiers, addresses or keys are recorded here.

Implemented the maintainer-approved replacement for the pending SSH host-key
work, based on `bc9e9fc`.
The superseded guest publisher, console polling and manager key API/cache are
gone. The manager has no host-key handling. No guest or host service was changed
and no live VM lifecycle operation was performed during this work.

The client generates a fresh Ed25519 host keypair during creation and injects it
into the unpublished ext4 disk with `debugfs`. The root-owned private/public files
under `/etc/ssh` have modes `0600`/`0644`. It reads both files back, checks their
type/ownership/mode and syncs the disk. Its protected temporary private-key files
are removed before injection returns; cleanup failure prevents VM publication.
Only the guest disk retains a private key after successful injection. The seed
contains no host key, stays until deletion, and preserves the injected key with
`ssh_deletekeys: false` and an empty `ssh_genkeytypes` list. Cloud-init stays on.

`host.json` (public ID/name/IP/key) is published with the disk. Creation registers
the IP and immutable `fbx-<id>` alias in the user's known_hosts, marked `fbx:<id>`,
while the VM is still stopped. Create/start repair missing registration from this
metadata and reject conflicting trust. Provisioning only checks trust, uses
strict verification for every command/transfer, and checks SSH before asking for
sudo credentials. There is no bootstrap connection/helper, extra restart or
first-start enrollment wait. Existing login-key behavior is retained; OpenSSH
public text keys and comments are accepted, options/multiple keys are rejected.

Deletion journals the public identity before manager release, removes only the
matching managed trust and VM files, and removes the journal last. Retries cover
lost replies, absent registrations, partial cleanup and IP/name reuse. Pending
deletion blocks create/start/provisioning for that name. Missing metadata with
remaining managed trust fails safely; legacy/unprepared VMs without managed trust
can still be deleted. Create/start/delete share a per-user lifecycle lock.
The manager retains generic immutable-ID guards and durable registry writes;
no SSH key enters its protocol or persistent state.

Relevant files: `pkg/disk/host_key{,_test}.go`, `pkg/guest/seed{,_test}.go`,
`pkg/virtualmachine/{start,stage,host_key,delete,state}.go`, `pkg/localstate`,
`pkg/sshclient/{client,known_hosts}.go`, the CLI lifecycle/provisioning adapters,
and their tests. Documentation describes creation-time trust and deletion.

## Verification

Go 1.27.5 checks were rerun before the authorized commit and passed:
`gofmt -l .` (no findings), `go build ./...`,
`go test ./...`, `go test -cover ./...`, `go vet ./...`, and `govulncheck ./...`.
The full JSON test run recorded 1,171 passing cases/subtests and no skipped test
cases; packages without tests are reported separately by Go. Relevant disk,
guest, VM, SSH, local-state, manager and CLI race checks passed, including a
refreshed VM race run after the final regressions. Govulncheck found no
vulnerabilities. Documentation paths/anchors, diff whitespace and changed/new
files' secret-pattern checks passed.

Coverage is 62.9% overall, 93.2% disk, 88.0% guest, 88.3% VM lifecycle and 87.3%
local state. The new injector has 86.3% coverage; strict SSH invocation/readiness
functions have 100%, and known-hosts editing has 89.8%. Untouched transfer code
keeps overall SSH-package coverage at 42.3%; broader gaps remain under FBX-010.
The pre-commit sandbox build/vet attempts could not download dependencies;
reruns passed outside the sandbox with caches under `/tmp`. Full tests and an
uncached JSON coverage run also passed outside the sandbox so local Unix-socket
tests were exercised. No tests were skipped. Seed behavior is tested
with a fake ISO tool. The maintainer confirms working host-key injection,
manual legacy migration, restart and deletion on the host.

Tests use recording commands and disposable filesystems, not root/KVM/systemd.
The real offline ext4 test verifies private/public installation, replacement,
metadata permissions and temporary private-file cleanup. Additional native
staging coverage checks key cleanup before seed creation and unchanged templates.
Trust tests cover conflicts, revocation, hashed/unrelated records, exact removal,
concurrent registration and IP reuse; lifecycle tests cover retries, identity
validation, legacy rejection, deletion journals and replacement reservations.
The maintainer's host confirmation covers working injection, manual legacy
migration, restart and deletion. Detailed cloud-init checks, manager-service
restart, sudo/file provisioning, replacement at the same IP and interrupted-
deletion retries were not separately reported; do not infer those results.
The pre-commit review covered all 35 changed/new files, documentation paths and
anchors, implementation consistency, diff whitespace and sensitive-data patterns.
No sensitive-data pattern findings were detected.

## Backlog and next step

FBX-004 (provisioning host authentication) is complete and removed from BACKLOG.md:
new VMs have pinned trust before first boot and provisioning verifies it strictly.
The maintainer has now confirmed injection, manual legacy migration, restart and
deletion; the SSH host-key work is checked off.
[FBX-002](BACKLOG.md#fbx-002) remains open for broader creation/privileged cleanup
recovery; its client-side deletion gap is addressed. [FBX-010](BACKLOG.md#fbx-010)
remains open for broader testing gaps. No other item is closed by this work.

Next on resumption: await authorization for any further implementation or live
host checks; the SSH host-key work and requested legacy migration are confirmed.
Legacy start/provisioning currently require matching public metadata; stop is
unchanged. Deletion without metadata leaves ordinary unmarked known-hosts entries
alone, but refuses before stopping/unregistering a VM if its managed marker
remains. The maintainer requested this one-off metadata setup, not compatibility
code changes.

For subsequent disposable-VM acceptance, use matching CLI/manager builds and
follow [the manual host checks](doc/vm.md#verify-host-key-handling-on-a-host)
for any separately requested checks beyond the reported results. Existing disks
without `host.json` require matching public metadata, obtained from a trusted
source, or explicit recreation after backing up needed data. Manual metadata
migration is maintainer-confirmed;
no automatic migration or network-trust fallback exists.

## Other retained context

- The baseline includes the approved manager startup/network test work and the
  startup responsibility refactor; privileged host acceptance remains separate.
  Route/firewall and asset-symlink policies remain unchanged under
  [FBX-015](BACKLOG.md#fbx-015) and [FBX-014](BACKLOG.md#fbx-014).
- The standalone-binary tag workflow/release work is complete in Git history.
- Ordered stack taskfiles are implemented. The maintainer confirmed the earlier
  stack provisioning flow; ordered multi-file host acceptance remains pending.
  Inline tasks remain deferred under [FBX-012](BACKLOG.md#fbx-012).
