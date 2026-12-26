package server

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mortytheplatypus/gozzle/internal/config"
)

// start serves a gozzle Server on a free localhost port, with a fake Docker on a unix socket.
func start(t *testing.T, docker http.HandlerFunc) (*Server, string) {

	t.Helper()

	dir, err := os.MkdirTemp("", "gz")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	sock := filepath.Join(dir, "docker.sock")
	dl, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	fake := httptest.NewUnstartedServer(docker)
	fake.Listener.Close()
	fake.Listener = dl
	fake.Start()
	t.Cleanup(fake.Close)

	s, err := New(&config.Config{DockerSocket: sock, LogTailDefault: 100, LogTailMax: 5000})
	if err != nil {
		t.Fatal(err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.http.Serve(l)
	t.Cleanup(func() { s.http.Close() })

	return s, "http://" + l.Addr().String()
}

func TestHealth(t *testing.T) {

	_, base := start(t, nil)

	resp, err := http.Get(base + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != `{"status":"ok"}`+"\n" {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
}

func TestIndex(t *testing.T) {

	_, base := start(t, nil)

	resp, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(string(body), "<title>gozzle</title>") ||
		!strings.Contains(string(body), `max="5000" placeholder="100"`) {
		t.Fatalf("status %d, content-type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	resp, err = http.Get(base + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("/nope: status %d, want 404", resp.StatusCode)
	}
}

func TestCheckHost(t *testing.T) {

	h := checkHost(" logs.example.com, Gozzle.lan,", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	for host, want := range map[string]int{
		"127.0.0.1:9090":            http.StatusOK,
		"192.168.1.5":               http.StatusOK,
		"[::1]:9090":                http.StatusOK,
		"[::1]":                     http.StatusOK,
		"localhost:9090":            http.StatusOK,
		"LOCALHOST":                 http.StatusOK,
		"logs.example.com":          http.StatusOK,
		"gozzle.lan:9090":           http.StatusOK,
		"":                          http.StatusForbidden,
		"evil.example":              http.StatusForbidden,
		"evil.example:9090":         http.StatusForbidden,
		"127.0.0.1.evil.example":    http.StatusForbidden,
		"localhost.evil.example":    http.StatusForbidden,
		"evil.logs.example.com":     http.StatusForbidden,
		"logs.example.com.evil.com": http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("host %q: status %d, want %d", host, rec.Code, want)
		}
	}
}

func TestForeignHostNeverReachesDocker(t *testing.T) {

	_, base := start(t, func(http.ResponseWriter, *http.Request) { t.Error("request reached Docker") })

	for _, path := range []string{"/", "/api/health", "/api/containers", "/api/containers/web/logs/stream", "/api/logs/stream?container=web"} {
		req, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "evil.example"

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "GOZZLE_ALLOWED_HOSTS") {
			t.Errorf("%s: status %d, body %q", path, resp.StatusCode, body)
		}
	}
}

func TestShutdownEndsOpenStreams(t *testing.T) {

	s, base := start(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/json") {
			io.WriteString(w, `{"Config":{"Tty":true}}`)
			return
		}
		io.WriteString(w, "t1 hi\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})

	resp, err := http.Get(base + "/api/containers/web/logs/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "data: ") {
		t.Fatalf("first line %q, err %v", line, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	started := time.Now()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("Shutdown took %s with a stream open", took)
	}
}
