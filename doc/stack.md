# Stacks

[Documentation index](README.md)

A stack describes networks, images and VMs in a YAML file. There is no separate
stack registration or identity: each command acts on the resources named in the
supplied file, within your regular-user account.

## Define an environment

Save as `machines.yaml`. This image is for amd64; use the corresponding arm64
filename on an arm64 host. Paste your public SSH key into each new VM definition.

```yaml
# Shared network; choose a subnet that does not overlap your host or VPN routes.
network:
  dev:
    cidr: 172.30.240.0/29

# Reusable template, imported before any VM disks are prepared.
image:
  debian:13:
    url: https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.raw
    # Prefer a versioned URL with its published digest for repeatable builds.
    # digest: sha512:<published-hex-digest>

vm:
  dev-one:
    image: debian:13 # Required; may also reference an already registered image.
    network: dev # Omit to use the automatically allocated default network.
    ip: 172.30.240.2 # Omit to reserve the next free guest address.
    cpu: 2 # vCPUs; default 2.
    mem: 1024 # MiB; default 512.
    disk: 8 # Decimal GB; omit or use 0 to keep the image size.
    user: sandbox # Non-root SSH account; default sandbox.
    ssh_pubkey: '' # Required: paste one complete OpenSSH public key here.
    # Omit password to generate and display a guest sudo password once.
    taskfiles: [] # Optional ordered paths; see the provisioning example below.

  dev-two:
    image: debian:13
    network: dev # Same bridge as dev-one, with an automatically assigned IP.
    ssh_pubkey: '' # Each new VM needs its own ssh_pubkey entry.
```

The top-level `network`, `image` and `vm` maps are keyed by resource name;
unused sections can be omitted. Files must contain one YAML document and known
fields. FBX does not load a home configuration implicitly and has no `--config`
flag. See [VM settings](vm.md#creation-settings), [networks](network.md) and
[images](images.md) for field meanings and validation rules. Image/network
references omitted from the file must already exist, except for the automatic
default network. YAML values are literal: paste public key text rather than a
shell expression, and keep credential fields in private files.

## Create and start

```bash
# Register networks and images and prepare VM disks, leaving new VMs stopped.
fbx stack create --file machines.yaml

# Create any missing resources, then start every listed VM.
fbx stack start -f machines.yaml

# Inspect running and stopped VMs with addresses and resource sizes.
fbx vm list -a -v
```

All stack commands require `--file` or `-f`. Creation processes every listed
network first, then image, then VM, alphabetically within each kind. It includes
images and networks not referenced by a VM. A network-only or image-only file
is valid with `stack create` or `stack start`; it creates those resources without
VM startup.

Each newly prepared VM receives its own client-generated SSH host key, injected
into its offline disk. Its public identity is registered in your `known_hosts`
during creation and verified strictly during provisioning. Stack deletion uses
the same recoverable trust cleanup as [VM deletion](vm.md#delete-vms).

`stack create` leaves new VMs stopped and does not stop existing running VMs.
It never provisions guests. `stack start` runs the same creation phase before
starting the listed VMs in alphabetical order with saved settings. Already
running VMs are left running. Without `--provision`, taskfile references are
ignored. A VM boot request can succeed before cloud-init and SSH are ready.

To start only existing VMs named in a file without creating resources, use
`fbx vm start -f machines.yaml`; see [VM selection](vm.md#start-and-stop-existing-vms).

## Add provisioning

Add ordered taskfile paths to a VM definition. For example:

```yaml
# This VM-only file references an existing image; fill the key before creation.
vm:
  dev-one:
    image: debian:13
    ssh_pubkey: '' # Required for a new VM, even when taskfiles are provided.
    taskfiles:
      - tasks/setup.yaml # Resolve relative to the stack file's directory.
      - tasks/apps.yaml # Run after setup.yaml succeeds.
```

```bash
# Preview all referenced taskfiles locally, without a manager or SSH connection.
fbx stack provision -f machines.yaml --plan

# Provision existing running VMs; prompt for guest sudo if tasks need it.
fbx stack provision -f machines.yaml --ask-become-pass

# Create, start and provision the environment in one invocation.
fbx stack start -f machines.yaml --provision --ask-become-pass

# Optionally select the SSH private key used for provisioning.
fbx stack start -f machines.yaml --provision --identity "$HOME/.ssh/id_ed25519" -K
```

Create the referenced taskfiles before these commands; see
[provisioning](provisioning.md) for their schema and examples. `stack provision`
does not create or start resources. `stack start --provision` provisions only
after creation and all VM starts succeed, including VMs that were already
running. `--identity` and `--ask-become-pass` (`-K`) require `--provision` on
`stack start`. `--plan` belongs to `stack provision`, not `stack start`.

## Stop and delete

```bash
# Stop listed running VMs and retain definitions, disks, IPs, images and networks.
fbx stack stop -f machines.yaml

# Start the environment again, preparing any missing resources first.
fbx stack start -f machines.yaml

# Delete listed VMs and disks, then listed networks and images; no prompt.
fbx stack delete -f machines.yaml
```

Stop uses the file only to select VM names. It requires at least one valid VM
name, ignores creation settings and processes running VMs alphabetically.
Missing and stopped VMs are skipped; other failures are combined after every
selected running VM is attempted. Unlisted VMs remain untouched.

Delete processes VMs, networks and images in that order, alphabetically within
each kind. Running VMs are stopped before deletion. Already absent resources
are skipped, other errors are combined and successful cleanup is retained.
A network referenced by an unlisted VM remains with an error. Resources omitted
from the file are retained, including an implicitly allocated default network.
Raw image downloads remain cached. Deletion from a file does not prompt, so
review the file before running it.

## Retries and partial failures

Repeated creation reuses matching images and networks and preserves existing
VM definitions and disks. Conflicting image URLs/digests or network CIDRs are
rejected. Editing a VM's YAML does not update its saved settings: use a new VM
name or delete and recreate the VM, which removes its writable disk. No command
prunes resources removed from a file.

Creation stops at its first error and retains completed resources. If it fails
during `stack start`, no VM starts are attempted. Retry `stack create` or
`stack start` to complete a reservation whose VM directory is missing.
Once creation succeeds, startup attempts every listed VM and combines failures
while retaining successful starts. A startup failure prevents provisioning.

Provisioning processes VMs in alphabetical order and files in listed order,
including duplicates. A failed taskfile stops that VM's remaining files; other
VMs are still attempted. Completed guest work is retained and runs again on a
later provisioning invocation. Stop and delete can also be retried after
partial failures. See [architecture](../ARCHITECTURE.md#6-runtime-view) for the
resource lifecycle and [the backlog](../BACKLOG.md#fbx-002) for recovery limits.

See the [development sandbox](../examples/dev-sandbox/README.md) for a complete
environment and helper scripts.
