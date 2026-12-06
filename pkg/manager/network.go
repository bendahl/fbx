package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"

	"fbx/pkg/config"
	"fbx/pkg/host"
)

var errOverlap = errors.New("subnet overlaps an existing network")
var private = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16")}

func subnet(cidr string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(cidr)
	if err == nil && p.Addr().Is4() && p == p.Masked() && p.Bits() <= 30 {
		for _, q := range private {
			if q.Bits() <= p.Bits() && q.Contains(p.Addr()) {
				return p, nil
			}
		}
	}
	return p, errors.New("expected an aligned RFC 1918 IPv4 subnet with room for a gateway and VM")
}
func tool(ctx context.Context, name string, args ...string) ([]byte, error) {
	path, err := host.Tool(name)
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, out)
	}
	return out, nil
}
func routesOverlap(ctx context.Context, p netip.Prefix, bridge string) error {
	data, err := tool(ctx, "ip", "-j", "-4", "route", "show", "table", "all")
	if err != nil {
		return err
	}
	var routes []struct{ Dst, Dev string }
	if err = json.Unmarshal(data, &routes); err != nil {
		return err
	}
	for _, r := range routes {
		if r.Dev == bridge {
			continue
		}
		q, err := netip.ParsePrefix(r.Dst)
		if err != nil {
			if a, e := netip.ParseAddr(r.Dst); e == nil {
				q = netip.PrefixFrom(a, 32)
			}
		}
		if q.IsValid() && q.Bits() > 0 && p.Overlaps(q) {
			return fmt.Errorf("%w: %s", errOverlap, q)
		}
	}
	return nil
}
func (s *server) createNetwork(uid int, name, cidr string) (Subnet, error) {
	if !config.Name(name) {
		return Subnet{}, errors.New("invalid network name")
	}
	p, err := subnet(cidr)
	if err != nil {
		return Subnet{}, err
	}
	key := ownKey(uid, name)
	if old, ok := s.Networks[key]; ok {
		if old.CIDR == cidr {
			return old, nil
		}
		return Subnet{}, errors.New("network already exists with another CIDR")
	}
	for _, n := range s.Networks {
		if p.Overlaps(netip.MustParsePrefix(n.CIDR)) {
			return Subnet{}, errOverlap
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = routesOverlap(ctx, p, ""); err != nil {
		return Subnet{}, err
	}
	id, err := token()
	if err != nil {
		return Subnet{}, err
	}
	n := Subnet{Name: name, CIDR: cidr, Bridge: "fbx" + id, UID: uid}
	s.Networks[key] = n
	if err = s.save(); err != nil {
		delete(s.Networks, key)
		return Subnet{}, err
	}
	return n, nil
}
func (s *server) allocate(n Subnet, want string) (string, error) {
	p := netip.MustParsePrefix(n.CIDR)
	used := map[string]bool{}
	for _, v := range s.VMs {
		if v.UID == n.UID && v.Spec.Network == n.Name {
			used[v.IP] = true
		}
	}
	first := p.Addr().Next().Next()
	if want != "" {
		ip, err := netip.ParseAddr(want)
		if err != nil || !p.Contains(ip) || ip.Less(first) || !p.Contains(ip.Next()) {
			return "", errors.New("IP is outside usable guest range")
		}
		if used[ip.String()] {
			return "", errors.New("IP is already assigned")
		}
		return ip.String(), nil
	}
	for ip := first; p.Contains(ip.Next()); ip = ip.Next() {
		if !used[ip.String()] {
			return ip.String(), nil
		}
	}
	return "", errors.New("subnet has no free guest IPs")
}
func linkExists(name string) bool { _, err := os.Stat("/sys/class/net/" + name); return err == nil }
func ownBridge(n Subnet) error {
	b, err := os.ReadFile("/sys/class/net/" + n.Bridge + "/ifalias")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(b)) != "fbx:"+n.Bridge {
		return errors.New("bridge name belongs to an unmanaged interface")
	}
	return nil
}
func ensureBridge(ctx context.Context, n Subnet) error {
	p := netip.MustParsePrefix(n.CIDR)
	skip := ""
	if linkExists(n.Bridge) {
		if err := ownBridge(n); err != nil {
			return err
		}
		skip = n.Bridge
	}
	if err := routesOverlap(ctx, p, skip); err != nil {
		return err
	}
	if skip == "" {
		if _, err := tool(ctx, "ip", "link", "add", n.Bridge, "type", "bridge"); err != nil {
			return err
		}
		if _, err := tool(ctx, "ip", "link", "set", "dev", n.Bridge, "alias", "fbx:"+n.Bridge); err != nil {
			_, _ = tool(ctx, "ip", "link", "del", n.Bridge)
			return err
		}
	}
	address := fmt.Sprintf("%s/%d", p.Addr().Next(), p.Bits())
	if _, err := tool(ctx, "ip", "addr", "replace", address, "dev", n.Bridge); err != nil {
		return err
	}
	if _, err := tool(ctx, "ip", "link", "set", "dev", n.Bridge, "up"); err != nil {
		return err
	}
	forwarding, err := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(forwarding)) != "1" {
		return errors.New("enable net.ipv4.ip_forward on the host")
	}
	// Retain a per-network table while the subnet exists.
	if _, err := tool(ctx, "nft", "list", "table", "inet", n.Bridge); err == nil {
		return nil
	}
	nft, err := host.Tool("nft")
	if err != nil {
		return err
	}
	rules := fmt.Sprintf(`table inet %s {
 chain nat { type nat hook postrouting priority srcnat; policy accept;
  iifname "%s" ip saddr %s oifname != "%s" masquerade
 }
 chain forward { type filter hook forward priority -10; policy accept;
  iifname "%s" ip saddr != %s drop
  iifname "%s" oifname "fbx*" oifname != "%s" drop
  oifname "%s" iifname != "%s" ct state != { established, related } drop
 }
}
`, n.Bridge, n.Bridge, n.CIDR, n.Bridge, n.Bridge, n.CIDR, n.Bridge, n.Bridge, n.Bridge, n.Bridge)
	cmd := exec.CommandContext(ctx, nft, "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("install subnet NAT: %w: %s", err, out)
	}
	return nil
}
func removeNetwork(n Subnet) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if linkExists(n.Bridge) {
		if err := ownBridge(n); err != nil {
			return err
		}
		if _, err := tool(ctx, "ip", "link", "del", n.Bridge); err != nil {
			return err
		}
	}
	if _, err := tool(ctx, "nft", "list", "table", "inet", n.Bridge); err == nil {
		_, err = tool(ctx, "nft", "delete", "table", "inet", n.Bridge)
		return err
	}
	return nil
}
