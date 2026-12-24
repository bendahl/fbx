# Networks

[Documentation index](README.md)

A named network is a private IPv4 subnet shared by one user's VMs. Its bridge
is created on first VM startup. VMs on that bridge can communicate directly;
the host can reach each guest by its IP. FBX configures outbound NAT.

## Create and list networks

```bash
# Register a private subnet; choose a range that avoids host/VPN routes.
fbx network create dev 172.30.240.0/29

# List your registered network names and CIDRs, including unused networks.
fbx network list
```

Use an aligned RFC 1918 IPv4 subnet within `10.0.0.0/8`, `172.16.0.0/12` or
`192.168.0.0/16`, with a prefix length of at most 30. Network names follow the
[VM naming rules](vm.md#creation-settings). Registered subnets cannot overlap
other FBX subnets across the host; host route conflicts are also checked.

Repeating creation with the same name and CIDR reuses the network. A different
CIDR under an existing name is rejected. There is no in-place network update:
remove referring VMs and the network before recreating it with a new range.

## Attach VMs and assign addresses

```bash
# Choose a fixed IP on the registered subnet.
fbx vm create dev-one --image debian:13 --network dev --ip 172.30.240.2 \
  --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"

# Omit --ip to reserve the next available guest address on the same subnet.
fbx vm create dev-two --image debian:13 --network dev \
  --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"

# Omit --network to use an automatically allocated default network.
fbx vm create isolated --image debian:13 \
  --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
```

These commands require a [registered image](images.md). The first usable address
is the bridge gateway (`172.30.240.1` above). Guest allocation starts at the next
address; the subnet and broadcast addresses are unavailable. Explicit addresses
must be in the usable guest range and unassigned. Running and stopped VMs both
reserve their addresses; stopping does not release an IP.

The per-user `default` network is created when first needed, choosing a free
`/24` within `172.29.0.0/16`. Named networks are scoped to your account even
though overlap checks span all users.

## YAML configuration

Save as `networks.yaml`:

```yaml
# A file can contain networks without images or VMs.
network:
  dev:
    cidr: 172.30.240.0/29 # Gateway .1; guests .2 through .6.
```

```bash
# Register every listed network; no VM is created by this file.
fbx stack create -f networks.yaml

# Remove only the listed networks, subject to VM reference checks.
fbx stack delete -f networks.yaml
```

See [stacks](stack.md) for a complete network/image/VM configuration.

## Forwarding and host firewalls

```bash
# Enable host IPv4 forwarding temporarily, until reboot.
sudo sysctl -w net.ipv4.ip_forward=1

# Optional: persist the setting and apply it now.
printf 'net.ipv4.ip_forward = 1\n' | sudo tee /etc/sysctl.d/90-fbx-forwarding.conf
sudo sysctl -p /etc/sysctl.d/90-fbx-forwarding.conf
```

Permit guest forwarding and the host access you need in your host firewall.
FBX adds per-subnet nftables masquerading and forwarding rules. It restricts
forwarding between FBX bridges and new inbound forwarded connections; same-bridge
guests can communicate directly. IPv6 networking and cross-host routing are not
configured by these commands. See
[host networking architecture](../ARCHITECTURE.md#71-host-and-network).

## Delete unused networks

```bash
# Remove one unused network and its shared bridge/firewall resources.
fbx network delete dev

# Attempt all your unused networks after a confirmation prompt (defaults to no).
fbx network delete --all
```

A network referenced by any registered VM cannot be deleted, including when
that VM is stopped. Delete the referring VMs first. Bulk deletion attempts the
other networks and reports those still in use. Stopping VMs retains the shared
bridge and NAT rules; starting after reboot recreates missing host networking.
Networks and images omitted from a stack file are retained by stack deletion,
including an implicitly created default network.
