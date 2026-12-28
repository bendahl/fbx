# Virtual machines

[Documentation index](README.md)

Manage VMs as your regular user after [installing FBX](install.md). Images and
named networks must exist before VM creation. For a YAML environment that creates
all resources together, see [stacks](stack.md).

## Create and start a VM

```bash
# Prepare a reusable image and a private network first.
arch=$(dpkg --print-architecture) # Debian/Ubuntu: amd64 or arm64.
fbx image create "https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-${arch}.raw" debian:13
fbx network create dev 172.30.240.0/29

# Reserve the VM, copy its writable disk and generate its cloud-init seed.
fbx vm create dev-one --image debian:13 --network dev --ip 172.30.240.2 \
  --cpu 2 --mem 1024 --disk 8 --user sandbox \
  --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"

# Start the prepared VM; creation itself leaves it stopped.
fbx vm start dev-one

# A second VM can share the network and receive an automatic address.
fbx vm create dev-two --image debian:13 --network dev \
  --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)" && fbx vm start dev-two
```

Omit `--network` to use your automatically allocated `default` network. Save the
guest sudo password printed once during initial disk creation. Start returns
when Firecracker accepts the boot action; guest boot, cloud-init and SSH may
still be coming up.

## Creation settings

| Flag | YAML field | Meaning and default |
| --- | --- | --- |
| `--image` | `image` | Required registered `name:tag` image. |
| `--network` | `network` | Registered network; defaults to `default`. |
| `--ip` | `ip` | Fixed IPv4 address, or next available address if omitted. |
| `--cpu` | `cpu` | vCPUs, 1–32; defaults to 2. |
| `--mem` | `mem` | RAM in MiB, 128–1048576; defaults to 512. |
| `--disk` | `disk` | Root capacity in decimal GB, up to 16384; 0 or omitted retains the image size. |
| `--user` | `user` | Non-root guest SSH username; defaults to `sandbox`. |
| `--ssh-pubkey` | `ssh_pubkey` | Required single OpenSSH public key, supplied as text. |
| `--password` | `password` | Optional bcrypt hash for guest sudo; omitted or empty generates a password. |
| No creation flag | `taskfiles` | Optional ordered provisioning files in a stack; see [provisioning](provisioning.md). |

VM and network names contain up to 48 lowercase letters, digits, underscores or
hyphens and start with a letter or digit. Guest usernames contain up to 32
lowercase letters, digits, underscores or hyphens, start with a letter or
underscore, and cannot be `root`.

To provide your own guest sudo hash, use `--password "$GUEST_PASSWORD_HASH"`
when creating a new VM, or a `password` field in a private stack file. Never put
credentials or hashes in shared configuration. FBX generates bcrypt hashes at
cost 10 when no hash is supplied. Guest SSH always uses public-key
authentication; the sudo password does not enable SSH password login.

Creation flags belong to `vm create`. `vm start` uses saved settings and never
creates an instance or prepares a missing disk. Repeating creation preserves an
existing VM definition and disk. To apply different settings, use a new VM name
or delete and recreate the old VM, which removes its writable disk.

## SSH host identity

During creation, the client generates a fresh Ed25519 SSH server keypair and
writes it directly into the unpublished, offline ext4 disk using `debugfs`.
The private key is installed at `/etc/ssh/ssh_host_ed25519_key`, owned by root
with mode `0600`; its public half has mode `0644`. These server keys are separate
from the login public key supplied through `--ssh-pubkey`.

The injector verifies both installed files and their ownership and permissions,
then removes its temporary private-key files before creation continues. A cleanup
failure prevents publication of the VM directory. The private key remains in the
guest disk; the seed ISO contains no host key. Cloud-init preserves the injected
identity, remains enabled, and the seed remains until VM deletion.

Public metadata is saved in `~/.local/share/fcimages/vms/<id>/host.json` with the
VM ID, name, address and public key. Creation adds the IP and immutable
`fbx-<id>` alias to `~/.ssh/known_hosts`, marked with `fbx:<id>`. This enables
strict verification on the first SSH connection without a bootstrap connection,
console announcement or extra restart. Stopping and restarting retain the keys.

Repeating create/start can repair a missing known-hosts registration from the
saved public metadata. Conflicting or manually modified records require explicit
resolution; FBX never silently replaces them. Provisioning only checks trust and
does not repair it. Keep `host.json` with its corresponding disk when backing up
or restoring VM data.

Existing VM directories without `host.json` cannot be started or provisioned
through this flow. A legacy VM can be migrated by manually preparing matching
`host.json` metadata from its manager ID/name/IP and its existing Ed25519 public
host key, verified through a trusted channel. Run `fbx vm start <name>` to
register that identity; an already running VM stays running. The maintainer has
confirmed this migration path. Alternatively, back up needed data and recreate
the VM explicitly. FBX does not replace keys in an existing disk or trust a
network scan automatically.
If an earlier experimental version left managed trust without public metadata,
restore that metadata or resolve its old managed entry before deletion.

## List and connect

```bash
# Show running VMs; include stopped VMs and hardware/IP details with -a -v.
fbx vm list
fbx vm list --all --verbose

# Connect to the fixed address from the creation example after guest boot.
ssh sandbox@172.30.240.2

# Select another SSH identity if its public key was injected at creation.
ssh -i "$HOME/.ssh/id_ed25519" sandbox@172.30.240.2
```

`--all` and `--verbose` have short forms `-a` and `-v`. The verbose listing shows
the VM name, ID, state, IP, CPU, memory and disk size. For automatically assigned
addresses, use the IP printed by create/start or the verbose listing.

## Start and stop existing VMs

```bash
# Start or stop one existing VM.
fbx vm start dev-one
fbx vm stop dev-one

# Start or stop every VM registered to your account.
fbx vm start --all
fbx vm stop --all

# Select VM names from a YAML file instead.
fbx vm start --file selected-vms.yaml
fbx vm stop -f selected-vms.yaml
```

Save this minimal selector as `selected-vms.yaml`:

```yaml
# Only these names are used; settings come from saved VM definitions.
vm:
  dev-one: {}
  dev-two: {}
```

Start and stop accept exactly one selector: a name, `--all`, or `--file` (`-f`).
Selectors cannot be combined. Selection files must contain one YAML document,
known fields and at least one valid VM name. Other creation values, image
definitions and network definitions in a selection file are ignored.

File-selected start attempts every listed VM in alphabetical order, combines
missing/failed VM errors and retains successful starts. It does not import
images or prepare missing VM files. Named and `--all` start stop at the first
error. Starting an already running VM leaves it running.

File-selected stop attempts listed running VMs in alphabetical order, skips
missing or already stopped VMs, and combines other failures. Named stop reports
an error if the VM does not exist. Stop keeps saved definitions, disks and IP
reservations. Launch-specific TAPs, mounts and jails are cleaned up; shared
networks remain available. See [stack stop](stack.md#stop-and-delete) to select
VMs from an environment definition.

## Delete VMs

```bash
# Delete one VM and its writable disk, stopping it first if necessary.
fbx vm delete dev-one

# Delete every VM registered to your account, without a confirmation prompt.
fbx vm delete --all
```

Delete accepts one name or `--all`; it has no `--file` flag. Use
[`stack delete -f`](stack.md#stop-and-delete) for file-selected deletion.
Deletion first saves public cleanup metadata under
`~/.local/share/fcimages/deletions/<name>.json`. After the manager stops and
unregisters the VM, the client removes only its matching managed `known_hosts`
entry, removes its VM directory, and removes the journal last. Matching uses the
immutable ID and expected public key, so unrelated entries and replacements at
the same IP are preserved. A modified managed entry requires explicit resolution.
Retry `fbx vm delete <name>` after an interruption; the journal allows cleanup
even when the manager has already forgotten the VM. Pending cleanup blocks
create/start for the same name.

Images and networks remain registered after VM deletion. Delete VMs before
trying to remove a network they reference; stopping them is insufficient.

## Storage, restarts and retries

Each VM has an independent writable root filesystem and seed under
`~/.local/share/fcimages/vms/<id>/`. Use the same regular account and login home
consistently. Stopping a VM or the manager preserves disks and IP reservations;
after a host reboot, [start the manager](install.md#install-and-start-firecracker)
and then start your saved VMs.

Creation can reserve a VM before file preparation fails. Retry `vm create` with
the same name to finish a reservation whose VM directory is missing. A
[`stack create` or `stack start`](stack.md#retries-and-partial-failures) can also
finish missing staging. Startup alone never repairs it. Interrupted creation can
still leave reservations or staging files; see the
[backlog](../BACKLOG.md#fbx-002). Boot failure cleanup removes the console log.

Next: [provision a running VM](provisioning.md), or manage a complete
[stack](stack.md).

## Verify host-key handling on a host

Install matching CLI and manager builds and use a disposable VM on a configured
Firecracker host. These steps are manual acceptance checks, not part of the
unprivileged unit suite.

1. Create a stopped VM. Check that `host.json` contains public metadata and that
   `ssh-keygen -F <VM-IP>` finds its managed entry before boot. Check that the VM
   directory has no `.host-key-*` directory or separate private-key file.
2. Start the VM and connect as its configured guest user with
   `ssh -o StrictHostKeyChecking=yes <guest-user>@<VM-IP>`. Confirm that
   `/etc/ssh/ssh_host_ed25519_key.pub` matches the saved public identity and that
   cloud-init completes successfully. Never print the private key.
3. Stop/start the VM and restart the manager, then start it again. Confirm the
   saved public identity is unchanged and provisioning, including sudo and file
   transfer tasks, succeeds with strict verification.
4. Delete the VM and confirm its managed entry, VM directory and deletion journal
   are gone while unrelated trust remains. Recreate it at the same address and
   confirm its new identity works. Check interrupted-deletion retries separately.
