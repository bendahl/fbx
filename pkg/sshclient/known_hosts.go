package sshclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"fbx/pkg/localstate"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type HostRecord struct{ ID, Name, IP, PublicKey string }

var hostLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

func (r HostRecord) Validate() error {
	if !hostLabel.MatchString(r.ID) || !hostLabel.MatchString(r.Name) {
		return errors.New("invalid host record identity")
	}
	if ip, err := netip.ParseAddr(r.IP); err != nil || !ip.Is4() {
		return errors.New("invalid host record address")
	}
	k, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(r.PublicKey))
	if err != nil || k == nil || k.Type() != ssh.KeyAlgoED25519 || comment != "" || len(options) > 0 || len(rest) != 0 || strings.ContainsAny(r.PublicKey, "\r\n") {
		return errors.New("invalid host record public key")
	}
	return nil
}

func KnownHostsPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".ssh", "known_hosts"), err
}

func (r HostRecord) line() string { return r.IP + ",fbx-" + r.ID + " " + r.PublicKey + " fbx:" + r.ID }

// EnsureHost registers only the expected local key. It never replaces conflicting
// trust, even if another matching key already exists for the address.
func EnsureHost(ctx context.Context, path string, r HostRecord) error {
	return editHost(ctx, path, r, false)
}

func RemoveHost(ctx context.Context, path string, r HostRecord) error {
	return editHost(ctx, path, r, true)
}

// CheckHost validates the saved registration without enrolling or changing trust.
func CheckHost(path string, r HostRecord) error {
	if err := r.Validate(); err != nil {
		return err
	}
	data, err := localstate.Read(path)
	if err != nil {
		return fmt.Errorf("read known_hosts (retry vm create or vm start to repair registration): %w", err)
	}
	found := false
	for _, line := range bytes.Split(data, []byte("\n")) {
		if strings.TrimSpace(string(line)) == r.line() {
			found = true
		}
	}
	if !found {
		return errors.New("managed host registration is missing or changed; retry vm create or vm start, resolving conflicts explicitly")
	}
	return checkHost(path, data, r)
}

func editHost(ctx context.Context, path string, r HostRecord, remove bool) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if remove {
		if _, err := os.Lstat(filepath.Dir(path)); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	st, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe SSH directory")
	}
	unlock, err := localstate.Lock(ctx, filepath.Join(filepath.Dir(path), ".fbx-known-hosts.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	old, err := localstate.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		old = nil
	} else if err != nil {
		return err
	}
	var updated []byte
	found := false
	for _, line := range bytes.SplitAfter(old, []byte("\n")) {
		text := strings.TrimSpace(string(line))
		fields := strings.Fields(text)
		owned := len(fields) == 4 && fields[3] == "fbx:"+r.ID
		if owned && text == r.line() {
			found = true
			if remove {
				continue
			}
		} else if owned {
			return fmt.Errorf("FBX known_hosts record %s was modified; resolve it explicitly", r.ID)
		}
		updated = append(updated, line...)
	}
	if !remove {
		if err := checkHost(path, old, r); err != nil {
			return err
		}
		if !found {
			if len(updated) > 0 && updated[len(updated)-1] != '\n' {
				updated = append(updated, '\n')
			}
			updated = append(updated, []byte(r.line()+"\n")...)
		}
	}
	if bytes.Equal(old, updated) {
		return nil
	}
	// Other SSH tools do not honor FBX's lock. Detect intervening edits before
	// publishing rather than knowingly replacing another writer's changes.
	current, err := localstate.Read(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !bytes.Equal(old, current) {
		return errors.New("known_hosts changed concurrently; retry")
	}
	return localstate.Write(path, updated)
}

// unmatchedKey asks the knownhosts matcher for every matching record, avoiding
// its early success on the first expected key. It is never used in a connection.
type unmatchedKey struct{ ssh.PublicKey }

func (unmatchedKey) Marshal() []byte { return nil }

func checkHost(path string, data []byte, r HostRecord) error {
	if len(data) == 0 {
		return nil
	}
	callback, err := knownhosts.New(path)
	if err != nil {
		return err
	}
	expected, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(r.PublicKey))
	lines := bytes.Split(data, []byte("\n"))
	remote := &net.TCPAddr{IP: net.ParseIP(r.IP), Port: 22}
	for _, host := range []string{r.IP, "fbx-" + r.ID} {
		address := net.JoinHostPort(host, "22")
		var revoked *knownhosts.RevokedError
		if err := callback(address, remote, expected); errors.As(err, &revoked) {
			return fmt.Errorf("revoked known_hosts key for %s; resolve it explicitly", host)
		}
		err := callback(address, remote, unmatchedKey{expected})
		var mismatch *knownhosts.KeyError
		if !errors.As(err, &mismatch) {
			return fmt.Errorf("check known_hosts for %s: %w", host, err)
		}
		for _, known := range mismatch.Want {
			if known.Line < 1 || known.Line > len(lines) {
				return errors.New("known_hosts changed concurrently; retry")
			}
			marked := bytes.HasPrefix(bytes.TrimSpace(lines[known.Line-1]), []byte("@"))
			if marked || !bytes.Equal(known.Key.Marshal(), expected.Marshal()) {
				return fmt.Errorf("conflicting known_hosts entry for %s at line %d; resolve it explicitly", host, known.Line)
			}
		}
	}
	return nil
}
