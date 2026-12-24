# FBX documentation

FBX manages local Firecracker microVMs for development. Prepare reusable cloud
images, create VMs with your SSH key, connect them on private networks and
automate their setup. Use CLI commands for individual resources or a YAML stack
for a whole development environment.

Start with the [Quickstart](../README.md#quickstart) for a first VM, then use
these guides for the full command and configuration reference.

## Table of contents

| Guide | What it covers |
| --- | --- |
| [Installation](install.md) | Host prerequisites, release binaries, source builds, service setup, upgrades and version checks. |
| [Virtual machines](vm.md) | Creation flags, SSH access, listing, starting, stopping, deletion and saved settings. |
| [Stacks](stack.md) | YAML configuration, creation, startup, provisioning, shutdown, deletion and retries across resources. |
| [Networks](network.md) | Shared subnets, automatic and fixed addresses, forwarding, NAT and network cleanup. |
| [Images](images.md) | Raw cloud images, digests, reusable templates, caching and deletion. |
| [Provisioning](provisioning.md) | Ordered taskfiles, Bash commands, scripts, uploads, downloads and guest sudo. |
| [Architecture](../ARCHITECTURE.md) | Components, trust boundaries, manager protocol, resource lifecycles and storage layout. |

## Regular FBX Operation

Most operations are handled by the fbx cli. 
It is typically executed with the permissions of your current user (non-root). 
The fbx cli prepares images, guest disks, runs provisioning and manages stacks.
A root manager supervised by systemd performs privileged networking and launches
each VM through the Firecracker jailer. The CLI authenticates through a local
Unix socket. The manager scopes VM and network operations to the calling UID.
See [installation](install.md#manager-access) for access setup.

Use the same regular user account and login home for resource management. Run only
installation and service (fbx manager/firecracker) administration commands with sudo. Stack and taskfile
examples below use local files you create. Commands referencing `examples/`
assume your working directory is the repository root.

```bash
# Discover commands and their flags.
fbx --help
fbx help vm create
fbx stack --help
```

See the [example environments](../examples/README.md),
[development status](../README.md#development-status) and
[open work](../BACKLOG.md) for examples and current limitations.
