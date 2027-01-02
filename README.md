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

The client generates a unique SSH host key for each new VM and injects it into
its offline disk. Creation registers the public key in your `known_hosts`, and
provisioning verifies it strictly. Deletion removes the VM's managed trust.
Automated offline-disk checks pass. The maintainer confirmed working host-key
injection, restart, deletion and migration of a legacy VM using manually
generated `host.json`.
Known limitations include incomplete recovery from interrupted creation and
limited boot failure diagnostics. See [BACKLOG.md](BACKLOG.md) for open work and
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

Save the displayed guest sudo password. Creation has already registered the VM's
public host key in `~/.ssh/known_hosts`. Once the guest finishes booting,
connect with `ssh sandbox@<printed-IP>`. Keep `~/.local/bin` on your login
shell's `PATH`.

## Documentation

See the [documentation](doc/README.md) for installation, VM and stack management,
networks, images and provisioning. The [architecture](ARCHITECTURE.md) explains
the components, isolation model and resource lifecycles.

## Bash Completion

With `bash-completion` installed, load completions in the current Bash session:

```bash
# Enable completion for FBX commands and flags.
source <(fbx completion bash)
```

VM name completion queries the manager for your registered VMs: `fbx vm start`
suggests stopped VMs, `fbx vm stop` suggests running VMs, and `fbx vm delete`
suggests both. `fbx network delete` suggests your registered network names.
`fbx image delete` suggests locally registered `name:tag` templates and works
without the manager.

Names are sorted and filtered by the prefix you type. No resource names are
suggested after a name or `--all`. VM `--file` selection also suppresses name
suggestions while retaining YAML file completion. If a listing fails, no names
are suggested; manager queries time out after one second.

Copyright 2026 Benjamin Dahlmanns.

FBX is licensed under the [Apache License, Version 2.0](LICENSE).
See [NOTICE](NOTICE) for the copyright and license notice.
