# Installation

[Documentation index](README.md)

## Host prerequisites

Use a Linux amd64 or arm64 host with hardware virtualization available to KVM,
TUN/TAP, systemd, cgroup v2 and a filesystem supporting POSIX ACLs. Reserve host
UIDs and GIDs 60000–64999 for jail identities. Nested virtualization must be
available if the host itself is a VM.

Networking requires iproute2, nftables and IPv4 forwarding. Image and VM
preparation require `debugfs`, `resize2fs`, `e2fsck`, `xorriso` and `setfacl`.
Provisioning uses the OpenSSH client. The download examples also use curl and
CA certificates. On Debian/Ubuntu:

```bash
# Install the host utilities; Go is needed only for a source build.
sudo apt-get update
sudo apt-get install -y curl ca-certificates iproute2 nftables acl xorriso e2fsprogs openssh-client
```

Guest images need cloud-init with NoCloud, OpenSSH server, sudo, an ext4 root
filesystem, and a compatible kernel and initramfs in `/boot`. See
[images](images.md#compatible-images) before choosing an image.

## Install a release binary

Download the matching standalone binary from a
[GitHub Release](https://github.com/bendahl/fbx/releases). Release assets include
`fbx-linux-amd64`, `fbx-linux-arm64`, `SHA256SUMS`, `LICENSE` and `NOTICE`.
This example installs the selected release for your regular user:

```bash
# Select a release tag and the binary matching your host.
fbx_version=v0.2.0
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported host architecture" >&2; exit 1 ;;
esac
release_url="https://github.com/bendahl/fbx/releases/download/${fbx_version}"
fbx_download=$(mktemp -d)

# Verify the downloaded binary before installing it on your PATH.
curl -fL "$release_url/fbx-linux-$arch" -o "$fbx_download/fbx-linux-$arch" &&
  curl -fL "$release_url/SHA256SUMS" -o "$fbx_download/SHA256SUMS" &&
  (cd "$fbx_download" && sha256sum --ignore-missing -c SHA256SUMS) &&
  install -Dm755 "$fbx_download/fbx-linux-$arch" "$HOME/.local/bin/fbx"
export PATH="$HOME/.local/bin:$PATH"
```

Keep `~/.local/bin` on your login shell's `PATH`. The downloaded files remain in
the temporary directory named by `fbx_download`. To update the CLI later, repeat
the download with the desired release tag, then
[upgrade the manager](#upgrade-the-fbx-manager).

## Build from source

Source builds require Git and Go 1.27.5 or newer; use the latest Go 1.27 patch
release. From a checkout:

```bash
# Fetch the source if you do not already have a checkout.
git clone https://github.com/bendahl/fbx.git
cd fbx

# Install into GOBIN, or the default Go binary directory when GOBIN is unset.
./build.sh install
go_bin=$(go env GOBIN)
export PATH="${go_bin:-$(go env GOPATH)/bin}:$PATH"

# Alternatively, build ./fbx without installing it.
./build.sh
```

Keep the chosen Go binary directory on your login shell's `PATH`. A clean
tagged build embeds its tag and full commit hash. Development builds show
`(dev)` and the nearest reachable tag, falling back to the commit hash.
Plain Go builds use embedded Go build metadata and may omit the previous tag.

The [tagged release workflow](../.github/workflows/tag-build.yml) runs unit tests
and cross-builds Linux amd64/arm64 binaries with CGO disabled through `build.sh`.
It uses the Go version in `go.mod`, publishes the five release assets above and
replaces its named assets on reruns. New releases use generated notes; a draft
is published after successful upload. Host integration tests are not run there.

## Install and start Firecracker

```bash
# Install the latest stable Firecracker, its matching jailer and the FBX service.
sudo "$(command -v fbx)" firecracker install

# Enable forwarding until reboot; host firewall rules must also permit traffic.
sudo sysctl -w net.ipv4.ip_forward=1

# Check installation and explicitly start the manager.
fbx firecracker status
sudo "$(command -v fbx)" firecracker start
```

Installation verifies the architecture-specific Firecracker archive against
GitHub's published SHA-256, installs the pair under `/opt/fbx/firecracker/`,
copies the manager to `/usr/local/libexec/fbx`, creates the `fbx` group and
installs `fbx.service`. Start the service explicitly after installation and
after each reboot. Service control requires systemd authorization, such as
sudo or a local polkit rule. `firecracker status` reports `absent`, `stopped`
or `started`.

For forwarding that persists across host reboots, see the
[network guide](network.md#forwarding-and-host-firewalls). The
[Firecracker Getting Started guide](https://github.com/firecracker-microvm/firecracker/blob/main/docs/getting-started.md#getting-a-firecracker-binary)
has further host and release details.

## Manager access

```bash
# The fbx group grants your CLI access to the manager's Unix socket.
sudo usermod -aG fbx "$USER"
newgrp fbx
```

Continue in the new shell, or sign out and back in. Add only users trusted to
run local VMs. The manager authenticates Unix peer credentials on
`/run/fbx/manager.sock` and rejects root clients for resource operations.
The root manager launches the jailer with a separate UID/GID per VM; your
regular account does not need `kvm` group membership for this workflow.
See [architecture](../ARCHITECTURE.md#8-crosscutting-concepts) for isolation details.

## Check versions and service state

```bash
# Show CLI and installed manager versions, then the installed Firecracker release.
fbx version
fbx firecracker version
fbx firecracker status

# Inspect systemd diagnostics if the service does not start.
sudo systemctl status fbx.service
sudo journalctl -u fbx.service -n 50
```

`fbx version` describes the manager file on disk, which may differ from the
running process after a deferred restart. `firecracker version` reports
`UNKNOWN` when no active release link exists.

## Upgrade Firecracker and the jailer

```bash
# Stopping the service stops every VM it supervises.
sudo "$(command -v fbx)" firecracker stop
sudo "$(command -v fbx)" firecracker upgrade
sudo "$(command -v fbx)" firecracker start

# Start your saved VMs again as your regular user.
fbx vm start --all
```

Stop the service before installing or upgrading Firecracker. The upgrade stages
and verifies the replacement before switching the installed pair. Updating
Firecracker does not replace the FBX manager executable.

## Upgrade the FBX manager

```bash
# After updating the CLI, install that executable as the manager.
sudo "$(command -v fbx)" manager upgrade
```

Confirm replacement with `y`. If a different manager build is running, a separate
prompt asks whether to restart. **Restarting stops all VMs managed by the
service.** Start them again manually as needed. Press Enter to defer the restart
until the next service start. Both prompts default to no; a stopped service
stays stopped. Use `firecracker upgrade` separately for Firecracker and the jailer.

Next: [prepare an image](images.md) and [create a VM](vm.md), or define a
[stack](stack.md).
