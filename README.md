# FBX - Firecracker Sandboxes for your Dev Workloads

FBX orchestrates jailed Firecracker microVMs on a Linux host.
VMs, images and networks can be managed directly via commands or declaratively, via yaml files.
This way, fbx simplifies the managment of local micro VM clusters.
Use it to quickly spin up a local dev-cluster, sandbox your agents securely or simply have fun with lightweight virtualization.
The design of this tool is heavily inspired by tools like [Docker](https://www.docker.com/), [Vagrant](https://developer.hashicorp.com/vagrant) and [Ansible](https://docs.ansible.com/projects/ansible/latest/index.html).

Technically, fbx consists of two parts: A management server and a cli.
The managment server is running as a systemd service that can be started on demand (the fbx cli handles this for you - no need to interact with systemd directly).
The server owns the control plane.
Each running VM has its own jailed Firecracker process, Firecracker API socket, writable disk and TAP.
VMs can be assigned to subnets that can be created via fbx.
VMs on the same named subnet share one bridge and can reach each other directly.

## Install on the host

This section explains the prerequisites for both, host and guest.
Most requirements should be met out of the box by modern Linux distributions and require no extra configuration.
The packages listed below are mostly required to handle image preparation for the micro VM setup.

### Prerequisites

- Supported Operating Systems:
    - Linux amd64
    - Linux arm64
- Go: 1.25+
- KVM accessible on host
- systemd
- cgroup v2
- iproute2
- nftables
- POSIX ACL support 
- IPv4 forwarding enabled on host (can be temporarily enabled using [ipforward.sh](./ipforward.sh))
- Packages/programs installed on host:
    - `setfacl` (acl)
    - `xorriso`
    - `debugfs`
    - `resize2fs`
    - `e2fsck` (e2fsprogs) 
    - OpenSSH client
- Guest image:
    - cloud-init with NoCloud
    - OpenSSH
    - ext4 root
    - kernel and initramfs in /boot
    - Prefer a versioned Debian genericcloud raw image and a published digest (when in doubt, stick with the debian cloud image from the [example config](./examples/dev-sandbox/dev-vm.yaml))
- Reserve host UID/GID 60000–64999 for jail identities


### Installation

At this point, using `go install` is the preferred way to install fbx.
Ensure that go is properly installed and $GOPATH/bin is on your $PATH (see the [Go installation instructions](https://go.dev/doc/install) for details).

```bash
go install github.com/bendahl/fbx@latest .
sudo fbx firecracker install
sudo usermod -aG fbx "$USER"
```

Sign in again for the group membership to take effect.
Install fetches the latest stable Firecracker release and verifies the architecture-specific archive with GitHub's published SHA-256.
It installs the matching jailer and service.
The unit is started on demand and has no boot enablement target.
Starting or stopping it requires authorization from systemd, for example through sudo or a local polkit rule.

```bash
./fbx firecracker status
sudo ./fbx firecracker start
sudo ./fbx firecracker stop
sudo ./fbx firecracker upgrade
```

Run upgrade while stopped.
It stages the verified replacement before switching the installed pair.
The service binary is installed by `firecracker install`.
For development iterations, rebuild and replace `/usr/local/libexec/fbx` as root while the service is stopped.
See the [official Firecracker Getting Started guide](https://github.com/firecracker-microvm/firecracker/blob/main/docs/getting-started.md#getting-a-firecracker-binary) for Firecracker prerequisites and release details.

## Define and start VMs

```bash
./fbx network create dev 172.30.240.0/29
./fbx image create "$RAW_IMAGE_URL" debian:13 --digest "$RAW_IMAGE_DIGEST"
./fbx vm start dev-one --image debian:13 --network dev --ip 172.30.240.2 --cpu 2 --mem 1024 --disk 8 --user sandbox --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
./fbx vm start dev-two --image debian:13 --network dev --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
./fbx vm list -a -v
```

Alternatively, yaml can be used to declare the infrastructure (see [the dev-sandbox example](./examples/dev-sandbox/) for an introduction).
The top-level `network`, `image`, and `vm` maps are keyed by name.
When starting from YAML, referenced networks and images are registered on demand.
A single VM can use flag overrides.
Saved VMs retain their configuration across stops.
Deleting and recreating a VM replaces that configuration and its writable disk.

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

To add some basic automation on top of cloud-init, fbx allows to define provisioning steps in yaml files.

To see which steps will be executed without acutally altering the vm state, simply add --plan to the provisioning call, as is shown below.

Provisiong steps are declared in tasks.

Each task has a name and a certain provisioner that has a certain capability/function to offer.
At this point, the following provisioners can be used within tasks:
- `bash` - executes bash command on the guest
- `script` - uploads and executes a shell script on the guest
- `cp` - copies files from the host to the guest (can also handle recursive copying)
- `download` - downloads file from the guest to the host (can also handle recursive copying)

Note that each provisioner has its own set of parameters to be specified per task.

See the [example tasks](./examples/tasks/tasks.example.yaml), [vm setup provisioning](./examples/dev-sandbox/provisioner.yaml) and the [copy provisioner configuration](./examples/dev-sandbox/provisioner-cp.yaml) for more details.

Example calls:

```bash
# Show which tasks will be executed
./fbx vm provision dev-one tasks.example.yaml --plan
# Execute the tasks and ask for the sudo password
./fbx vm provision dev-one tasks.example.yaml --ask-become-pass
```

Relative local paths resolve from the taskfile.
`become` tells the provisioner that a certain task required elevated (sudo) permissions.

It defaults to false.
Elevated steps use guest sudo, and `--ask-become-pass` (or `-K`) prompts once.
The client uses OpenSSH keys or ssh-agent.
As in the previous local workflow, provisioning skips host-key checking and leaves known_hosts untouched.
Recursive transfers skip symlinks.

## Stop and delete

```bash
./fbx vm stop dev-one
./fbx vm stop --all
./fbx vm delete dev-one
./fbx vm delete --all
./fbx image list
./fbx image delete debian:13
./fbx network list
./fbx network delete dev
```

Plain `vm list` shows running instances.
Use `-v` to include stopped instances, their IPs and hardware.

Stop preserves the VM disk and address.
VM delete removes running or stopped VMs and their disks.
Network deletion requires that no VM still references the network.
`image delete --all` and `network delete --all` require confirmation.
Deleting an image removes its registered template.
Existing VMs have independent writable copies, and raw downloads stay cached.

## Control plane

The CLI authenticates to the root service through the group-restricted local Unix socket at `/run/fbx/manager.sock`.
The manager scopes requests to the Unix peer's UID.
The manager sends machine, boot, drive, network, start, and shutdown requests to each VM's private Firecracker API socket.
Image import and provisioning run as the regular user.
Add only users trusted to run local VMs to the `fbx` group.
