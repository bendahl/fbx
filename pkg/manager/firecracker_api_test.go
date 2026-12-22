package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestFirecrackerAPIOverUnixSocket(t *testing.T) {
	type request struct {
		method, path, contentType string
		body                      map[string]string
		err                       error
	}
	received := make(chan request, 1)
	socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
		got := request{method: r.Method, path: r.URL.Path, contentType: r.Header.Get("Content-Type")}
		got.err = json.NewDecoder(r.Body).Decode(&got.body)
		select {
		case received <- got:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := api(firecrackerAPIContext(t), socket, http.MethodPut, "/actions", map[string]string{"action_type": "InstanceStart"}); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("received %d requests; want exactly one", got)
	}
	select {
	case got := <-received:
		if got.method != http.MethodPut || got.path != "/actions" || got.contentType != "application/json" {
			t.Errorf("request method/path/content type = %q, %q, %q", got.method, got.path, got.contentType)
		}
		if got.err != nil || len(got.body) != 1 || got.body["action_type"] != "InstanceStart" {
			t.Errorf("request body = %v, decode error = %v; want InstanceStart action", got.body, got.err)
		}
	default:
		t.Fatal("API returned success without delivering the request")
	}
}

func TestFirecrackerAPIResponseStatuses(t *testing.T) {
	for _, tc := range []struct {
		status  int
		wantErr bool
	}{
		{status: 101, wantErr: true},
		{status: 200},
		{status: 201},
		{status: 204},
		{status: 298},
		{status: 299},
		{status: 300, wantErr: true},
		{status: 400, wantErr: true},
		{status: 500, wantErr: true},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Connection", "close")
				w.WriteHeader(tc.status)
				if tc.status >= 300 {
					_, _ = io.WriteString(w, "fixture response")
				}
			})
			err := api(firecrackerAPIContext(t), socket, http.MethodPut, "/actions", nil)
			if !tc.wantErr {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				want := fmt.Sprintf("Firecracker /actions: HTTP %d: ", tc.status)
				if tc.status >= 300 {
					want += "fixture response"
				}
				if err == nil || err.Error() != want {
					t.Fatalf("error = %v; want %q", err, want)
				}
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("received %d requests; want exactly one", got)
			}
		})
	}
}

func TestFirecrackerAPIDiagnosticBodyBounds(t *testing.T) {
	for _, size := range []int{0, 1, 4095, 4096, 4097} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			body := strings.Repeat("x", size)
			socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, body)
			})
			err := api(firecrackerAPIContext(t), socket, http.MethodPut, "/machine-config", nil)
			want := "Firecracker /machine-config: HTTP 400: " + body[:min(size, 4096)]
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v; want endpoint, status and exactly %d body bytes", err, min(size, 4096))
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("received %d requests; want exactly one", got)
			}
		})
	}
}

func TestFirecrackerAPIInformationalResponse(t *testing.T) {
	socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(199)
		w.WriteHeader(http.StatusOK)
	})
	if err := api(firecrackerAPIContext(t), socket, http.MethodPut, "/actions", nil); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("received %d requests; want exactly one", got)
	}
}

func TestFirecrackerAPIInformationalWithoutFinalResponse(t *testing.T) {
	written := make(chan error, 1)
	socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
		// Hijack so net/http cannot append its automatic final 200 response.
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_, err = io.WriteString(conn, "HTTP/1.1 199 Informational\r\n\r\n")
			err = errors.Join(err, conn.Close())
		}
		written <- err
	})
	ctx := firecrackerAPIContext(t)
	err := api(ctx, socket, http.MethodPut, "/actions", nil)
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v; want connection closure before a final response", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("received %d requests; want exactly one", got)
	}
	select {
	case err := <-written:
		if err != nil {
			t.Fatalf("writing incomplete response: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("server did not finish writing the incomplete response")
	}
}

func TestFirecrackerAPIInvalidRequest(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		body               any
	}{
		{name: "unsupported JSON", method: http.MethodPut, path: "/actions", body: make(chan int)},
		{name: "invalid method", method: "invalid method", path: "/actions"},
		{name: "invalid URL", method: http.MethodPut, path: "/actions\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			if err := api(firecrackerAPIContext(t), socket, tc.method, tc.path, tc.body); err == nil {
				t.Fatal("invalid request returned success")
			}
			if got := calls.Load(); got != 0 {
				t.Fatalf("received %d requests; want rejection before sending", got)
			}
		})
	}
}

func TestFirecrackerAPIMissingSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "missing.sock")
	if err := api(firecrackerAPIContext(t), socket, http.MethodPut, "/actions", nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error = %v; want missing socket", err)
	}
}

func TestFirecrackerAPICanceledContext(t *testing.T) {
	for _, name := range []string{"canceled", "expired"} {
		t.Run(name, func(t *testing.T) {
			socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			parent := firecrackerAPIContext(t)
			ctx, cancel := context.WithCancel(parent)
			cancel()
			want := context.Canceled
			if name == "expired" {
				ctx, cancel = context.WithDeadline(parent, time.Now().Add(-time.Second))
				defer cancel()
				want = context.DeadlineExceeded
			}
			if err := api(ctx, socket, http.MethodPut, "/actions", nil); !errors.Is(err, want) {
				t.Fatalf("error = %v; want %v", err, want)
			}
			if got := calls.Load(); got != 0 {
				t.Fatalf("received %d requests; want rejection before sending", got)
			}
		})
	}
}

func TestFirecrackerAPICancellationDuringRequest(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-release
	})
	t.Cleanup(func() { close(release) })
	guard := firecrackerAPIContext(t)
	ctx, cancel := context.WithCancel(guard)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- api(ctx, socket, http.MethodPut, "/actions", nil) }()
	select {
	case <-arrived:
	case err := <-result:
		t.Fatalf("API returned before the blocked request arrived: %v", err)
	case <-guard.Done():
		t.Fatal("request did not arrive before the test deadline")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v; want canceled in-flight request", err)
		}
	case <-guard.Done():
		t.Fatal("API did not return after cancellation")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("received %d requests; want exactly one", got)
	}
}

// firecrackerAPIContext bounds calls and synchronization waits so transport
// regressions fail without leaving the test blocked indefinitely.
func firecrackerAPIContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// serveFirecrackerAPI exercises the real Unix-socket transport and counts
// requests independently of the response, catching false successes with no I/O.
func serveFirecrackerAPI(t *testing.T, handler http.HandlerFunc) (string, *atomic.Int32) {
	t.Helper()
	listener := firecrackerAPIListener(t)
	calls := new(atomic.Int32)
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			handler(w, r)
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Errorf("close API server: %v", err)
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve API: %v", err)
		}
	})
	return listener.Addr().String(), calls
}

// firecrackerAPIListener uses a short directory name because Linux Unix-socket
// paths can exceed the length limit with long subtest names. Clean up on failure.
func firecrackerAPIListener(t *testing.T) net.Listener {
	t.Helper()
	dir, err := os.MkdirTemp("", "fbx-api-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove API socket directory: %v", err)
		}
	})
	listener, err := net.Listen("unix", filepath.Join(dir, "fc.sock"))
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skipf("Unix sockets unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}
