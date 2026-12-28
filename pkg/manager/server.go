package manager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"fbx/pkg/config"
	"fbx/pkg/localstate"
)

const statePath = "/var/lib/fbx/state.json"

type state struct {
	VMs      map[string]Instance
	Networks map[string]Subnet
}
type server struct {
	sync.Mutex
	state
	running             map[string]*process
	identities          identityLookups
	stopping            stopOperations
	starting            startOperations
	registeringNetworks networkRegistration
}
type peerKey struct{}

func Serve(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("fbx service requires root")
	}
	s := &server{state: state{map[string]Instance{}, map[string]Subnet{}}, running: map[string]*process{}}
	if b, err := os.ReadFile(statePath); err == nil {
		if err := json.Unmarshal(b, &s.state); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(Socket), 0750); err != nil {
		return err
	}
	if err := os.Remove(Socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: Socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(Socket, 0660); err != nil {
		return err
	}
	h := &http.Server{Handler: http.HandlerFunc(s.handle), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		raw, err := c.(*net.UnixConn).SyscallConn()
		if err != nil {
			return ctx
		}
		var cred *syscall.Ucred
		if err = raw.Control(func(fd uintptr) { cred, _ = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED) }); err == nil && cred != nil {
			return context.WithValue(ctx, peerKey{}, int(cred.Uid))
		}
		return ctx
	}}
	go func() { <-ctx.Done(); h.Close() }()
	err = h.Serve(listener)
	s.Lock()
	defer s.Unlock()
	for key := range s.running {
		_ = s.stop(key)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	uid, ok := r.Context().Value(peerKey{}).(int)
	if !ok || uid == 0 || r.Method != "POST" || r.URL.Path != "/manage" {
		http.Error(w, "regular local user required", http.StatusForbidden)
		return
	}
	var input Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	s.Lock()
	out, err := s.dispatch(r.Context(), uid, input)
	s.Unlock()
	if err != nil {
		out.Error = err.Error()
		out.Missing = errors.Is(err, os.ErrNotExist)
	}
	_ = json.NewEncoder(w).Encode(out)
}
func ownKey(uid int, name string) string { return strconv.Itoa(uid) + ":" + name }
func (s *server) save() error {
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(statePath), ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), statePath); err != nil {
		return err
	}
	return localstate.SyncDir(filepath.Dir(statePath))
}
func (s *server) dispatch(ctx context.Context, uid int, r Request) (Response, error) {
	var out Response
	key := ownKey(uid, r.Name)
	if r.Name != "" && !config.Name(r.Name) {
		return out, errors.New("invalid name")
	}
	if r.ID != "" {
		if v, ok := s.VMs[key]; ok && v.ID != r.ID {
			return out, errors.New("VM identity changed; retry with the current reservation")
		}
	}
	switch r.Action {
	case "network-list":
		for _, n := range s.Networks {
			if n.UID == uid {
				out.Networks = append(out.Networks, n)
			}
		}
		sort.Slice(out.Networks, func(i, j int) bool { return out.Networks[i].Name < out.Networks[j].Name })
	case "network-create":
		_, err := s.createNetwork(uid, r.Name, r.CIDR)
		return out, err
	case "network-delete":
		if _, ok := s.Networks[key]; !r.All && !ok {
			return out, os.ErrNotExist
		}
		var result error
		for k, n := range s.Networks {
			if n.UID != uid || (!r.All && k != key) {
				continue
			}
			busy := false
			for _, v := range s.VMs {
				if v.UID == uid && v.Spec.Network == n.Name {
					busy = true
					break
				}
			}
			if busy {
				result = errors.Join(result, fmt.Errorf("network %s is referenced by a VM", n.Name))
				continue
			}
			if err := removeNetwork(n); err != nil {
				result = errors.Join(result, err)
				continue
			}
			delete(s.Networks, k)
			if err := s.save(); err != nil {
				s.Networks[k] = n
				return out, errors.Join(result, err)
			}
		}
		return out, result
	case "vm-list", "vm-get":
		for k, v := range s.VMs {
			if v.UID == uid && (r.Action == "vm-list" || k == key) {
				v.Running = s.isRunning(k)
				out.VMs = append(out.VMs, v)
			}
		}
		sort.Slice(out.VMs, func(i, j int) bool { return out.VMs[i].Name < out.VMs[j].Name })
		if r.Action == "vm-get" {
			if len(out.VMs) == 0 {
				return out, os.ErrNotExist
			}
			out.VM = out.VMs[0]
		}
	case "vm-reserve":
		v, err := s.reserve(uid, r.Name, r.Spec)
		out.VM = v
		return out, err
	case "vm-start":
		if v, ok := s.VMs[key]; ok {
			return out, s.start(ctx, key, v)
		}
		return out, os.ErrNotExist
	case "vm-stop", "vm-delete":
		if _, ok := s.VMs[key]; !r.All && !ok {
			return out, os.ErrNotExist
		}
		var result error
		for k, v := range s.VMs {
			if v.UID != uid || (!r.All && k != key) {
				continue
			}
			if err := s.stop(k); err != nil {
				result = errors.Join(result, err)
				continue
			}
			if r.Action == "vm-delete" {
				// The CLI deletes its own files after the manager releases the VM.
				delete(s.VMs, k)
				if err := s.save(); err != nil {
					s.VMs[k] = v
					return out, err
				}
				out.VMs = append(out.VMs, v)
			}
		}
		return out, result
	default:
		return out, errors.New("unknown manager action")
	}
	return out, nil
}
func token() (string, error) {
	var b [6]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func (s *server) reserve(uid int, name string, v config.VM) (Instance, error) {
	key := ownKey(uid, name)
	if old, ok := s.VMs[key]; ok {
		return old, nil
	}
	if !config.Name(name) {
		return Instance{}, errors.New("VM name required")
	}
	v.Defaults()
	if err := v.Validate(); err != nil {
		return Instance{}, err
	}
	n, ok := s.Networks[ownKey(uid, v.Network)]
	if !ok && v.Network == "default" {
		var err error
		for i := 0; i < 256; i++ {
			n, err = s.createNetwork(uid, "default", fmt.Sprintf("172.29.%d.0/24", i))
			if err == nil {
				break
			}
			if !errors.Is(err, errOverlap) {
				return Instance{}, err
			}
		}
		if err != nil {
			return Instance{}, err
		}
	} else if !ok {
		return Instance{}, errors.New("unknown network")
	}
	ip, err := s.allocate(n, v.IP)
	if err != nil {
		return Instance{}, err
	}
	id, err := token()
	if err != nil {
		return Instance{}, err
	}
	mac := fmt.Sprintf("02:%s:%s:%s:%s:%s", id[:2], id[2:4], id[4:6], id[6:8], id[8:10])
	v.IP = ip
	instance := Instance{Name: name, ID: id, IP: ip, CIDR: n.CIDR, MAC: mac, UID: uid, Spec: v}
	s.VMs[key] = instance
	if err := s.save(); err != nil {
		delete(s.VMs, key)
		return Instance{}, err
	}
	return instance, nil
}
