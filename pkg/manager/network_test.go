package manager

import (
	"testing"

	"fbx/pkg/config"
)

func TestAllocateSharedSubnet(t *testing.T) {
	n := Subnet{Name: "dev", CIDR: "172.30.240.0/29", UID: 1000}
	s := server{state: state{VMs: map[string]Instance{
		"first":  {UID: 1000, IP: "172.30.240.2", Spec: config.VM{Network: "dev"}},
		"second": {UID: 1000, IP: "172.30.240.3", Spec: config.VM{Network: "dev"}},
	}}}
	got, err := s.allocate(n, "")
	if err != nil || got != "172.30.240.4" {
		t.Fatalf("next address %q, %v", got, err)
	}
	for _, ip := range []string{"172.30.240.1", "172.30.240.3", "172.30.240.7", "172.30.241.5"} {
		if _, err := s.allocate(n, ip); err == nil {
			t.Errorf("accepted unavailable IP %s", ip)
		}
	}
	if got, err := s.allocate(n, "172.30.240.5"); err != nil || got != "172.30.240.5" {
		t.Fatalf("explicit address %q, %v", got, err)
	}
}
