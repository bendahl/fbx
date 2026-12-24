# FBX - Firecracker Sandboxes for Development

FBX orchestrates lightweight local development clusters and isolates workloads (like coding agents) securely using [Firecracker](https://firecracker-microvm.github.io/) micro VMs. 
It will let you define VMs, images and networks via CLI commands or declaratively through YAML files.
Basic VM provisioning via cloud-init and scripting is also included.
The design draws on [Docker](https://www.docker.com/), [Vagrant](https://developer.hashicorp.com/vagrant) and [Ansible](https://www.ansible.com/).

For security reasons, fbx employs a client/server model in which the unprivileged client performs most operations.
A manager instance, managed by systemd, acts as the server. It performs the privileged operations, such as starting jailed VM instances. 
Communication between cli and the manager instance is done via a local Unix socket.
Peers are authenticated using socket credentials (SO_PEERCRED).
Each running VM has its own jailed Firecracker process, API socket, writable disk and TAP device. 
VMs on the same named subnet share a bridge and can reach each other directly.

## Features

- **Isolated development VMs** — Run local Firecracker microVMs, each with its own writable disk. Experiment, stop and restart without losing your work.
- **CLI commands or YAML** — Create a single sandbox interactively or describe a development cluster in one file.
- **Your images, your resources** — Prepare reusable cloud images, choose CPU, memory and disk capacity, and inject your SSH public key.
- **Connected environments** — Group VMs on private networks with direct communication between guests and outbound internet access.
- **Repeatable setup** — Configure guests through cloud-init, then automate setup with shell commands, scripts and file transfers.

## Development Status

FBX is an experimental early alpha. The core CLI and manager features are
implemented. Maintainer host testing confirmed jailed boot, SSH, shared
networking, internet access and provisioning with two VMs, plus disk and IP
persistence across a node reboot.

Known limitations include disabled SSH host-key verification, incomplete
recovery from interrupted creation or deletion, and limited boot failure
diagnostics. See [BACKLOG.md](BACKLOG.md) for open work and
[STATE.md](STATE.md) for the latest verification results.

## Quickstart

Run these steps as your regular user on a Debian/Ubuntu Linux host (amd64 or
arm64) with KVM, TUN/TAP, systemd and cgroup v2 available. Have your SSH public
key ready at `~/.ssh/id_ed25519.pub`, or adjust the key path below.

1. Install the host tools.

   ```bash
   sudo apt-get update
   sudo apt-get install -y curl ca-certificates iproute2 nftables acl xorriso e2fsprogs openssh-client
   ```

2. Download and install FBX for your user.

   ```bash
   # Download the binary for your host architecture.
   arch=$(dpkg --print-architecture)
   mkdir -p "$HOME/.local/bin"
   curl -fL "https://github.com/bendahl/fbx/releases/latest/download/fbx-linux-${arch}" \
     -o "$HOME/.local/bin/fbx"
   chmod +x "$HOME/.local/bin/fbx"
   export PATH="$HOME/.local/bin:$PATH"
   ```

3. Install Firecracker and start the manager.

   ```bash
   # Install Firecracker, its jailer and the FBX manager.
   sudo "$(command -v fbx)" firecracker install
   # Enable IPv4 forwarding until reboot.
   sudo sysctl -w net.ipv4.ip_forward=1
   sudo "$(command -v fbx)" firecracker start
   ```

4. Add your account to the group, then continue in the new shell.

   ```bash
   # The fbx group grants your CLI access to the manager's Unix socket.
   sudo usermod -aG fbx "$USER"
   newgrp fbx
   ```

5. Build your first image from Debian cloud.

   ```bash
   export PATH="$HOME/.local/bin:$PATH"
   arch=$(dpkg --print-architecture)
   fbx image create \
     "https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-${arch}.raw" \
     debian:13
   ```

6. Create and start a local development VM with your public SSH key.

   ```bash
   fbx vm create dev --image debian:13 --mem 2048 --disk 8 --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)" && fbx vm start dev
   ```

Save the displayed guest sudo password. Once the guest finishes booting,
connect with `ssh sandbox@<printed-IP>`. Keep `~/.local/bin` on your login
shell's `PATH`.

## Help and Bash Completion

Run `fbx --help` to list commands and `fbx help vm create` to see creation flags and examples.
With `bash-completion` installed, load completions in the current Bash session with
`source <(fbx completion bash)`.

## Install on the Host

### Prerequisites

- Supported host architectures
    - Linux amd64
    - Linux arm64
- Go: 1.27.5 or newer; use the latest Go 1.27 patch release.
- KVM and TUN/TAP available on the host
- systemd
- cgroup v2
- iproute2
- nftables
- POSIX ACL support
- IPv4 forwarding enabled on host (can be temporarily enabled using [ipforward.sh](./ipforward.sh))
- Host utilities
    - `setfacl` (acl)
    - `xorriso`
    - `debugfs`
    - `resize2fs`
    - `e2fsck` (e2fsprogs)
    - OpenSSH client
- Guest image
    - cloud-init with NoCloud
    - OpenSSH server and sudo
    - ext4 root
    - kernel and initramfs in `/boot`
    - Prefer a versioned raw image with a published digest. The [example configuration](./examples/dev-sandbox/dev-vm.yaml) uses the latest Debian genericcloud image for amd64.
- Reserve host UID/GID 60000–64999 for jail identities


### Installation

From the repository root, install the CLI as your regular user. Add the Go
installation directory to your shell's `PATH`. The following commands use
`GOBIN` when configured and the default Go binary directory otherwise.

```bash
./build.sh install
go_bin=$(go env GOBIN)
export PATH="${go_bin:-$(go env GOPATH)/bin}:$PATH"
sudo "$(command -v fbx)" firecracker install
sudo usermod -aG fbx "$USER"
```

Keep the Go binary directory on your login shell’s `PATH`. Sign in again for the group membership to take effect.
Install fetches the latest stable Firecracker release and verifies the architecture-specific archive with GitHub's published SHA-256.
It installs the matching jailer and service.
Start the service explicitly after installation and after each host reboot.
Starting or stopping it requires authorization from systemd, for example through sudo or a local polkit rule.

```bash
fbx firecracker status
sudo "$(command -v fbx)" firecracker start
```

To upgrade Firecracker and the jailer, stop the service first. Stopping the service stops the VMs it supervises.

```bash
sudo "$(command -v fbx)" firecracker stop
sudo "$(command -v fbx)" firecracker upgrade
sudo "$(command -v fbx)" firecracker start
```

The installer stages the verified replacement before switching the installed pair.
The service binary is installed by `firecracker install`.
See the [official Firecracker Getting Started guide](https://github.com/firecracker-microvm/firecracker/blob/main/docs/getting-started.md#getting-a-firecracker-binary) for Firecracker prerequisites and release details.

### Check FBX Versions

Run `fbx version` to see the CLI and installed manager on separate lines.
The manager line describes the file on disk, including after a deferred restart.
Use `fbx firecracker version` for the Firecracker release.

From a Git checkout, use `./build.sh` for a local binary or `./build.sh install`
to install the CLI. A clean tagged build shows the tag and full commit hash.
Development builds show `(dev)` and the nearest reachable tag, falling back
to the commit hash when no tag is available. Plain Go builds use Go's embedded
version and revision, which may omit the previous tag.

### Tagged Linux Builds

Pushing any Git tag runs the [Tagged Linux releases workflow](.github/workflows/tag-build.yml).
It uses Go 1.27.5 as declared in `go.mod`, runs the unit tests on the Linux
runner, and cross-compiles Linux amd64 and arm64 binaries with CGO disabled.
Builds use `build.sh` to embed the tag and commit hash.

Download the binary for your host from the tag's GitHub Release assets:
`fbx-linux-amd64` for x86-64 or `fbx-linux-arm64` for ARM64. Each binary is a
separate download. `SHA256SUMS`, `LICENSE` and `NOTICE` are separate assets too.
Rename the downloaded binary to `fbx`, make it executable with `chmod +x fbx`
and place it on your `PATH`.

The workflow creates the tagged release with generated release notes, or updates
its named assets when rerun. It publishes a draft after all assets upload
successfully. Host integration tests are not run.

### Upgrade the FBX Manager

After updating the CLI, run the following command to install that executable
as the manager at `/usr/local/libexec/fbx`.

```bash
sudo "$(command -v fbx)" manager upgrade
```

Confirm replacement with `y`. If a different manager build is running, FBX
asks whether to restart the service. **Restarting stops all VMs managed by
the service.** Start them again manually as needed. Press Enter to defer the
restart until the next service start. A stopped service stays stopped.
Both prompts default to no. Use `fbx firecracker upgrade` separately to
update Firecracker and the jailer.

## Create and start VMs

Set `RAW_IMAGE_URL` to a compatible raw image URL and `RAW_IMAGE_DIGEST` to its published digest, including the algorithm prefix.

```bash
fbx network create dev 172.30.240.0/29
fbx image create "$RAW_IMAGE_URL" debian:13 --digest "$RAW_IMAGE_DIGEST"
fbx vm create dev-one --image debian:13 --network dev --ip 172.30.240.2 --cpu 2 --mem 1024 --disk 8 --user sandbox --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
fbx vm create dev-two --image debian:13 --network dev --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
fbx vm start dev-one
fbx vm start dev-two
fbx vm list -a -v
```

`fbx vm create` reserves the instance and prepares its writable disk and cloud-init
seed, leaving the VM stopped. It takes command-line settings only. Images and
named networks must already be registered; omitting `--network` allows FBX to
allocate the default network. `fbx vm start` starts an existing instance using
its saved settings and prepared files. It never creates an instance or its disk.
Use `fbx vm start --all` to start every instance registered to your account.
Use `fbx vm start -f FILE` (or `--file FILE`) to start the VM names listed in
that YAML file. Supply exactly one selector: a VM name, `--all`, or `--file`.
Selectors cannot be combined.

Alternatively, define infrastructure in YAML as in the
[development sandbox](./examples/dev-sandbox/). The top-level `network`, `image`,
and `vm` maps are keyed by name. Put an OpenSSH public key in each VM's
`ssh_pubkey` field before creating the stack.

```bash
fbx stack start -f examples/dev-sandbox/dev-vm.yaml
```

`fbx stack create --file FILE` creates every listed network, image and VM,
including networks and images not referenced by a VM. It creates networks first,
then images, then VMs, with names sorted within each group. It leaves new VMs
stopped and never runs provisioning. VM references omitted from the file must
already exist, except for the automatically allocated default network.

Repeating `stack create` reuses matching images and networks and preserves
existing VM settings and disks. Conflicting image sources or network CIDRs are
rejected; `stack create` does not update existing VM definitions or prune
resources omitted from the file. It stops on the first failure and retains
resources already created.
Retrying stack or VM creation completes a reservation whose VM directory is
missing. Repeating `vm create` also preserves the saved definition. Use a new
VM name, or delete and recreate the VM, to apply a different definition.
Deleting and recreating removes the old writable disk.

`fbx stack start --file FILE` performs the same creation as `stack create`,
then starts every listed VM in alphabetical order using its saved settings.
It creates missing resources and completes missing VM staging before starting
any VMs. Creation stops at the first error and retains completed work; no VM
starts are attempted if creation fails. Once creation succeeds, startup attempts
every listed VM and returns combined errors for failures. Successful starts are
retained. Already running VMs are left running. Add `--provision` to run the
VMs' referenced taskfiles after all VMs start successfully. A creation or startup
failure prevents provisioning. Without that flag, taskfiles are ignored.
Files containing only networks or images create those resources without VM
startup.

`vm start -f` uses the file only to select VM names, in alphabetical order.
It uses each existing instance's saved settings and ignores creation values
and image/network definitions. It attempts every selected VM and returns a
combined error if any are missing or fail to start. Successful starts are
retained. Invalid YAML, invalid VM names, and files containing no VMs are
rejected before any startup attempts. It never imports images, registers
networks or VMs, or prepares missing VM disks.

Creation flags belong to `vm create`; use `stack create -f` for YAML creation
and `vm start -f` for starting existing instances selected by YAML. Files must
contain one YAML document with known fields.

A stack is defined by the supplied file; FBX does not register a separate stack
identity.

The first usable address is the bridge gateway.
A VM gets the next unassigned address if `--ip` is omitted; explicit addresses are checked against all running and stopped VMs in the subnet.
Omitting `--network` selects the user's default subnet.
Networks are registered per user, with overlapping CIDRs rejected across the host.
Enable `net.ipv4.ip_forward` and permit the forwarding and host access in your host firewall.
FBX installs per-subnet NAT rules and leaves the bridge available while the subnet exists.

Start returns once the Firecracker API accepts the boot action.
Cloud-init and SSH may still be coming up.
Guest SSH listens on TCP 22 with public-key authentication.
Omit the bcrypt hash to generate and display a sudo password upon initial disk creation.
FBX hashes the generated password in-process using `golang.org/x/crypto/bcrypt` at cost 10.
Raw downloads are cached under `/var/tmp/fcrawimg/<uid>`.
Image templates and per-VM disks live under `~/.local/share/fcimages`.
Use the same regular account and login home consistently.

## Provision

Keep tasks in separate YAML taskfiles. Run
`fbx vm provision <name> <taskfile>` against a running VM, or reference taskfiles
in each VM's stack configuration, alongside its image and other settings:

```yaml
vm:
  dev-one:
    image: debian:13
    taskfiles:
      - tasks/setup.yaml
      - tasks/apps.yaml
```

`taskfiles` is an optional list of paths. Each path may be absolute or relative
to the stack file's directory. For each VM, files run sequentially from top to
bottom in the order listed; they are not sorted or deduplicated. VMs with an
omitted or empty list are skipped during stack provisioning. Blank path strings
are rejected. References are read from the supplied stack file on each invocation
and are not saved in the manager's VM definition. Inline task definitions in VM
configuration are unsupported.

Run referenced taskfiles for existing running VMs, preview them locally, or
create, start and provision a stack in one command:

```bash
fbx stack provision -f examples/dev-sandbox/dev-vm.yaml --ask-become-pass
fbx stack provision -f examples/dev-sandbox/dev-vm.yaml --plan
fbx stack start -f examples/dev-sandbox/dev-vm.yaml --provision --ask-become-pass
```

`stack provision` does not create or start resources. It validates VM names,
ignores creation settings and processes VMs in alphabetical order. Each taskfile
stops on its first failed task. A failed taskfile stops that VM's remaining files;
failures are collected while the remaining VMs are attempted. Missing/stopped
VMs and unreadable or invalid taskfiles are reported as errors. Completed work
is retained, and subsequent invocations run the referenced tasks again. Stack
provisioning never uses unlisted VMs.

`stack start --provision` finishes creation, then starts all listed VMs, then
runs the same stack provisioning phase. It runs taskfiles for already running
VMs too. `vm create`, `stack create` and `vm start` never run provisioning.
`stack start` provisions only when `--provision` is set.

A YAML task file contains a top-level `tasks` list of named tasks. Each task
uses one provisioner:

```yaml
tasks:
  - name: Show the guest hostname
    bash:
      commands:
        - hostname
```

- `bash` runs Bash commands on the guest.
- `script` uploads and runs shell scripts on the guest.
- `cp` copies files from the host to the guest.
- `download` copies files from the guest to the host.

Both file transfer provisioners support recursive copies.

See the [example tasks](./examples/tasks/tasks.example.yaml), [vm setup provisioning](./examples/dev-sandbox/provisioner.yaml) and the [copy provisioner configuration](./examples/dev-sandbox/provisioner-cp.yaml) for more details.

From the repository root, preview the tasks with `--plan` or apply them to a running VM. Review the [example paths](./examples/tasks/README.md) before applying.

```bash
# Show which tasks will be executed
fbx vm provision dev-one examples/tasks/tasks.example.yaml --plan
# Execute the tasks and ask for the sudo password
fbx vm provision dev-one examples/tasks/tasks.example.yaml --ask-become-pass
```

Relative host paths resolve from the task file directory.
For Bash and script tasks, set `become: true` to run with elevated privileges. The default is `false`.
Elevated steps use guest sudo, and `--ask-become-pass` (or `-K`) prompts once.
For stack provisioning each taskfile invocation prompts separately if its tasks
need sudo.
`stack provision` and `stack start --provision` also accept `--identity` to select
an SSH private key. On `stack start`, provisioning options require `--provision`;
use `stack provision --plan` to preview taskfiles without creating resources.
The client uses OpenSSH keys or ssh-agent.
Provisioning skips host-key checking and leaves `known_hosts` untouched.
Recursive transfers skip symlinks.

## Stop and Delete

```bash
fbx vm stop dev-one
fbx vm stop --all
fbx vm stop -f examples/dev-sandbox/dev-vm.yaml
fbx stack stop -f examples/dev-sandbox/dev-vm.yaml
fbx vm delete dev-one
fbx vm delete --all
fbx image list
fbx image delete debian:13
fbx network list
fbx network delete dev
```

Plain `vm list` shows running instances.
Use `-a` or `--all` to include stopped instances and `-v` or `--verbose` to show IPs and hardware.

`fbx vm stop -f FILE` (or `--file FILE`) stops only currently running instances
whose names appear in the YAML `vm` map, in alphabetical order. Missing and
already stopped VMs are skipped, including instances deleted after selection.
Other stop failures are collected and returned after attempting the remaining
selected VMs. Creation settings and image/network definitions in the file are
ignored. Invalid files, invalid VM names, and files containing no VMs are
rejected before any manager operations.

Stop accepts exactly one selector: a VM name, `--all`, or `--file`; they cannot
be combined. Named stop still reports an error if that instance does not exist.
Stop preserves VM registrations, disks and IP reservations; it does not delete
images or network definitions. Normal shutdown still cleans up per-launch TAPs,
mounts and jails.

`fbx stack stop --file FILE` (or `-f FILE`) uses the same file-selected stopping
behavior as `vm stop -f`: it stops listed running VMs in alphabetical order,
skips missing or stopped VMs and returns combined errors for other failures.
It requires at least one VM name in the file and ignores creation settings and
image/network definitions. VM registrations, disks, IP reservations, images and
networks are retained. Use `stack start -f FILE` to create missing resources and
start the listed VMs again.

VM delete removes running or stopped VMs and their disks.
Network deletion requires that no VM still references the network.
`image delete --all` and `network delete --all` require confirmation.
Deleting an image removes its registered template.
Existing VMs have independent writable copies, and raw downloads stay cached.

To remove infrastructure described in a YAML file, use:

```bash
fbx stack delete -f examples/dev-sandbox/dev-vm.yaml
```

`fbx stack delete --file FILE` stops and deletes the listed VMs and their disks,
then deletes listed networks and images. Resources already removed are skipped,
so deletion can be repeated after partial cleanup. Other failures are reported
while cleanup continues for the remaining entries. A network still referenced
by an unlisted VM is retained and reported as an error. Resources not named in
the file, including an implicitly allocated default network, are retained.
File-based deletion does not prompt for confirmation. Raw image caches remain.

## Control Plane

The CLI authenticates to the root service through the group-restricted local Unix socket at `/run/fbx/manager.sock`.
The manager scopes requests to the Unix peer's UID.
The manager sends machine, boot, drive, network, start, and shutdown requests to each VM's private Firecracker API socket.
Image import and provisioning run as the regular user.
Add only users trusted to run local VMs to the `fbx` group.

## License

Copyright 2026 Benjamin Dahlmanns.

FBX is licensed under the [Apache License, Version 2.0](LICENSE).
See [NOTICE](NOTICE) for the copyright and license notice.
