# Firecracker unit test plan

Tracks the function-by-function work authorized under [FBX-010](../../BACKLOG.md#fbx-010).
Complete one function, run the required checks, prepare its commit and wait for
maintainer confirmation before committing and pushing. Continue to the next
function only after that step. Steps 1 through 7 were committed and pushed as
f3e1721, 55b9f37, 2ceb2a7, 6d85ae1, c95e220, c7ed727 and 5da925f. Step 8 is
implemented, verified and approved for commit and push. It completes the agreed list.

Use Go's standard testing tools, real temporary files and channels wherever
possible. Unit tests must not require root, KVM, systemd or installed Firecracker.
Introduce only small extractions and instance-owned dependency injection where
host effects prevent isolated tests. Explain each helper's purpose and test seam
in a comment. Avoid mutable package-level hooks and new dependencies.

## 1. isRunning

- Nil and empty maps, absent keys and nil entries report stopped.
- Open completion channels report running; closed channels report stopped.
- A nil completion channel currently reports running; document this behavior.
- Closing one process's channel updates its status without affecting another.
- Use maps and channels directly; no refactoring, processes or mocks.

## 2. copyBootAsset

- Verify exact copied contents and mode 0444 for ordinary input.
- Exercise sizes 0, 1, 2, limit-1, limit and limit+1. The accepted range is
  1 through 512 MiB inclusive. Assert oversized readers are consumed only through
  limit+1 bytes, including for a much longer source.
- The extracted copyBootAssetContent helper takes a writer, letting generated
  input and io.Discard exercise the real 512 MiB boundaries without large files
  or allocations. File creation and permissions remain in copyBootAsset.
- Existing files and symlinks must not be overwritten; missing parent directories
  return errors. Test reader errors before and after partial output and a writer
  failure using a pipe whose reader is closed.
- Use real temporary files and a small error/counting reader. Failed copies
  currently leave the created file behind; changing this policy is separate work.
- Do not add a filesystem abstraction just to force rare chmod or close failures.

## 3. api

- Assert exactly one request, including method, path, decoded JSON and content type.
- Check success statuses 200, 201, 204, 298 and 299, rejection at 300 and representative
  400/500 errors. Exercise the lower rejection branch with terminal status 101
  and explicit connection closure.
- Informational status 199 followed by 200 succeeds; 199 followed by connection
  closure fails. A standalone informational response does not directly reach
  FBX's status comparison because the HTTP transport waits for a final response.
- Diagnostic body lengths 0, 1, 4095, 4096 and 4097 verify complete shorter bodies
  and truncation at 4096 bytes. Preserve endpoint and status in every HTTP error.
- Unsupported JSON input, invalid methods and invalid URLs fail before any
  request arrives. Missing sockets, pre-canceled/expired contexts and cancellation
  during a blocked request return errors. Synchronize with channels and bound
  calls to prevent hangs.
- Retain a real temporary Unix socket; no transport mock is needed. Record any
  permission-based skip when the execution sandbox disallows sockets.
- Keep API tests in firecracker_api_test.go. Commented helpers manage short
  socket paths, server cleanup, independent request counts and bounded contexts.
- A temporary source overlay making api return nil without sending anything
  failed the request-delivery assertion, checking the earlier false positive.
- Required checks and focused race detection passed; api statement coverage is 100%.

## 4. freeIdentity

- Select the first available identity, skip an occupied first identity, and select
  the last when it is the only free one. Exercise candidates adjacent to both ends.
- Assert lookup and return values stay within 60000 through 64999 inclusive:
  never inspect or accept 59999 or 65000. Exhausting all 5000 candidates fails.
- Skip identities held by tracked processes, including exited entries that have
  not been removed, and candidates with an existing user or group.
- Unexpected lookup errors must not make a candidate available. The current
  behavior skips such candidates rather than returning their lookup error.
- Inject only user/group lookups; use real maps and the production range.
- The commented identityLookups seam is owned by each server. Nil functions
  resolve to os/user on a local copy; no global overrides or host account setup.
- Accept wrapped typed absence errors; reject generic missing-file errors and
  user/group error-type mismatches. Test default and injected dependencies with
  all identities tracked, without querying any account database.
- Required checks passed; freeIdentity statement coverage is 100%.

## 5. acl

- Verify grant/removal arguments and the fixed target /proc/self/fd/3.
- A small helper process reexecuting the Go test binary verifies the actual disk
  is inherited as descriptor 3. A recording runner alone cannot establish this.
- Missing tools, closed descriptors and command failures return errors; command
  failures preserve exit information and diagnostics.
- Extract only tool resolution/command execution as needed, supporting ExtraFiles.
  Follow the existing per-operation runner pattern in pkg/disk; its runner cannot
  be reused unchanged because it does not support inherited descriptors.
- The commented per-process processCommands seam and runProcessCommand adapter
  live in command.go. Native defaults preserve trusted executable resolution,
  combined diagnostics and context handling without mutable global overrides.
- Verify grant/removal forwarding for identities 60000 and 64999, missing-tool
  errors without execution, unchanged resolver errors and wrapped command errors.
- Child fixtures verify the actual descriptor target, exit status 7, stdout and
  stderr, and rejection of closed disks. Fixture commands have a test-only timeout.
- No numeric range or execution timeout is enforced by acl itself. Do not invent
  one in its tests; identity selection owns the permitted UID/GID range.
- Required checks passed; acl, withDefaults and runProcessCommand statement
  coverage is 100%.

## 6. close

- Normal cleanup kills and awaits a surviving process, removes its owned TAP,
  unmounts the disk, removes the ACL, closes the disk and removes the jail.
- Cover no process, already-exited and running processes; no, partial and complete
  resource acquisition; missing TAPs; and TAPs not owned by this attempt.
- Unmount success, EINVAL and ENOENT permit subsequent cleanup. Unexpected
  unmount errors currently return early; characterize the remaining resources
  before considering a change to that policy.
- Verify cleanup ordering and combined errors from TAP deletion, ACL removal,
  descriptor closure and jail removal where practical without broad filesystem
  mocking.
- Check the TAP command's five-second context and cancellation behavior using
  controlled operations. The post-kill process wait currently has no timeout;
  do not assume an upper bound on the whole cleanup operation.
- Use real temporary directories/files, injecting only privileged effects and
  process control. Keep the shared network outside per-VM cleanup.
- processCleanup in cleanup.go injects only TAP lookup/commands, unmount and jail
  deletion, with native defaults. Deletion is normally real and replaced only
  for deterministic failure tests; file closure and process killing stay native.
- An owned child process verifies SIGKILL and that resource cleanup waits for
  the completion channel. Fixture cleanup also waits for its goroutines on failure.
- Use standard-library testing/synctest to verify the TAP context immediately
  before and at five seconds without wall-clock sleeps. Normal command completion
  cancels its context. No production timer or timeout policy is changed.
- Required checks and focused race detection passed; close and its cleanup
  defaults have 100% statement coverage. No host mounts, TAPs or ACLs are changed.

## 7. stop

- A running process receives exactly SendCtrlAltDel. Exit during the grace period
  permits cleanup; expiration triggers forced cleanup. API failure still cleans up.
- Cover absent, exited and running processes plus stale registered resources.
  Missing resources succeed; mismatching/unreadable TAP ownership blocks deletion.
- Check the two-second API context, five-second grace period and five-second
  stale-TAP command context. Exercise completion before and timeout at expiration
  using controlled waits, not real multi-second sleeps.
- If completion and timeout are simultaneously ready, assert safe cleanup without
  requiring a particular select outcome.
- Preserve VM definitions, saved disk data and shared networks. Return cleanup
  failures and verify current removal of the running entry before cleanup finishes.
- Use maps, channels and temporary directories; inject API, privileged operations
  and waits as needed. Do not assume a seven-second total shutdown limit.
- stopOperations in stop.go keeps per-server requests, cleanup and commands
  explicit; internal sysfs/jail roots default to the existing host paths. Alias
  reads and normal jail deletion stay real, without a filesystem abstraction.
- Virtual-time cases check the request context just before/at two seconds and
  cleanup entry just before/at the five-second grace boundary. A timed-out request
  is followed by the full grace period; these observations are not a total timeout.
- Real alias fixtures cover whitespace, empty/wrong owners, missing alias files
  and directory read failures independently of root permissions. Retry failed
  stale-TAP deletion and repeat cleanup after resources are absent.
- A real Unix-socket case exercises the default API and process.close together;
  privileged process cleanup effects still use the previously tested fixture.
- Required checks and focused race detection passed; stop and its defaults have
  100% statement coverage. Registry/disk retention and pre-cleanup removal of the
  running entry are explicitly checked, including cleanup failures.

## 8. start

- Small extractions separate asset opening/validation and Firecracker configuration
  from lifecycle orchestration. Use a temporary jail base and narrow instance-owned
  dependencies for account lookup, host operations, process control and waits.
- Normal startup launches the jailer and sends all six configuration requests in
  order, registering the process only after InstanceStart succeeds.
- Already-running starts have no effects. Previous-instance cleanup errors abort.
- Real file fixtures cover missing files, symlinks, directories, FIFOs, hard links,
  ownership mismatch and access modes. Link count 1 is accepted; 0 and 2 are
  rejected. An open file subsequently unlinked supplies a zero-link fixture for
  extracted validation without changing host ownership.
- Check both architecture-specific console values, jailed paths, root/seed drive
  flags, MAC and TAP. Minimum/maximum accepted CPU and memory values reach the API
  unchanged. Resource rejection boundaries remain in config tests: CPU 0/1/32/33,
  memory 127/128/1048576/1048577 MiB and disk -1/0/16384/16385 GiB.
- Existing jails, missing release targets, asset/copy/ACL/mount/network/launch
  failures each abort and clean only acquired resources. A pre-existing TAP must
  never be deleted as owned by the failed attempt.
- Socket readiness before the deadline proceeds; early process exit reports
  diagnostics. Already-canceled contexts, shorter parent deadlines and expiry
  while waiting prevent successful startup. Verify the 25-second context budget
  never extends the parent deadline; it is not a hard limit on the whole start.
- Control the 50 ms polling wait rather than using wall-clock sleeps. Do not
  impose an ordering when exit and cancellation become ready simultaneously.
- Fail each API step, including first and last: no subsequent requests, no running
  registration and cleanup of owned resources. Preserve original and cleanup errors.
- Process exit triggers cleanup; an older process's exit must not clean up a
  replacement registered under the same key. Synchronize watcher tests explicitly.
- startOperations in start.go keeps host effects and internal jail/release paths
  local to the server. Asset validation, jailer arguments, native launch,
  readiness, API configuration and exit supervision have commented extractions.
  Tests keep filesystem operations real and substitute only host dependencies;
  native launch reexecutes an owned Go test child. No new dependencies are needed.
- Virtual-time tests check readiness at zero, before/after the 50 ms poll and
  the last poll before expiry; startup expires at 25 seconds or a shorter parent
  deadline. Configuration remains live immediately before expiry and times out
  at expiry, including during the final boot action. Concurrent exit/cancellation
  may return either diagnostic without registering the failed process.
- The pre-existing asset logic follows in-root symlinks despite O_NOFOLLOW.
  Tests characterize acceptance plus target ownership validation, while an
  escaping symlink is rejected. This differs from the original expectation of
  rejecting all symlinks; policy review is separate [FBX-014](../../BACKLOG.md#fbx-014).
- Injected failures cover previous cleanup, bridge/account lookup, ACLs, mount,
  each TAP command, launch and all six API requests. Temporary files additionally
  cover missing home/assets/release, exhausted identities, invalid boot size,
  jail collisions, invalid disk/console targets and early-exit diagnostics.
  Assertions check ownership handoff, descriptor closure, file/state retention,
  no later requests and preservation of original plus rollback errors.
- Required checks and focused race detection passed. start has 98.7% statement
  coverage; startup helpers have 100%. The unforced branch is failure to create
  the inner jail directory after exclusive stage creation. No broad filesystem
  mock was added to force this or rare close errors. Manager coverage is 49.7%,
  overall 49.6%; real jailer/mount/network interoperability remains a host check.

## Verification for each step

Run formatting review, build, full tests, coverage, vet and govulncheck before
requesting commit confirmation. Measure the function's statement coverage and
review its assertions independently of that percentage. Keep checks runnable in
ordinary Linux containers; record unavailable checks and socket skips. Real
jailer, mount and network interoperability remains an opt-in host check.
