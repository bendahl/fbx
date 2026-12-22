package manager

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"testing"
)

func TestFreeIdentityRange(t *testing.T) {
	for _, tc := range []struct {
		name, available string
		visited         int
	}{
		{name: "first identity", available: "60000", visited: 1},
		{name: "second identity", available: "60001", visited: 2},
		{name: "penultimate identity", available: "64998", visited: 4999},
		{name: "last identity", available: "64999", visited: 5000},
		{name: "exhausted", visited: 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			visited := make(map[string]bool)
			record := func(id string) {
				n, err := strconv.Atoi(id)
				if err != nil || n < 60000 || n > 64999 {
					t.Fatalf("lookup outside reserved identity range: %q", id)
				}
				visited[id] = true
			}
			s := server{identities: identityLookups{
				user: func(id string) (*user.User, error) {
					record(id)
					if id == tc.available {
						return absentIdentityUser(id)
					}
					return &user.User{Uid: id}, nil
				},
				group: func(id string) (*user.Group, error) {
					record(id)
					return nil, user.UnknownGroupIdError(id)
				},
			}}
			got, err := s.freeIdentity()
			if tc.available == "" {
				if err == nil || err.Error() != "no available jail UID/GID" {
					t.Fatalf("error = %v; want exhausted identity range", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tc.available {
				t.Fatalf("identity = %q; want %q", got, tc.available)
			}
			if len(visited) != tc.visited {
				t.Fatalf("visited %d identities; want %d", len(visited), tc.visited)
			}
			for i := 0; i < tc.visited; i++ {
				if id := strconv.Itoa(60000 + i); !visited[id] {
					t.Fatalf("skipped candidate %s before the first available identity", id)
				}
			}
		})
	}
}

func TestFreeIdentityAccountAvailability(t *testing.T) {
	unknownUser := user.UnknownUserIdError(60000)
	unknownGroup := user.UnknownGroupIdError("60000")
	lookupFailure := errors.New("fixture account lookup failure")
	for _, tc := range []struct {
		name              string
		userErr, groupErr error
		want              string
	}{
		{name: "both absent", userErr: unknownUser, groupErr: unknownGroup, want: "60000"},
		{name: "wrapped absence", userErr: fmt.Errorf("user lookup: %w", unknownUser), groupErr: fmt.Errorf("group lookup: %w", unknownGroup), want: "60000"},
		{name: "existing user", groupErr: unknownGroup, want: "60001"},
		{name: "existing group", userErr: unknownUser, want: "60001"},
		{name: "existing user and group", want: "60001"},
		{name: "user lookup failure", userErr: lookupFailure, groupErr: unknownGroup, want: "60001"},
		{name: "group lookup failure", userErr: unknownUser, groupErr: lookupFailure, want: "60001"},
		{name: "both lookups fail", userErr: lookupFailure, groupErr: lookupFailure, want: "60001"},
		{name: "generic missing user", userErr: os.ErrNotExist, groupErr: unknownGroup, want: "60001"},
		{name: "generic missing group", userErr: unknownUser, groupErr: os.ErrNotExist, want: "60001"},
		{name: "wrong user error type", userErr: unknownGroup, groupErr: unknownGroup, want: "60001"},
		{name: "wrong group error type", userErr: unknownUser, groupErr: unknownUser, want: "60001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := server{identities: identityLookups{
				user: func(id string) (*user.User, error) {
					if id == "60000" {
						return &user.User{Uid: id}, tc.userErr
					}
					if id != "60001" {
						t.Fatalf("unexpected user lookup: %s", id)
					}
					return absentIdentityUser(id)
				},
				group: func(id string) (*user.Group, error) {
					if id == "60000" {
						return &user.Group{Gid: id}, tc.groupErr
					}
					if id != "60001" {
						t.Fatalf("unexpected group lookup: %s", id)
					}
					return nil, user.UnknownGroupIdError(id)
				},
			}}
			got, err := s.freeIdentity()
			if err != nil || got != tc.want {
				t.Fatalf("identity = %q, error = %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestFreeIdentitySkipsTrackedProcesses(t *testing.T) {
	exited := make(chan struct{})
	close(exited)
	for _, tc := range []struct {
		name    string
		entries map[string]*process
		want    string
	}{
		{name: "running", entries: map[string]*process{"first": {identity: "60000", done: make(chan struct{})}}, want: "60001"},
		{name: "exited but tracked", entries: map[string]*process{"first": {identity: "60000", done: exited}}, want: "60001"},
		{name: "nil completion channel", entries: map[string]*process{"first": {identity: "60000"}}, want: "60001"},
		{name: "multiple tracked", entries: map[string]*process{"first": {identity: "60000"}, "second": {identity: "60001"}}, want: "60002"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			users, groups := 0, 0
			s := server{running: tc.entries, identities: identityLookups{
				user: func(id string) (*user.User, error) {
					users++
					if id != tc.want {
						t.Fatalf("user lookup for tracked or unexpected identity: %s", id)
					}
					return absentIdentityUser(id)
				},
				group: func(id string) (*user.Group, error) {
					groups++
					if id != tc.want {
						t.Fatalf("group lookup for tracked or unexpected identity: %s", id)
					}
					return nil, user.UnknownGroupIdError(id)
				},
			}}
			got, err := s.freeIdentity()
			if err != nil || got != tc.want {
				t.Fatalf("identity = %q, error = %v; want %q", got, err, tc.want)
			}
			if users != 1 || groups != 1 {
				t.Fatalf("user/group lookups = %d/%d; want one of each for the available identity", users, groups)
			}
		})
	}
}

func TestFreeIdentityAllTracked(t *testing.T) {
	entries := make(map[string]*process)
	for i := 60000; i <= 64999; i++ {
		id := strconv.Itoa(i)
		entries[id] = &process{identity: id}
	}
	for _, name := range []string{"default lookups", "injected lookups"} {
		t.Run(name, func(t *testing.T) {
			// With every identity already tracked, even default lookups can be
			// exercised without querying the host's user or group database.
			s := server{running: entries}
			if name == "injected lookups" {
				s.identities = identityLookups{
					user: func(id string) (*user.User, error) {
						t.Fatalf("user lookup despite all identities being tracked: %s", id)
						return nil, nil
					},
					group: func(id string) (*user.Group, error) {
						t.Fatalf("group lookup despite all identities being tracked: %s", id)
						return nil, nil
					},
				}
			}
			got, err := s.freeIdentity()
			if got != "" || err == nil || err.Error() != "no available jail UID/GID" {
				t.Fatalf("identity = %q, error = %v; want exhausted identity range", got, err)
			}
		})
	}
}

// absentIdentityUser supplies os/user's typed absence for a numeric fixture UID
// without consulting the host account database.
func absentIdentityUser(id string) (*user.User, error) {
	n, err := strconv.Atoi(id)
	if err != nil {
		return nil, err
	}
	return nil, user.UnknownUserIdError(n)
}
