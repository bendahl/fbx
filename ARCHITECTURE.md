# FBX architecture

## 1. Introduction and goals

FBX manages Firecracker microVMs on a single Linux host. Developers define
VMs, share image templates and networks, and provision guests. Host administrators
install and authorize the service. Maintainers work across two privilege levels
and two distinct Unix socket interfaces.

The main quality goals are guest isolation, predictable restarts, and a small
privileged interface. Section 10 gives concrete checks for these goals.

## 2. Architecture constraints

- **Host** — Linux amd64 or arm64, systemd, KVM, TUN/TAP, cgroup v2 and a
  filesystem supporting POSIX ACLs. Networking requires iproute2, nftables and
  host IPv4 forwarding. Each VM launches through the Firecracker jailer.
- **Guest** — Raw ext4 filesystem or raw disk containing an ext4 root, with a
  compatible kernel and initramfs in `/boot`. Guest setup relies on cloud-init
  NoCloud, OpenSSH and sudo. The host uses e2fsprogs and xorriso.
- **Implementation** — Go 1.27 (minimum 1.27.5), Cobra commands and flags, standard-library tests, YAML v4
  for configuration and `golang.org/x/crypto/bcrypt` for password hashing.
  See [AGENTS.md](AGENTS.md) for development rules and the
  [documentation](doc/README.md) for installation and usage.

## 3. Context and scope

The manager controls resources on its own host. Image preparation and SSH
provisioning run on the client side under the invoking user's account.

```mermaid
flowchart TB
    User[VM user] --> CLI
    Admin[Host administrator] --> Installer
    subgraph FBX
        Installer[Installer]
        CLI[Local CLI]
        Manager[Host manager]
        CLI -->|HTTP over Unix socket| Manager
    end
    Installer -->|HTTPS| Releases[GitHub releases]
    Installer -->|Installs unit| Systemd[systemd]
    Systemd -->|Supervises| Manager
    CLI -->|HTTPS| Images[Raw image provider]
    CLI -->|SSH| Guest[Guest OS]
    Manager -->|Launch via jailer| FC[Firecracker]
    Manager -->|Private Unix API| FC
    FC -->|Runs| Guest
```

## 4. Solution strategy

One executable provides the CLI and the systemd entry point, `fbx __serve`.
`build.sh` embeds the Git version in Go build metadata. The CLI reads its own
metadata and the installed manager's metadata locally for `fbx version`.
The tag-push workflow in `.github/workflows/tag-build.yml` runs unit tests and
cross-compiles Linux amd64 and arm64 binaries with CGO disabled through
`build.sh`. It publishes the raw `fbx-linux-amd64` and `fbx-linux-arm64` binaries
as separate assets on the tagged GitHub Release, alongside `SHA256SUMS`, `LICENSE`
and `NOTICE`. The publishing step uses the runner's GitHub CLI and the workflow
token with `contents: write`. New releases require an existing tag and use
generated release notes. Reruns replace only the named assets and publish a draft
after successful upload; runs for the same tag are serialized.
The CLI prepares user-owned files. The root manager reserves identities and
addresses, configures host resources and supervises one jailed process per VM.
The manager persists definitions across restarts and tracks live processes in
memory. Each VM has its own writable copy of a reusable image template.

## 5. Building block view

| Source | Responsibility |
| --- | --- |
| `main.go`, `cmd/` | Execute the Cobra command tree, which defines flags, help and shell completion. Handle prompts and results. |
| `pkg/config` | Decode strict YAML, apply defaults and validate settings and task types. |
| `pkg/release` | Install the service, upgrade the Firecracker and jailer pair, and replace the manager executable. |
| `pkg/virtualmachine` | Keep client-side reservation and staging separate from starting an existing VM. |
| `pkg/images`, `pkg/digest` | Register tagged templates, cache raw downloads and verify configured digests. |
| `pkg/disk`, `pkg/guest` | Import and resize ext4 disks, extract boot files, generate credentials and build the NoCloud seed. |
| `pkg/manager/client.go`, `server.go` | Define the local request protocol, identify callers, dispatch operations and persist state. |
| `pkg/manager/network.go`, `firecracker.go` | Allocate IPv4 addresses, manage networking, prepare jails and call the Firecracker API. |
| `pkg/provisioner`, `pkg/sshclient` | Plan and execute ordered tasks, run OpenSSH and stream file transfers. |
| `pkg/host` | Locate host utilities in system binary directories. |

## 6. Runtime view

### 6.1 Creation and startup

```mermaid
sequenceDiagram
    participant C as User CLI
    participant M as Root manager
    participant F as Jailed Firecracker
    Note over C,M: fbx vm create or fbx stack create -f
    C->>M: Look up VM by name
    alt New VM
        C->>C: Validate registered image and SSH public key
        C->>M: Reserve VM
        M->>M: Save ID, MAC, IP and settings
        M-->>C: Return reservation
    else Existing VM
        M-->>C: Return saved definition
    end
    opt VM directory is missing
        C->>C: Stage disk and inject a fresh SSH host keypair
        C->>C: Verify injection and remove temporary private-key files
        C->>C: Publish disk, public metadata, boot files and seed
    end
    C->>C: Register public host key in known_hosts
    Note over C,M: fbx vm start
    C->>M: Look up existing VM
    M-->>C: Return saved definition or missing error
    C->>M: Start VM
    M->>M: Prepare bridge, TAP, disk access and jail
    M->>F: Launch through jailer
    M->>F: Configure machine, boot source, drives and NIC
    M->>F: InstanceStart
    F-->>M: Accepted
    M-->>C: Report successful start
```

`fbx vm create` takes command-line settings and prepares a stopped VM using
registered images and networks. `fbx stack create -f FILE` registers every listed
network, then image, then VM, in name order within each kind. It preserves
existing VM definitions and completes missing staging on retries. Matching
images and networks are reused; conflicting definitions fail. Stack creation
stops on the first failure, retains earlier work and performs no pruning or startup.

`fbx stack start -f FILE` runs the same creation phase as `stack create`, then
starts all listed VMs in name order through the shared CLI startup helper.
Creation failures prevent the startup phase and retain completed work. Startup
attempts every listed VM and accumulates failures while retaining successful
starts. Existing VM definitions and disks are preserved; the manager treats
starting an already running VM as a no-op. Files containing only networks or
images create those resources without starting VMs. `--provision` adds a final
provisioning phase after all VMs start successfully; creation or startup errors
prevent that phase. Without the flag, taskfile references are ignored.

`fbx vm start` requires an existing registration and prepared assets. It does
not reserve instances or stage missing disks. It accepts exactly one selector:
a VM name, `--all` for the invoking user's registered VMs, or `--file` (`-f`)
for the names in a YAML file's `vm` map. File selection ignores creation settings
and uses the saved definitions. It validates the file and every VM name before
starting anything, rejects files with no VMs, then attempts all selected names
in alphabetical order and returns combined errors for missing or failed VMs.
Named and `--all` startup retain their existing stop-on-first-error behavior.
Startup returns when Firecracker accepts the boot action. Guest boot, cloud-init
completion and SSH readiness can follow later.

During client-side staging, `pkg/disk.InjectHostKey` generates a unique Ed25519
server keypair and uses `debugfs` to install it in the unpublished ext4 disk.
The files under `/etc/ssh` are root-owned, with private/public modes `0600` and
`0644`. The injector reads back both files, verifies type/ownership/permissions,
syncs the disk and removes all temporary private-key files before returning.
Command files and diagnostics never include private-key contents. Injection or
private-file cleanup failure prevents publication of the staged VM.

The client publishes `host.json` (ID/name/IP/public key) atomically with the disk,
then registers its IP and immutable `fbx-<id>` alias in the user's known_hosts,
marked `fbx:<id>`. Retried creation preserves the disk and key; create/start can
repair missing trust from public metadata, but reject conflicts. Cloud-init uses
`ssh_deletekeys: false` and an empty `ssh_genkeytypes` list; sshd is configured
for the injected Ed25519 key. Host keys never enter the seed or manager registry.
Cloud-init stays enabled and the seed remains until deletion. No enrollment
connection, guest helper, console publication or extra boot is required.
Existing directories without public metadata require restoration or explicit
recreation after backing up data; startup never changes their keys.

### 6.2 Shutdown and deletion

The manager requests `SendCtrlAltDel`, waits up to five seconds after the
request and kills a surviving process. Cleanup removes the TAP, disk mount,
temporary ACL and jail. Service shutdown stops the VMs it supervises.

`fbx vm stop` accepts exactly one selector: a name, `--all`, or `--file` (`-f`).
Start and stop share CLI selector validation and strict YAML VM-name loading.
For file selection, the CLI validates every name, lists the user's VMs once,
then stops only listed names marked running, in alphabetical order. Missing
and already stopped VMs are skipped. A VM disappearing between listing and
stopping is also ignored; other stop failures are collected while remaining
selected VMs are attempted. Named stop retains its existing missing-VM error,
and `--all` continues using the manager's batch stop. Stop retains registrations,
disks, IP reservations, image templates and network definitions. Normal runtime
cleanup still removes per-launch resources; no deletion request is sent.

`fbx stack stop -f FILE` uses the same VM-name validation and file-selected stop
helper as `vm stop -f`. It requires a file containing at least one valid VM name,
ignores creation settings and image/network definitions, and retains all
persistent resources. Manager operations and ownership checks are unchanged.

Before releasing a VM, the CLI journals its public ID/name/IP/key under
`~/.local/share/fcimages/deletions/<name>.json`. The manager stops the VM and saves
the registry without its entry. Named lifecycle requests carry the immutable ID
to reject stale requests against a replacement VM. The CLI removes only the
matching managed known-hosts entry, then the VM directory, then the journal.
Retries reconcile absent registrations, lost replies and partial cleanup without
deleting a replacement's trust. Pending deletion blocks create/start of the same
name. A stopped VM retains trust, reserves its IP and protects its network.
Legacy/unprepared VMs can be deleted without host metadata only when no managed
entry for that ID remains; missing metadata must not silently orphan trust.

`fbx stack delete -f FILE` deletes listed VMs and disks before listed networks and
images. It ignores absent resources, continues after individual errors and
returns accumulated failures. Unlisted resources are retained; a network still
referenced by an unlisted VM remains protected by the manager. File deletion
uses names only and does not require the creation settings to remain valid.

### 6.3 Provisioning

`fbx vm provision <name> <taskfile>` is a separate command. A taskfile contains
an ordered top-level `tasks` list. Each named task selects one provisioner:
`bash`, `script`, `cp` or `download`. `--plan` renders tasks locally.
Provisioning execution looks up a running VM, waits up to 30 seconds for SSH,
then streams task output and stops on the first failure. Relative host paths
resolve from the taskfile directory. Transfers run as the SSH user and skip
symlinks. The client checks saved public identity and managed known-hosts
registration before asking for sudo credentials. All commands/transfers use
strict host verification and the immutable alias, with automatic key updates and
agent forwarding disabled. Provisioning does not modify trust. Host-key and
login-authentication failures stop readiness retries immediately.

VM YAML entries may reference separate taskfiles using a `taskfiles` list,
alongside `image`. Absolute paths are used directly; relative paths resolve from
the supplied stack file's directory. Files run sequentially in their listed order,
including repeated paths. The field is CLI-only (`json:"-"`), so the manager
protocol and saved VM definitions do not contain these paths.

`fbx stack provision -f FILE` validates the VM names and runs referenced
taskfiles in VM-name order through the existing VM provisioning runner. VMs
with omitted or empty taskfile lists are skipped. Creation settings are ignored;
referenced VMs must already be running. Each taskfile retains its
stop-on-first-error behavior. A failed taskfile or blank path string stops that
VM's remaining files. Errors are accumulated while remaining VMs are attempted,
and successful work is retained. References come from the supplied file on every
run, including for existing VMs; no provisioning history is stored.

`stack start --provision` uses the same runner after its creation and startup
phases succeed. Both stack flows accept the existing sudo-password prompt and
SSH identity options. `stack provision --plan` renders taskfiles offline; start
does not expose a plan flag. Relative script and transfer paths continue to
resolve from the referenced taskfile's directory. Provisioning stays in the CLI;
manager ownership checks and provisioner implementations are unchanged.

### 6.4 Lifecycle

These are observable conditions. `Reserved` describes a saved definition
whose VM directory has yet to be published. The CLI reports it as stopped.

```mermaid
stateDiagram-v2
    [*] --> Reserved: Save definition and IP
    Reserved --> Stopped: Publish VM directory
    Reserved --> [*]: Delete
    Stopped --> Running: Start accepted
    Running --> Stopped: Stop, process exit or service shutdown
    Stopped --> [*]: Delete
```

## 7. Deployment view

### 7.1 Host and network

The administrator or an authorized user starts `fbx.service` explicitly. It runs in a private mount namespace. Each named
subnet has one host bridge, created on first use. Multiple guests can share it.

```mermaid
flowchart LR
    subgraph Host[Linux host]
        A[VM A] --- TA[TAP A]
        B[VM B] --- TB[TAP B]
        TA --- Bridge[Shared bridge]
        TB --- Bridge
        Local[Host applications] -->|Direct guest IP| Bridge
        Bridge --> NAT[IPv4 forwarding and nftables NAT]
    end
    NAT --> Internet[Internet]
```

The manager checks private IPv4 subnets against registered networks and host
routes. The first usable address is the gateway. Guests get an explicit free
IP or the next available one. A missing `default` network is allocated from
available `/24` ranges within `172.29.0.0/16`.

The host administrator enables `net.ipv4.ip_forward`. FBX masquerades
outbound traffic and restricts forwarding between FBX bridges and new inbound
forwarded connections. Same-bridge guests can communicate directly. Stop
retains the bridge and rules. Start recreates missing networking after reboot.

### 7.2 Filesystem layout

After confirmation, `fbx manager upgrade` runs as root and atomically replaces
the manager with the invoking CLI executable. It compares the binary of the
service's main process with the installed file. A different running build
triggers a separate restart prompt. A deferred restart keeps the current
process and guests running until service shutdown.

| Location | Managed by | Contents and lifetime |
| --- | --- | --- |
| `/etc/systemd/system/fbx.service`, `/usr/local/libexec/fbx` | Installer | Persistent unit and installed manager executable. |
| `/opt/fbx/firecracker/` | Installer | Versioned release directories and active `current` symlink. |
| `/run/fbx/manager.sock` | Manager | CLI API socket for the service lifetime. |
| `/var/lib/fbx/state.json` | Manager | Persistent VM and network registry, including IP reservations. |
| `/var/lib/fbx/jails/<id>/` | Manager | Per-launch `console.log` and jail tree. The API socket is at `firecracker/<id>/root/api.sock` relative to this directory. |
| `/var/tmp/fcrawimg/<uid>/` | User CLI | Raw cache and temporary `.raw-*` downloads. Template deletion retains the cache. |
| `~/.local/share/fcimages/images/<name>:<tag>/` | User CLI | Template disk, kernel, initramfs and `source.json` until image deletion. |
| `~/.local/share/fcimages/vms/<id>/` | User CLI | Writable `rootfs.ext4`, `kernel`, `initrd`, `seed.iso` and public `host.json` until VM deletion. |
| `~/.local/share/fcimages/deletions/<name>.json` | User CLI | Public recovery identity until known-hosts and VM-file cleanup complete. |
| `~/.ssh/known_hosts` | User and CLI | Managed IP/instance host-key entries from creation until deletion; unrelated entries are preserved. |

Image imports use sibling `.image-*` directories. The VM parent directory holds
`.vm-*` and `.seed-*` staging directories and a per-user `.lifecycle.lock`.
Injection uses a private `.host-key-*` directory inside unpublished staging and
removes it before returning. The SSH directory contains `.fbx-known-hosts.lock`.

## 8. Crosscutting concepts

- **Host access.** Root installs and upgrades the release. Systemd authorizes
  service control. The manager accepts JSON via `POST /manage` on its
  `root:fbx` socket (mode `0660`). It reads `SO_PEERCRED`, rejects UID 0
  clients and scopes VM and network lookups by UID.
- **Jail isolation.** The manager checks asset ownership and file type,
  copies boot assets into the private jail with mode `0444` and bind-mounts
  the disk with a temporary ACL. The jailer drops to a free UID/GID pair
  from 60000–64999. Identity selection accepts per-server user/group lookup
  functions, defaulting to `os/user`; unit tests replace only these queries
  without relying on host accounts or mutable global hooks.
  Asset opening through `os.Root` confines access to the user's home and checks
  regular-file type, ownership and a single hard link on the opened descriptor.
  In-root symlinks are currently followed despite `O_NOFOLLOW`; review of that
  policy is tracked in [FBX-014](BACKLOG.md#fbx-014).
- **Guest access.** Cloud-init enables public-key SSH on TCP 22. The seed
  contains a supplied bcrypt hash or one generated at cost 10. The CLI prints
  generated passwords once. The password field is excluded from manager JSON.
  Elevated tasks use guest sudo. `-K` prompts once for the guest password.
  The client briefly handles each generated private host key during disk
  injection. After successful injection, only the guest disk retains it; the
  separate persistent client metadata and deletion journals contain public data.
- **Configuration.** `vm create` takes per-VM CLI settings and applies defaults.
  Stack commands require explicit `--file` (`-f`) YAML files with named network,
  image and VM definitions. `vm start --file` and `vm stop --file`
  read that format only to select VM names; stop filters them to running
  instances. No command accepts `--config` or
  loads a home configuration implicitly. Existing VMs use saved settings.
  `stack create` prepares resources; `stack start` prepares them and then starts
  listed VMs, optionally provisioning them with `--provision`. `stack provision`
  runs referenced taskfiles on existing running VMs. `stack stop` stops listed
  running VMs while retaining persistent resources; `stack delete` removes only
  resources explicitly listed in the file. The file defines the stack; there is
  no separate stack registry or ownership record.
- **Resource name completion.** Cobra argument callbacks share selector guards,
  prefix filtering, sorting and error/no-file directives. `vm start`, `vm stop`
  and `vm delete` use the existing peer-scoped `vm-list` operation: start suggests
  stopped registrations, stop suggests running ones, and delete suggests both.
  `network delete` uses the peer-scoped `network-list` operation and suggests
  registered networks; the manager still rejects deletion of referenced ones.
  `image delete` uses `images.List` for valid local `name:tag` directories and
  does not contact the manager. Completion never executes lifecycle operations.
  A name or explicit `--all`/`--file` selector suppresses further name suggestions;
  YAML flag-value completion is retained. Manager queries inherit the command
  context with a one-second maximum. Listing failures return Cobra's error
  directive without printing source errors or enabling filesystem fallback.
- **Disk tools.** Disk operations inject a private command runner per operation.
  The production runner in `pkg/disk/command.go` resolves utilities through
  `pkg/host`, fixes the locale to C, supports staging working directories and
  explicitly accepted exit codes, and preserves command diagnostics in errors.
  Public disk functions supply this runner; unit tests supply recording fakes.
- **Manager commands.** Disk ACL changes use per-process command lookup and
  execution in `pkg/manager/command.go`. Native lookup retains the trusted system
  binary directories; execution collects combined diagnostics and explicitly
  inherits the open disk as child descriptor 3. Tests use recording functions or
  reexecute the Go test binary without running host utilities or changing ACLs.
- **Network tests.** `pkg/manager/network_operations.go` supplies per-operation
  trusted command lookup/execution and internal sysfs/forwarding paths. Native
  wrappers preserve the existing host paths and command behavior; tests use real
  temporary alias/forwarding files, recording commands and an owned test child.
  Per-server registration operations isolate route checks, identity generation
  and persistence, defaulting to the existing route query, token and atomic save.
  Tests cover private subnet/IP bounds, route conflicts, owner scoping, bridge
  ownership, firewall input, partial failures and retries. Virtual time checks
  the five-second registration and ten-second removal contexts, plus caller
  deadlines/cancellation during bridge setup. No host bridge, route, forwarding
  or firewall changes are made by these unit tests. Existing route filtering and
  firewall lookup-error policies are characterized under
  [FBX-015](BACKLOG.md#fbx-015); this test work does not change those policies.
- **Process cleanup.** `pkg/manager/cleanup.go` supplies per-process boundaries
  for TAP lookup/deletion, unmount and jail removal, with native defaults and no
  global test hooks. Tests use real files and an owned child process while
  replacing privileged effects. Unexpected unmount errors still stop cleanup
  before ACL removal, disk closure and jail deletion; this policy is unchanged.
- **Shutdown tests.** `pkg/manager/stop.go` supplies per-server API, cleanup and
  command dependencies plus internal sysfs/jail roots. Native defaults preserve
  the existing host paths; temporary directories let tests read real aliases and
  remove real fixture jails. Shutdown still removes the running entry before
  process cleanup and retains VM definitions, disks and shared networks.
- **Startup tests.** `pkg/manager/start.go` supplies per-server account lookup,
  bridge, mount, network command, launch, API and rollback dependencies, plus
  internal jail/release paths. Defaults retain native operations and host paths.
  Startup coordinates focused helpers for opening the owner's asset root,
  exclusively acquiring a jail stage, copying boot assets, mounting the writable
  disk, creating and attaching the TAP, and launching jailed Firecracker.
  Helpers receive only their required operations; disk and TAP ownership are
  recorded immediately for rollback. Startup installs rollback only after stage
  acquisition and owns the returned console file through readiness and API
  configuration. Asset validation, jailer arguments, process supervision, socket
  readiness and the six configuration/boot requests also have focused helpers.
  `configureAndStartFirecracker` includes the final `InstanceStart`; only its
  success permits running registration and exit supervision. Tests keep files
  and descriptor checks real, verify console ownership, reexecute an owned child
  for native launch, and use `testing/synctest` for the existing 50 ms polling and
  25-second context budget. No production timer or startup policy changes are
  introduced.
- **Concurrency and persistence.** The CLI serializes create/start/delete and
  provisioning trust checks with a per-user lifecycle lock, and locks known-hosts
  edits separately. Local metadata and trust edits use private temporary files,
  atomic rename and file/directory sync. The manager serializes requests with a
  mutex and durably publishes registry updates via a temporary `.state-*` file.
  Live status comes from supervised processes.

## 9. Architectural decisions

| Decision | Rationale and consequence |
| --- | --- |
| Jailed Firecracker per VM | Gives each guest a separate process, filesystem root and runtime identity. |
| Root manager with local sockets | Centralizes privileged operations and ties requests to Unix credentials. |
| Shared bridge per network | Supports direct guest addressing and communication within a subnet. |
| Tagged templates and independent disks | Permits reuse and independent deletion at the cost of per-VM disk space. |
| JSON registry and in-memory process tracking | Keeps local persistence simple. Restarting the service requires starting guests again. |
| NoCloud seed and explicit provisioning | Establishes guest access at boot and allows subsequent tasks to run independently. |
| Client-generated per-VM SSH host keys | Offline disk injection establishes pinned trust before first boot, with only public identity retained outside the guest disk after successful creation. |

## 10. Quality requirements

| Scenario | Expected result |
| --- | --- |
| Start two VMs from one template and modify one disk | The other disk and template retain their original contents. |
| Request an IP reserved by a stopped VM | Allocation fails. Restarting the original VM retains its IP. |
| Two users register the same VM name | Each user's lookup returns their own instance. |
| Delete a network referenced by a VM | The manager refuses deletion, including for a stopped VM. |
| A release archive fails GitHub SHA-256 verification | The installer rejects it before switching `current`. |

## 11. Risks and technical debt

- The maintainer confirmed working host-key injection, restart, deletion and
  manual legacy migration using matching public metadata. Detailed cloud-init,
  manager-service restart, provisioning and failure-recovery checks were not
  separately reported. Offline extraction and injection are tested without root
  or KVM. Trusted host-key installation cannot
  establish that a guest image or a compromised guest is trustworthy.
- Raw image verification depends on an optional digest. An unpinned URL can
  serve different content across hosts or cache rebuilds.
- Reservation, disk creation and deletion span separate operations. Failures
  can leave reserved addresses or orphaned disks.
- A slow launch or shutdown holds the manager mutex and delays other requests.
- Forced shutdown can interrupt guest writes. Jail cleanup removes the console
  log, limiting post-failure diagnostics.

## 12. Glossary

| Term | Meaning in FBX |
| --- | --- |
| Image | Reusable `name:tag` template imported from a raw download. |
| Stack | Networks, images and VMs described in an explicitly supplied YAML file. |
| Instance | VM registered under a user's UID and VM name, with a generated ID. |
| Disk | Per-instance writable ext4 root filesystem. |
| Seed | NoCloud ISO containing guest identity, account and network configuration. |
| TAP | Host virtual Ethernet interface connecting one VM to its bridge. |
| Provisioner | Task implementation with plan and apply operations. |
