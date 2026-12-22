package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// networkFixture keeps sysfs aliases and forwarding files real in a private
// temporary tree. Commands model only owned fixture resources, never host state.
type networkFixture struct {
	t             *testing.T
	n             Subnet
	operations    networkOperations
	events        []string
	routes, rules string
	address       string
	tablePresent  bool
	failAt        string
	failure       error
	contexts      []context.Context
}

func newNetworkFixture(t *testing.T) *networkFixture {
	t.Helper()
	root := t.TempDir()
	f := &networkFixture{
		t: t, n: Subnet{Name: "dev", UID: 1000, CIDR: "192.168.10.0/24", Bridge: "fbx0123456789ab"},
		routes: "[]", address: "192.168.10.1/24", failure: errors.New("fixture network failure"),
		operations: networkOperations{sysfsRoot: filepath.Join(root, "net"), forwardingPath: filepath.Join(root, "ip_forward")},
	}
	if err := os.Mkdir(f.operations.sysfsRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.operations.forwardingPath, []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.operations.commands = networkCommands{
		resolve: func(name string) (string, error) {
			if name != "ip" && name != "nft" {
				t.Fatalf("unexpected tool %q", name)
			}
			return "/fixture/" + name, nil
		},
		run: f.run,
	}
	return f
}

func (f *networkFixture) bridgeDir() string { return filepath.Join(f.operations.sysfsRoot, f.n.Bridge) }

func (f *networkFixture) setBridge(alias string) {
	f.t.Helper()
	if err := os.MkdirAll(f.bridgeDir(), 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.bridgeDir(), "ifalias"), []byte(alias), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *networkFixture) run(ctx context.Context, executable string, args []string, input io.Reader) ([]byte, error) {
	f.t.Helper()
	var event string
	switch {
	case executable == "/fixture/ip" && slices.Equal(args, []string{"-j", "-4", "route", "show", "table", "all"}):
		event = "routes"
	case executable == "/fixture/ip" && slices.Equal(args, []string{"link", "add", f.n.Bridge, "type", "bridge"}):
		event = "bridge-add"
	case executable == "/fixture/ip" && slices.Equal(args, []string{"link", "set", "dev", f.n.Bridge, "alias", "fbx:" + f.n.Bridge}):
		event = "bridge-alias"
	case executable == "/fixture/ip" && slices.Equal(args, []string{"link", "del", f.n.Bridge}):
		event = "bridge-delete"
	case executable == "/fixture/ip" && slices.Equal(args, []string{"addr", "replace", f.address, "dev", f.n.Bridge}):
		event = "address"
	case executable == "/fixture/ip" && slices.Equal(args, []string{"link", "set", "dev", f.n.Bridge, "up"}):
		event = "bridge-up"
	case executable == "/fixture/nft" && slices.Equal(args, []string{"list", "table", "inet", f.n.Bridge}):
		event = "table-list"
	case executable == "/fixture/nft" && slices.Equal(args, []string{"delete", "table", "inet", f.n.Bridge}):
		event = "table-delete"
	case executable == "/fixture/nft" && slices.Equal(args, []string{"-f", "-"}):
		event = "rules"
	default:
		f.t.Fatalf("unexpected command: %s %v", executable, args)
	}
	f.events = append(f.events, event)
	f.contexts = append(f.contexts, ctx)
	if event == "rules" {
		if input == nil {
			f.t.Fatal("missing nftables input")
		}
		data, err := io.ReadAll(input)
		if err != nil {
			f.t.Fatal(err)
		}
		f.rules = string(data)
	} else if input != nil {
		f.t.Fatal("unexpected command stdin")
	}
	if event == f.failAt {
		return []byte("fixture command diagnostics"), f.failure
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch event {
	case "routes":
		return []byte(f.routes), nil
	case "bridge-add":
		return nil, os.Mkdir(f.bridgeDir(), 0700)
	case "bridge-alias":
		f.setBridge("fbx:" + f.n.Bridge)
	case "bridge-delete":
		return nil, os.RemoveAll(f.bridgeDir())
	case "table-list":
		if !f.tablePresent {
			return nil, errors.New("fixture table absent")
		}
	case "table-delete":
		f.tablePresent = false
	case "rules":
		f.tablePresent = true
	}
	return nil, nil
}

func TestRoutesOverlap(t *testing.T) {
	prefix := netip.MustParsePrefix("192.168.10.0/24")
	for _, tc := range []struct {
		destination string
		overlap     bool
	}{
		{"192.168.10.0/24", true}, {"192.168.0.0/16", true}, {"192.168.10.128/25", true},
		{"192.168.9.0/24", false}, {"192.168.11.0/24", false},
		{"192.168.10.0/32", true}, {"192.168.10.128/32", true}, {"192.168.10.255/32", true},
		{"192.168.10.0", true}, {"192.168.10.128", true}, {"192.168.10.255", true},
		{"192.168.9.255", false}, {"192.168.11.0", false},
	} {
		t.Run(tc.destination, func(t *testing.T) {
			for _, index := range []int{0, 1, 2} {
				f := newNetworkFixture(t)
				routes := []map[string]string{{"dst": "198.51.100.0/24", "dev": "other"}, {"dst": "203.0.113.0/24", "dev": "other"}}
				routes = slices.Insert(routes, index, map[string]string{"dst": tc.destination, "dev": "host"})
				data, err := json.Marshal(routes)
				if err != nil {
					t.Fatal(err)
				}
				f.routes = string(data)
				err = f.operations.routesOverlap(t.Context(), prefix, "")
				if errors.Is(err, errOverlap) != tc.overlap || (err != nil) != tc.overlap {
					t.Fatalf("overlap at index %d = %v; want %t", index, err, tc.overlap)
				}
				if tc.overlap && !strings.Contains(err.Error(), tc.destination) {
					t.Fatalf("missing route diagnostics: %v", err)
				}
			}
		})
	}
}

func TestRoutesOverlapFilteringAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name, data, bridge     string
		wantError, wantOverlap bool
	}{
		{"empty", "[]", "", false, false}, {"null", "null", "", false, false},
		{"owned route", `[{"dst":"192.168.10.0/24","dev":"owned"}]`, "owned", false, false},
		{"other bridge", `[{"dst":"192.168.10.0/24","dev":"other"}]`, "owned", true, true},
		{"owned then conflict", `[{"dst":"192.168.10.0/24","dev":"owned"},{"dst":"192.168.10.1","dev":"other"}]`, "owned", true, true},
		{"default and invalid", `[{"dst":"default","dev":"host"},{"dst":"0.0.0.0/0","dev":"host"},{"dst":"invalid","dev":"host"},{"dev":"host"},{"dst":"2001:db8::/32","dev":"host"}]`, "", false, false},
		// Empty bridge exclusion currently also skips a route with no device.
		{"missing device", `[{"dst":"192.168.10.0/24"}]`, "", false, false},
		{"missing device with exclusion", `[{"dst":"192.168.10.0/24"}]`, "owned", true, true},
		{"empty JSON", "", "", true, false}, {"malformed JSON", "[", "", true, false},
		{"wrong shape", `{}`, "", true, false}, {"wrong field type", `[{"dst":42}]`, "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNetworkFixture(t)
			f.routes = tc.data
			err := f.operations.routesOverlap(t.Context(), netip.MustParsePrefix(f.n.CIDR), tc.bridge)
			if (err != nil) != tc.wantError || errors.Is(err, errOverlap) != tc.wantOverlap {
				t.Fatalf("routesOverlap = %v", err)
			}
		})
	}
	f := newNetworkFixture(t)
	f.failAt = "routes"
	if err := f.operations.routesOverlap(t.Context(), netip.MustParsePrefix(f.n.CIDR), ""); !errors.Is(err, f.failure) {
		t.Fatalf("lost route command error: %v", err)
	}
}

func TestBridgeExistenceAndOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, alias string
		valid       bool
	}{
		{"exact", "fbx:fbx0123456789ab", true}, {"whitespace", " \tfbx:fbx0123456789ab\n", true},
		{"empty", "", false}, {"other", "fbx:other", false}, {"prefix", "fbx:fbx0123456789ab-extra", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNetworkFixture(t)
			if f.operations.linkExists(f.n.Bridge) {
				t.Fatal("missing bridge exists")
			}
			f.setBridge(tc.alias)
			if !f.operations.linkExists(f.n.Bridge) {
				t.Fatal("fixture bridge missing")
			}
			if err := f.operations.ownBridge(f.n); (err == nil) != tc.valid {
				t.Fatalf("ownership = %v; valid=%t", err, tc.valid)
			}
		})
	}
	for _, state := range []string{"missing interface", "missing alias", "alias directory", "invalid root"} {
		t.Run(state, func(t *testing.T) {
			f := newNetworkFixture(t)
			switch state {
			case "missing alias":
				if err := os.Mkdir(f.bridgeDir(), 0700); err != nil {
					t.Fatal(err)
				}
			case "alias directory":
				if err := os.MkdirAll(filepath.Join(f.bridgeDir(), "ifalias"), 0700); err != nil {
					t.Fatal(err)
				}
			case "invalid root":
				f.operations.sysfsRoot = f.operations.forwardingPath
				if f.operations.linkExists(f.n.Bridge) {
					t.Fatal("stat error reported existing interface")
				}
			}
			if err := f.operations.ownBridge(f.n); err == nil {
				t.Fatal("accepted unreadable ownership")
			}
		})
	}
}

func TestEnsureBridgeSetupAndRules(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, tablePresent := range []bool{false, true} {
			t.Run(fmt.Sprintf("bridge=%t/table=%t", existing, tablePresent), func(t *testing.T) {
				f := newNetworkFixture(t)
				f.tablePresent = tablePresent
				if existing {
					f.setBridge("fbx:" + f.n.Bridge)
					f.routes = `[{"dst":"192.168.10.0/24","dev":"` + f.n.Bridge + `"}]`
				}
				if err := f.operations.ensureBridge(t.Context(), f.n); err != nil {
					t.Fatal(err)
				}
				want := []string{"routes"}
				if !existing {
					want = append(want, "bridge-add", "bridge-alias")
				}
				want = append(want, "address", "bridge-up", "table-list")
				if !tablePresent {
					want = append(want, "rules")
				}
				if !reflect.DeepEqual(f.events, want) {
					t.Fatalf("events = %v; want %v", f.events, want)
				}
				if err := f.operations.ownBridge(f.n); err != nil || !f.tablePresent {
					t.Fatalf("setup did not retain owned network: %v", err)
				}
				if !tablePresent {
					assertNetworkRules(t, f)
				} else if f.rules != "" {
					t.Fatal("replaced existing firewall table")
				}
				f.events = nil
				if err := f.operations.ensureBridge(t.Context(), f.n); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(f.events, []string{"routes", "address", "bridge-up", "table-list"}) {
					t.Fatalf("retry recreated resources: %v", f.events)
				}
			})
		}
	}
	for _, tc := range []struct{ cidr, address string }{{"10.0.0.0/8", "10.0.0.1/8"}, {"172.16.0.0/12", "172.16.0.1/12"}, {"192.168.0.0/16", "192.168.0.1/16"}, {"192.168.10.0/24", "192.168.10.1/24"}, {"192.168.255.252/30", "192.168.255.253/30"}} {
		t.Run(tc.cidr, func(t *testing.T) {
			f := newNetworkFixture(t)
			f.n.CIDR, f.address = tc.cidr, tc.address
			if err := f.operations.ensureBridge(t.Context(), f.n); err != nil {
				t.Fatal(err)
			}
			assertNetworkRules(t, f)
		})
	}
}

// assertNetworkRules checks the security-relevant clauses rather than whitespace
// or a copy of the complete production template. Host packet behavior is opt-in.
func assertNetworkRules(t *testing.T, f *networkFixture) {
	t.Helper()
	for _, clause := range []string{
		"table inet " + f.n.Bridge + " {",
		"type nat hook postrouting priority srcnat; policy accept;",
		fmt.Sprintf(`iifname "%s" ip saddr %s oifname != "%s" masquerade`, f.n.Bridge, f.n.CIDR, f.n.Bridge),
		"type filter hook forward priority -10; policy accept;",
		fmt.Sprintf(`iifname "%s" ip saddr != %s drop`, f.n.Bridge, f.n.CIDR),
		fmt.Sprintf(`iifname "%s" oifname "fbx*" oifname != "%s" drop`, f.n.Bridge, f.n.Bridge),
		fmt.Sprintf(`oifname "%s" iifname != "%s" ct state != { established, related } drop`, f.n.Bridge, f.n.Bridge),
	} {
		if !strings.Contains(f.rules, clause) {
			t.Errorf("missing firewall clause %q", clause)
		}
	}
}

func TestEnsureBridgeForwardingStates(t *testing.T) {
	for _, value := range []string{"1", " 1\n", "0", "", "2", "invalid", "missing", "directory"} {
		t.Run(value, func(t *testing.T) {
			f := newNetworkFixture(t)
			switch value {
			case "missing":
				if err := os.Remove(f.operations.forwardingPath); err != nil {
					t.Fatal(err)
				}
			case "directory":
				f.operations.forwardingPath = t.TempDir()
			default:
				if err := os.WriteFile(f.operations.forwardingPath, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := f.operations.ensureBridge(t.Context(), f.n)
			valid := value == "1" || value == " 1\n"
			if (err == nil) != valid {
				t.Fatalf("forwarding %q = %v", value, err)
			}
			if !valid && (slices.Contains(f.events, "table-list") || !f.operations.linkExists(f.n.Bridge)) {
				t.Fatalf("incorrect partial resources/events: %v", f.events)
			}
		})
	}
}

func TestEnsureBridgeFailures(t *testing.T) {
	sequence := []string{"routes", "bridge-add", "bridge-alias", "address", "bridge-up", "table-list", "rules"}
	for _, failAt := range []string{"routes", "bridge-add", "bridge-alias", "address", "bridge-up", "rules"} {
		t.Run(failAt, func(t *testing.T) {
			f := newNetworkFixture(t)
			f.failAt = failAt
			err := f.operations.ensureBridge(t.Context(), f.n)
			if !errors.Is(err, f.failure) || !strings.Contains(err.Error(), "fixture command diagnostics") {
				t.Fatalf("lost failure diagnostics: %v", err)
			}
			want := slices.Clone(sequence[:slices.Index(sequence, failAt)+1])
			if failAt == "bridge-alias" {
				want = append(want, "bridge-delete")
			}
			if !slices.Equal(f.events, want) {
				t.Fatalf("events = %v; want %v", f.events, want)
			}
			wantBridge := slices.Index(sequence, failAt) >= slices.Index(sequence, "address")
			if f.operations.linkExists(f.n.Bridge) != wantBridge || f.tablePresent {
				t.Fatal("partial resource policy changed")
			}
		})
	}
	for _, setup := range []string{"wrong owner", "unreadable alias", "overlap", "invalid routes", "missing nft", "alias cleanup failure", "table query failure"} {
		t.Run(setup, func(t *testing.T) {
			f := newNetworkFixture(t)
			switch setup {
			case "wrong owner":
				f.setBridge("unmanaged")
			case "unreadable alias":
				if err := os.Mkdir(f.bridgeDir(), 0700); err != nil {
					t.Fatal(err)
				}
			case "overlap":
				f.setBridge("fbx:" + f.n.Bridge)
				f.routes = `[{"dst":"192.168.10.0/24","dev":"other"}]`
			case "invalid routes":
				f.routes = "["
			case "missing nft":
				resolve := f.operations.commands.resolve
				calls := 0
				f.operations.commands.resolve = func(name string) (string, error) {
					if name == "nft" {
						calls++
						if calls == 2 {
							return "", f.failure
						}
					}
					return resolve(name)
				}
			case "alias cleanup failure":
				f.failAt = "bridge-alias"
				run := f.operations.commands.run
				f.operations.commands.run = func(ctx context.Context, path string, args []string, input io.Reader) ([]byte, error) {
					if slices.Equal(args, []string{"link", "del", f.n.Bridge}) {
						f.events = append(f.events, "bridge-delete")
						return nil, errors.New("fixture cleanup failure")
					}
					return run(ctx, path, args, input)
				}
			case "table query failure":
				f.failAt = "table-list"
			}
			err := f.operations.ensureBridge(t.Context(), f.n)
			if setup == "table query failure" {
				if err != nil || !f.tablePresent {
					t.Fatalf("lookup error no longer triggers installation: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("setup unexpectedly succeeded")
			}
			switch setup {
			case "wrong owner", "unreadable alias":
				if len(f.events) != 0 {
					t.Fatalf("touched unmanaged resources: %v", f.events)
				}
			case "overlap", "invalid routes":
				if !slices.Equal(f.events, []string{"routes"}) {
					t.Fatalf("continued after route rejection: %v", f.events)
				}
			case "missing nft":
				if !errors.Is(err, f.failure) || slices.Contains(f.events, "rules") {
					t.Fatalf("lookup failure lost: %v, %v", err, f.events)
				}
			case "alias cleanup failure":
				if !errors.Is(err, f.failure) || strings.Contains(err.Error(), "fixture cleanup failure") || !f.operations.linkExists(f.n.Bridge) {
					t.Fatalf("alias cleanup policy changed: %v", err)
				}
			}
		})
	}
}

func TestRemoveNetworkStatesAndFailures(t *testing.T) {
	for _, bridge := range []bool{false, true} {
		for _, table := range []bool{false, true} {
			t.Run(fmt.Sprintf("bridge=%t/table=%t", bridge, table), func(t *testing.T) {
				f := newNetworkFixture(t)
				f.tablePresent = table
				if bridge {
					f.setBridge("fbx:" + f.n.Bridge)
				}
				if err := f.operations.removeNetwork(f.n); err != nil {
					t.Fatal(err)
				}
				var want []string
				if bridge {
					want = append(want, "bridge-delete")
				}
				want = append(want, "table-list")
				if table {
					want = append(want, "table-delete")
				}
				if !slices.Equal(f.events, want) || f.tablePresent || f.operations.linkExists(f.n.Bridge) {
					t.Fatalf("removal = %v; want %v", f.events, want)
				}
				f.events = nil
				if err := f.operations.removeNetwork(f.n); err != nil || !slices.Equal(f.events, []string{"table-list"}) {
					t.Fatalf("repeat removal = %v, %v", err, f.events)
				}
			})
		}
	}
	for _, failAt := range []string{"wrong owner", "unreadable alias", "bridge-delete", "table-list", "table-delete"} {
		t.Run(failAt, func(t *testing.T) {
			f := newNetworkFixture(t)
			f.tablePresent = true
			f.setBridge("fbx:" + f.n.Bridge)
			f.failAt = failAt
			if failAt == "wrong owner" {
				f.setBridge("other")
			}
			if failAt == "unreadable alias" {
				if err := os.Remove(filepath.Join(f.bridgeDir(), "ifalias")); err != nil {
					t.Fatal(err)
				}
			}
			err := f.operations.removeNetwork(f.n)
			if failAt == "table-list" {
				if err != nil || !f.tablePresent {
					t.Fatalf("query failure policy changed: %v", err)
				}
			} else if err == nil {
				t.Fatal("removal unexpectedly succeeded")
			}
			want := []string{"bridge-delete", "table-list", "table-delete"}
			switch failAt {
			case "wrong owner", "unreadable alias":
				want = nil
			case "bridge-delete":
				want = want[:1]
			case "table-list":
				want = want[:2]
			}
			if !slices.Equal(f.events, want) || !f.tablePresent {
				t.Fatalf("incorrect partial cleanup: %v", f.events)
			}
			if failAt == "bridge-delete" || failAt == "table-delete" {
				if !errors.Is(err, f.failure) {
					t.Fatalf("lost cleanup failure: %v", err)
				}
			}
			if (failAt == "wrong owner" || failAt == "unreadable alias" || failAt == "bridge-delete") != f.operations.linkExists(f.n.Bridge) {
				t.Fatal("bridge retention policy changed")
			}
			if failAt == "wrong owner" || failAt == "unreadable alias" {
				f.setBridge("fbx:" + f.n.Bridge)
			}
			f.failAt = ""
			if err := f.operations.removeNetwork(f.n); err != nil || f.tablePresent || f.operations.linkExists(f.n.Bridge) {
				t.Fatalf("retry did not complete cleanup: %v", err)
			}
		})
	}
}

func TestEnsureBridgeCancellation(t *testing.T) {
	for _, stage := range []string{"before setup", "routes", "bridge-up", "rules"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newNetworkFixture(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if stage == "before setup" {
					cancel()
				}
				run := f.operations.commands.run
				f.operations.commands.run = func(got context.Context, path string, args []string, input io.Reader) ([]byte, error) {
					before := len(f.events)
					output, err := run(got, path, args, input)
					if len(f.events) > before && f.events[len(f.events)-1] == stage {
						time.Sleep(75 * time.Millisecond)
						cancel()
						return nil, got.Err()
					}
					return output, err
				}
				started := time.Now()
				err := f.operations.ensureBridge(ctx, f.n)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation = %v", err)
				}
				wantElapsed := 75 * time.Millisecond
				if stage == "before setup" {
					wantElapsed = 0
				}
				if time.Since(started) != wantElapsed {
					t.Fatal("cancellation timing changed")
				}
				wantLast := stage
				if stage == "before setup" {
					wantLast = "routes"
				}
				if f.events[len(f.events)-1] != wantLast {
					t.Fatalf("commands continued after cancellation: %v", f.events)
				}
			})
		})
	}
}

func TestNetworkOperationDeadlines(t *testing.T) {
	for _, removal := range []bool{false, true} {
		t.Run(fmt.Sprintf("removal=%t", removal), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newNetworkFixture(t)
				budget := 5 * time.Second
				if removal {
					budget = 10 * time.Second
					f.tablePresent = true
				}
				var operationContext context.Context
				f.operations.commands.run = func(ctx context.Context, path string, args []string, input io.Reader) ([]byte, error) {
					operationContext = ctx
					deadline, ok := ctx.Deadline()
					if !ok || time.Until(deadline) != budget {
						t.Fatalf("budget = %v; want %v", time.Until(deadline), budget)
					}
					time.Sleep(budget - time.Nanosecond)
					if ctx.Err() != nil {
						t.Fatal("context expired before deadline")
					}
					<-ctx.Done()
					if ctx.Err() != context.DeadlineExceeded {
						t.Fatalf("deadline error: %v", ctx.Err())
					}
					return nil, ctx.Err()
				}
				start := time.Now()
				if removal {
					// A failed table lookup is currently ignored, even on timeout.
					if err := f.operations.removeNetwork(f.n); err != nil {
						t.Fatal(err)
					}
				} else {
					s := registrationServer(t)
					s.registeringNetworks.routesOverlap = f.operations.routesOverlap
					if _, err := s.createNetwork(1000, "dev", f.n.CIDR); !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("registration deadline = %v", err)
					}
				}
				if time.Since(start) != budget || operationContext == nil || operationContext.Err() != context.DeadlineExceeded {
					t.Fatal("deadline boundary changed")
				}
			})
		})
	}
	for _, budget := range []time.Duration{0, time.Second, 5 * time.Second} {
		t.Run(fmt.Sprintf("caller=%v", budget), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newNetworkFixture(t)
				ctx, cancel := context.WithTimeout(t.Context(), budget)
				defer cancel()
				f.operations.commands.run = func(got context.Context, _ string, _ []string, _ io.Reader) ([]byte, error) {
					if got != ctx {
						t.Fatal("bridge setup replaced caller context")
					}
					if budget > 0 {
						time.Sleep(budget - time.Nanosecond)
						if got.Err() != nil {
							t.Fatal("caller context expired early")
						}
					}
					<-got.Done()
					return nil, got.Err()
				}
				start := time.Now()
				if err := f.operations.ensureBridge(ctx, f.n); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != budget {
					t.Fatalf("caller deadline = %v at %v", err, time.Since(start))
				}
			})
		})
	}
	// Successful registration and removal cancel their operation contexts on return.
	f := newNetworkFixture(t)
	s := registrationServer(t)
	s.registeringNetworks.routesOverlap = f.operations.routesOverlap
	s.registeringNetworks.newID = func() (string, error) { return "0123456789ab", nil }
	s.registeringNetworks.save = func() error { return nil }
	if _, err := s.createNetwork(1000, "dev", f.n.CIDR); err != nil {
		t.Fatal(err)
	}
	if f.contexts[0].Err() != context.Canceled {
		t.Fatal("registration leaked context")
	}
	f.tablePresent = true
	if err := f.operations.removeNetwork(f.n); err != nil {
		t.Fatal(err)
	}
	for _, ctx := range f.contexts {
		if ctx.Err() != context.Canceled {
			t.Fatal("removal leaked context")
		}
	}
}
