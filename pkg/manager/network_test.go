package manager

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/config"
)

func TestSubnetPrefixBounds(t *testing.T) {
	for _, block := range []struct {
		address string
		minimum int
	}{{"10.0.0.0", 8}, {"172.16.0.0", 12}, {"192.168.0.0", 16}} {
		for _, bits := range []int{block.minimum - 1, block.minimum, 24, 30, 31, 32} {
			cidr := fmt.Sprintf("%s/%d", block.address, bits)
			t.Run(cidr, func(t *testing.T) {
				prefix, err := subnet(cidr)
				valid := bits >= block.minimum && bits <= 30
				if (err == nil) != valid {
					t.Fatalf("subnet(%q) = %v, %v; valid=%t", cidr, prefix, err, valid)
				}
				if valid && prefix.String() != cidr {
					t.Fatalf("subnet changed accepted CIDR: %s", prefix)
				}
			})
		}
	}
}

func TestSubnetAddressBounds(t *testing.T) {
	for _, cidr := range []string{
		"10.0.0.0/30", "10.128.0.0/30", "10.255.255.252/30",
		"172.16.0.0/30", "172.24.0.0/30", "172.31.255.252/30",
		"192.168.0.0/30", "192.168.128.0/30", "192.168.255.252/30",
	} {
		t.Run(cidr, func(t *testing.T) {
			if _, err := subnet(cidr); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, cidr := range []string{
		"9.255.255.252/30", "11.0.0.0/30", "172.15.255.252/30", "172.32.0.0/30",
		"192.167.255.252/30", "192.169.0.0/30", "192.168.10.1/24",
		"", "not-a-prefix", "10.0.0.0/-1", "10.0.0.0/33", "0.0.0.0/0", "172.0.0.0/11",
		"127.0.0.0/8", "169.254.0.0/16", "fc00::/64", "::ffff:10.0.0.0/120",
	} {
		t.Run(cidr, func(t *testing.T) {
			if _, err := subnet(cidr); err == nil {
				t.Fatalf("accepted invalid subnet %q", cidr)
			}
		})
	}
}

func TestAllocateExplicitAddressBounds(t *testing.T) {
	n := Subnet{Name: "dev", CIDR: "192.168.10.0/29", UID: 1000}
	s := server{}
	for _, ip := range []string{"192.168.10.2", "192.168.10.4", "192.168.10.6"} {
		t.Run(ip, func(t *testing.T) {
			got, err := s.allocate(n, ip)
			if err != nil || got != ip {
				t.Fatalf("allocate(%q) = %q, %v", ip, got, err)
			}
		})
	}
	for _, ip := range []string{"192.168.9.255", "192.168.10.0", "192.168.10.1", "192.168.10.7", "192.168.10.8", "invalid", "2001:db8::2"} {
		t.Run(ip, func(t *testing.T) {
			if got, err := s.allocate(n, ip); err == nil || got != "" || !strings.Contains(err.Error(), "outside usable guest range") {
				t.Fatalf("accepted invalid guest IP: %q, %v", got, err)
			}
		})
	}
}

func TestAllocateAutomaticBoundsAndExhaustion(t *testing.T) {
	for _, tc := range []struct {
		name, cidr, want string
		used             []int
	}{
		{"empty", "192.168.10.0/29", "192.168.10.2", nil},
		{"one assigned", "192.168.10.0/29", "192.168.10.3", []int{2}},
		{"last free", "192.168.10.0/29", "192.168.10.6", []int{2, 3, 4, 5}},
		{"first free", "192.168.10.0/29", "192.168.10.2", []int{3, 4, 5, 6}},
		{"middle hole", "192.168.10.0/29", "192.168.10.4", []int{2, 3, 5, 6}},
		{"full", "192.168.10.0/29", "", []int{2, 3, 4, 5, 6}},
		{"smallest free", "192.168.10.0/30", "192.168.10.2", nil},
		{"smallest full", "192.168.10.0/30", "", []int{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := Subnet{Name: "dev", CIDR: tc.cidr, UID: 1000}
			s := server{state: state{VMs: map[string]Instance{}}}
			for _, suffix := range tc.used {
				ip := fmt.Sprintf("192.168.10.%d", suffix)
				s.VMs[ip] = Instance{UID: n.UID, IP: ip, Spec: config.VM{Network: n.Name}}
			}
			got, err := s.allocate(n, "")
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("allocate = %q, %v; want %q", got, err, tc.want)
			}
			if tc.want == "" && !strings.Contains(err.Error(), "no free guest IPs") {
				t.Fatalf("unexpected exhaustion error: %v", err)
			}
		})
	}
}

func TestAllocateReservationScope(t *testing.T) {
	n := Subnet{Name: "dev", CIDR: "192.168.10.0/29", UID: 1000}
	for _, tc := range []struct {
		name    string
		uid     int
		network string
		running bool
		used    bool
	}{
		{"stopped", 1000, "dev", false, true},
		{"running", 1000, "dev", true, true},
		{"other owner", 1001, "dev", true, false},
		{"other network", 1000, "other", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := server{state: state{VMs: map[string]Instance{
				"existing": {UID: tc.uid, IP: "192.168.10.2", Running: tc.running, Spec: config.VM{Network: tc.network}},
			}}}
			if _, err := s.allocate(n, "192.168.10.2"); (err != nil) != tc.used {
				t.Fatalf("explicit reservation: %v; used=%t", err, tc.used)
			}
			want := "192.168.10.2"
			if tc.used {
				want = "192.168.10.3"
			}
			if got, err := s.allocate(n, ""); err != nil || got != want {
				t.Fatalf("automatic allocation = %q, %v; want %s", got, err, want)
			}
			delete(s.VMs, "existing")
			if got, err := s.allocate(n, ""); err != nil || got != "192.168.10.2" {
				t.Fatalf("released reservation not reusable: %q, %v", got, err)
			}
		})
	}
}

// registrationServer rejects unexpected host work and keeps persistence explicit.
// Tests replace individual operations only when their scenario reaches that step.
func registrationServer(t *testing.T) *server {
	t.Helper()
	return &server{
		state: state{Networks: map[string]Subnet{}},
		registeringNetworks: networkRegistration{
			routesOverlap: func(_ context.Context, _ netip.Prefix, _ string) error { t.Fatal("unexpected route query"); return nil },
			newID:         func() (string, error) { t.Fatal("unexpected identity generation"); return "", nil },
			save:          func() error { t.Fatal("unexpected persistence"); return nil },
		},
	}
}

func TestCreateNetworkValidationAndReuse(t *testing.T) {
	for _, tc := range []struct{ name, cidr string }{
		{"", "192.168.10.0/24"}, {strings.Repeat("a", 49), "192.168.10.0/24"},
		{"invalid/name", "192.168.10.0/24"}, {"dev", "192.168.10.1/24"},
	} {
		t.Run(tc.name+tc.cidr, func(t *testing.T) {
			s := registrationServer(t)
			if _, err := s.createNetwork(1000, tc.name, tc.cidr); err == nil || len(s.Networks) != 0 {
				t.Fatalf("invalid registration changed state: %v", err)
			}
		})
	}
	for _, length := range []int{1, 24, 48} {
		t.Run(fmt.Sprint(length), func(t *testing.T) {
			s := registrationServer(t)
			name := strings.Repeat("a", length)
			existing := Subnet{Name: name, UID: 1000, CIDR: "192.168.10.0/24", Bridge: "fbxexisting"}
			s.Networks[ownKey(1000, name)] = existing
			got, err := s.createNetwork(1000, name, existing.CIDR)
			if err != nil || got != existing || len(s.Networks) != 1 {
				t.Fatalf("idempotent registration = %+v, %v", got, err)
			}
			if _, err := s.createNetwork(1000, name, "192.168.11.0/24"); err == nil || s.Networks[ownKey(1000, name)] != existing {
				t.Fatalf("conflicting reuse changed state: %v", err)
			}
		})
	}
}

func TestCreateNetworkConflictsAndPersistence(t *testing.T) {
	for _, owner := range []int{1000, 1001} {
		for _, cidr := range []string{"192.168.10.0/24", "192.168.10.0/25", "192.168.0.0/16"} {
			t.Run(fmt.Sprintf("owner=%d/%s", owner, cidr), func(t *testing.T) {
				s := registrationServer(t)
				existing := Subnet{Name: "existing", UID: owner, CIDR: cidr}
				s.Networks[ownKey(owner, existing.Name)] = existing
				if _, err := s.createNetwork(1000, "dev", "192.168.10.0/24"); !errors.Is(err, errOverlap) || len(s.Networks) != 1 {
					t.Fatalf("registered overlap = %v", err)
				}
			})
		}
	}
	for _, failAt := range []string{"", "routes", "identity", "save"} {
		t.Run("failure="+failAt, func(t *testing.T) {
			s := registrationServer(t)
			existing := Subnet{Name: "dev", UID: 1001, CIDR: "192.168.11.0/24", Bridge: "fbxexisting"}
			s.Networks[ownKey(existing.UID, existing.Name)] = existing
			failure := errors.New("fixture registration failure")
			var events []string
			step := func(name string) error {
				events = append(events, name)
				if name == failAt {
					return failure
				}
				return nil
			}
			s.registeringNetworks.routesOverlap = func(_ context.Context, prefix netip.Prefix, bridge string) error {
				if prefix.String() != "192.168.10.0/24" || bridge != "" {
					t.Fatal("incorrect registration route query")
				}
				return step("routes")
			}
			s.registeringNetworks.newID = func() (string, error) { return "0123456789ab", step("identity") }
			s.registeringNetworks.save = func() error {
				if got := s.Networks[ownKey(1000, "dev")]; got.Bridge != "fbx0123456789ab" || got.UID != 1000 || got.Name != "dev" || got.CIDR != "192.168.10.0/24" {
					t.Fatalf("persisting incorrect network: %+v", got)
				}
				return step("save")
			}
			got, err := s.createNetwork(1000, "dev", "192.168.10.0/24")
			wantEvents := []string{"routes", "identity", "save"}
			if failAt != "" {
				for i, event := range wantEvents {
					if event == failAt {
						wantEvents = wantEvents[:i+1]
						break
					}
				}
				if !errors.Is(err, failure) || got != (Subnet{}) || len(s.Networks) != 1 {
					t.Fatalf("failure did not roll back registration: %+v, %v", got, err)
				}
			} else if err != nil || got != s.Networks[ownKey(1000, "dev")] || len(got.Bridge) != 15 || len(s.Networks) != 2 {
				t.Fatalf("registration = %+v, %v", got, err)
			}
			if !reflect.DeepEqual(events, wantEvents) || s.Networks[ownKey(existing.UID, existing.Name)] != existing {
				t.Fatalf("events/state changed: %v; want %v", events, wantEvents)
			}
		})
	}
}

func TestCreateNetworkPreservesExistingNetworks(t *testing.T) {
	for _, count := range []int{0, 1, 3} {
		for _, length := range []int{1, 24, 48} {
			t.Run(fmt.Sprintf("existing=%d/nameLength=%d", count, length), func(t *testing.T) {
				s := registrationServer(t)
				before := map[string]Subnet{}
				for i := 0; i < count; i++ {
					n := Subnet{Name: fmt.Sprintf("existing-%d", i), UID: 1000 + i, CIDR: fmt.Sprintf("192.168.%d.0/24", 20+i)}
					key := ownKey(n.UID, n.Name)
					s.Networks[key], before[key] = n, n
				}
				name := strings.Repeat("a", length)
				s.registeringNetworks.routesOverlap = func(context.Context, netip.Prefix, string) error { return nil }
				// Use the native token default without persisting to the host.
				s.registeringNetworks.newID = nil
				saves := 0
				s.registeringNetworks.save = func() error {
					saves++
					if len(s.Networks) != count+1 {
						t.Fatal("save did not observe the new registration")
					}
					return nil
				}
				got, err := s.createNetwork(1000, name, "192.168.10.0/24")
				if err != nil || len(s.Networks) != count+1 || saves != 1 || got.Name != name || got.UID != 1000 || got.CIDR != "192.168.10.0/24" {
					t.Fatalf("registration failed: %v", err)
				}
				if len(got.Bridge) != 15 || !strings.HasPrefix(got.Bridge, "fbx") || strings.Trim(got.Bridge[3:], "0123456789abcdef") != "" {
					t.Fatal("invalid generated bridge format")
				}
				for key, existing := range before {
					if s.Networks[key] != existing {
						t.Fatal("registration changed another network")
					}
				}
			})
		}
	}
}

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
