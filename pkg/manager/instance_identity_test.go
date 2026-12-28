package manager

import (
	"errors"
	"os"
	"testing"
)

func TestLifecycleRequestsRejectReplacementInstance(t *testing.T) {
	v := Instance{UID: 1000, Name: "dev", ID: "current"}
	s := &server{state: state{VMs: map[string]Instance{ownKey(v.UID, v.Name): v}}}
	for _, action := range []string{"vm-start", "vm-stop", "vm-delete", "vm-get"} {
		if _, err := s.dispatch(t.Context(), v.UID, Request{Action: action, Name: v.Name, ID: "previous"}); err == nil {
			t.Fatal("stale request accepted")
		}
	}
	if _, err := s.dispatch(t.Context(), v.UID, Request{Action: "vm-get", Name: v.Name, ID: v.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.dispatch(t.Context(), 1001, Request{Action: "vm-get", Name: v.Name, ID: v.ID}); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("instance ID bypassed peer ownership")
	}
	if _, err := s.dispatch(t.Context(), v.UID, Request{Action: "vm-host-key", Name: v.Name}); err == nil {
		t.Fatal("obsolete key API retained")
	}
}
