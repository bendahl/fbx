package sshclient

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func hostRecord(t *testing.T, id, ip string) HostRecord {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return HostRecord{ID: id, Name: "dev-" + id, IP: ip, PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))}
}

func hostFile(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), ".ssh", "known_hosts")
}

func TestHostRegistrationAndExactRemoval(t *testing.T) {
	path := hostFile(t)
	a := hostRecord(t, "a", "192.0.2.2")
	b := hostRecord(t, "b", "192.0.2.3")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	manual := "# personal records\n\n" + knownhosts.HashHostname("other.example") + " " + b.PublicKey + " manual\n" + a.IP + " " + a.PublicKey + " manually-trusted\n"
	if err := os.WriteFile(path, []byte(manual), 0644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := EnsureHost(t.Context(), path, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsureHost(t.Context(), path, b); err != nil {
		t.Fatal(err)
	}
	if err := CheckHost(path, a); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Count(string(data), "fbx:a") != 1 || !bytes.HasPrefix(data, []byte(manual)) {
		t.Fatal("registration lost records or duplicated identity")
	}
	callback, err := knownhosts.New(path)
	if err != nil {
		t.Fatal(err)
	}
	key, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(a.PublicKey))
	for _, host := range []string{a.IP, "fbx-a"} {
		if err := callback(net.JoinHostPort(host, "22"), &net.TCPAddr{IP: net.ParseIP(a.IP), Port: 22}, key); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := RemoveHost(t.Context(), path, a); err != nil {
			t.Fatal(err)
		}
	}
	data, _ = os.ReadFile(path)
	if string(data) != manual+b.line()+"\n" {
		t.Fatal("deletion changed an unowned record")
	}
	if err := CheckHost(path, a); err == nil {
		t.Fatal("unregistered host accepted for provisioning")
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0644 {
		t.Fatal("existing permissions changed")
	}
}

func TestHostConflictsAreNeverOverwritten(t *testing.T) {
	for _, kind := range []string{"plain", "hashed", "wildcard", "alias", "revoked", "authority", "expected-and-conflicting", "modified", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			path := hostFile(t)
			a := hostRecord(t, "a", "192.0.2.2")
			b := hostRecord(t, "b", "192.0.2.3")
			host := a.IP
			prefix := ""
			key := b.PublicKey
			switch kind {
			case "hashed":
				host = knownhosts.HashHostname(a.IP)
			case "wildcard":
				host = "192.0.2.*"
			case "alias":
				host = "fbx-a"
			case "revoked":
				prefix = "@revoked "
				key = a.PublicKey
			case "authority":
				prefix = "@cert-authority "
			}
			original := prefix + host + " " + key + " manual\n"
			if kind == "expected-and-conflicting" {
				original = a.line() + "\n" + original
			}
			if kind == "modified" {
				original = a.IP + " " + b.PublicKey + " fbx:a\n"
			}
			if kind == "invalid" {
				original = "broken-entry\n"
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			if err := EnsureHost(t.Context(), path, a); err == nil {
				t.Fatal("conflicting trust accepted")
			}
			data, _ := os.ReadFile(path)
			if string(data) != original {
				t.Fatal("conflicting trust was changed")
			}
			if kind == "modified" {
				if err := RemoveHost(t.Context(), path, a); err == nil {
					t.Fatal("modified managed record removed")
				}
			}
		})
	}
}

func TestKnownHostsPathUsesExplicitUserHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path, err := KnownHostsPath()
	if err != nil || path != filepath.Join(home, ".ssh", "known_hosts") {
		t.Fatal("wrong known_hosts path")
	}
	t.Setenv("HOME", "")
	if _, err := KnownHostsPath(); err == nil {
		t.Fatal("missing user home accepted")
	}
}

func TestLateDeletionDoesNotRemoveReplacement(t *testing.T) {
	path := hostFile(t)
	a := hostRecord(t, "old", "192.0.2.2")
	b := hostRecord(t, "new", "192.0.2.2")
	if err := EnsureHost(t.Context(), path, a); err != nil {
		t.Fatal(err)
	}
	if err := RemoveHost(t.Context(), path, a); err != nil {
		t.Fatal(err)
	}
	if err := EnsureHost(t.Context(), path, b); err != nil {
		t.Fatal(err)
	}
	if err := RemoveHost(t.Context(), path, a); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != b.line()+"\n" {
		t.Fatal("replacement trust removed")
	}
}

func TestProvisioningTrustCheckNeedsNoWriteAccess(t *testing.T) {
	path := hostFile(t)
	a := hostRecord(t, "a", "192.0.2.2")
	b := hostRecord(t, "b", "192.0.2.3")
	if err := EnsureHost(t.Context(), path, a); err != nil {
		t.Fatal(err)
	}
	if err := EnsureHost(t.Context(), path, b); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(path), 0700)
	if err := CheckHost(path, a); err != nil {
		t.Fatal("read-only trust check required write access")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatal("trust check created temporary files")
	}
}

func TestConcurrentHostRegistration(t *testing.T) {
	path := hostFile(t)
	records := []HostRecord{hostRecord(t, "a", "192.0.2.2"), hostRecord(t, "b", "192.0.2.3")}
	var wg sync.WaitGroup
	for _, r := range records {
		wg.Go(func() {
			if err := EnsureHost(t.Context(), path, r); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	data, _ := os.ReadFile(path)
	for _, r := range records {
		if !bytes.Contains(data, []byte(r.line())) {
			t.Fatal("concurrent update lost")
		}
	}
}

func TestHostRegistrationRejectsUnsafePathsAndRecords(t *testing.T) {
	a := hostRecord(t, "a", "192.0.2.2")
	for _, kind := range []string{"symlink", "hardlink", "directory", "writable", "lock-symlink", "ssh-symlink"} {
		t.Run(kind, func(t *testing.T) {
			path := hostFile(t)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symlink":
				os.Symlink(target, path)
			case "hardlink":
				os.Link(target, path)
			case "directory":
				os.Mkdir(path, 0700)
			case "writable":
				os.WriteFile(path, nil, 0600)
				os.Chmod(path, 0666)
			case "lock-symlink":
				os.Symlink(target, filepath.Join(filepath.Dir(path), ".fbx-known-hosts.lock"))
			case "ssh-symlink":
				os.Remove(filepath.Dir(path))
				os.Symlink(filepath.Dir(target), filepath.Dir(path))
			}
			if err := EnsureHost(t.Context(), path, a); err == nil {
				t.Fatal("unsafe path accepted")
			}
			data, _ := os.ReadFile(target)
			if string(data) != "untouched" {
				t.Fatal("unrelated target changed")
			}
		})
	}
	for _, mutate := range []func(*HostRecord){func(r *HostRecord) { r.ID = "../x" }, func(r *HostRecord) { r.Name = "" }, func(r *HostRecord) { r.IP = "bad" }, func(r *HostRecord) { r.PublicKey = "bad" }, func(r *HostRecord) { r.PublicKey += "\n" }} {
		r := a
		mutate(&r)
		if err := EnsureHost(t.Context(), hostFile(t), r); err == nil {
			t.Fatal("invalid record accepted")
		}
	}
	path := hostFile(t)
	if err := RemoveHost(t.Context(), path, a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("absent cleanup created SSH directory")
	}
}
