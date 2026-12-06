# FBX prototype

FBX manages jailed Firecracker microVMs on a Linux host. The manually started systemd service owns the control plane. Each running VM has its own jailed Firecracker process, Firecracker API socket, writable disk and TAP. VMs on the same named subnet share one bridge and can reach each other directly.

## Install on the host

Use Linux amd64 or arm64, Go 1.25, systemd, KVM, TUN/TAP, cgroup v2, iproute2, nftables, POSIX ACL support and IPv4 forwarding. Install `setfacl` (acl), `xorriso`, `debugfs`, `resize2fs` and `e2fsck` (e2fsprogs) and the OpenSSH client. The guest image needs cloud-init with NoCloud, OpenSSH, sudo, tar, and an ext4 root with its kernel and initramfs in /boot. Prefer a versioned Debian genericcloud raw image and a published digest. Reserve host UID/GID 60000–64999 for jail identities.

```bash
go build -o fbx .
sudo ./fbx firecracker install
sudo usermod -aG fbx "$USER"
```

Sign in again for the group membership to take effect. Install fetches the latest stable Firecracker release and verifies the architecture-specific archive with GitHub's published SHA-256. It installs the matching jailer and service. The unit is started on demand and has no boot enablement target. Starting or stopping it requires authorization from systemd, for example through sudo or a local polkit rule.

```bash
./fbx firecracker status
sudo ./fbx firecracker start
sudo ./fbx firecracker stop
sudo ./fbx firecracker upgrade
```

Run upgrade while stopped. It stages the verified replacement before switching the installed pair. The service binary is installed by `firecracker install`. For development iterations, rebuild and replace `/usr/local/libexec/fbx` as root while the service is stopped. See the [official Firecracker Getting Started guide](https://github.com/firecracker-microvm/firecracker/blob/main/docs/getting-started.md#getting-a-firecracker-binary) for Firecracker prerequisites and release details.

## Define and start VMs

```bash
./fbx network create dev 172.30.240.0/29
./fbx image create "$RAW_IMAGE_URL" debian:13 --digest "$RAW_IMAGE_DIGEST"
./fbx vm start dev-one --image debian:13 --network dev --ip 172.30.240.2 \
  --cpu 2 --mem 1024 --disk 8 --user sandbox --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
./fbx vm start dev-two --image debian:13 --network dev \
  --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
./fbx vm list -v
```

Alternatively, edit [fbx.example.yaml](fbx.example.yaml) and run `./fbx vm start --all --config fbx.example.yaml`. The top-level `network`, `image`, and `vm` maps are keyed by name. When starting from YAML, referenced networks and images are registered on demand. A single VM can use flag overrides. Saved VMs retain their configuration across stops. Deleting and recreating a VM replaces that configuration and its writable disk.

The first usable address is the bridge gateway. A VM gets the next unassigned address if `--ip` is omitted; explicit addresses are checked against all running and stopped VMs in the subnet. Omitting `--network` selects the user's default subnet. Networks are registered per user, with overlapping CIDRs rejected across the host. Enable `net.ipv4.ip_forward` and permit the forwarding and host access in your host firewall. FBX installs per-subnet NAT rules and leaves the bridge available while the subnet exists.

Start returns once the Firecracker API accepts the boot action. Cloud-init and SSH may still be coming up. Guest SSH listens on TCP 22 with public-key authentication. Omit the bcrypt hash to generate and display a sudo password upon initial disk creation. FBX hashes the generated password in-process using `golang.org/x/crypto/bcrypt` at cost 10. Raw downloads are cached under `/var/tmp/fcrawimg/<uid>`. Image templates and per-VM disks live under `~/.local/share/fcimages`. Use the same regular account and login home consistently.

## Provision

```bash
./fbx vm provision dev-one tasks.example.yaml --plan
./fbx vm provision dev-one tasks.example.yaml --ask-become-pass
```

Tasks use the existing Firecracker Sandbox format with named ordered `bash`, `script`, `cp`, and `download` entries. Relative local paths resolve from the taskfile. `become` defaults to false. Elevated steps use guest sudo, and `--ask-become-pass` (or `-K`) prompts once. The client uses OpenSSH keys or ssh-agent. As in the previous local workflow, provisioning skips host-key checking and leaves known_hosts untouched. Recursive transfers skip symlinks.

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

Plain `vm list` shows running instances. Use `-v` to include stopped instances, their IPs and hardware. Stop preserves the VM disk and address. VM delete removes running or stopped VMs and their disks. Network deletion requires that no VM still references the network. `image delete --all` and `network delete --all` require confirmation. Deleting an image removes its registered template. Existing VMs have independent writable copies, and raw downloads stay cached.

## Control plane

The CLI authenticates to the root service through the group-restricted local Unix socket at `/run/fbx/manager.sock`. The manager scopes requests to the Unix peer's UID. The manager sends machine, boot, drive, network, start, and shutdown requests to each VM's private Firecracker API socket. Image import and provisioning run as the regular user. Add only users trusted to run local VMs to the `fbx` group.

Run `go test ./...` and `go vet ./...`. Host integration requires a Linux systemd/KVM host. Test two VMs on one shared subnet, internet reachability, host SSH, stop/restart, and cleanup before relying on this prototype.
