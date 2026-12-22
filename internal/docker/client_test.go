package docker

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeDocker serves h on a unix socket in a temp dir and returns a Client dialing it.
func fakeDocker(t *testing.T, h http.HandlerFunc) *Client {

	t.Helper()

	dir, err := os.MkdirTemp("", "gz")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	sock := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)

	return New(sock)
}

func TestContainers(t *testing.T) {

	var gotURL *url.URL
	c := fakeDocker(t, func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL
		io.WriteString(w, `[{"Id":"abc123","Names":["/web"],"Image":"nginx","State":"running","Status":"Up 2 minutes","Created":1700000000,"Labels":{"x":"y"}}]`)
	})

	got, err := c.Containers(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	want := []Container{{ID: "abc123", Names: []string{"/web"}, Image: "nginx", State: "running", Status: "Up 2 minutes", Created: 1700000000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if gotURL.Path != "/containers/json" || gotURL.Query().Get("all") != "1" {
		t.Fatalf("url = %s", gotURL)
	}
}

func TestContainersEmpty(t *testing.T) {

	c := fakeDocker(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `[]`)
	})

	got, err := c.Containers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want empty non-nil slice", got)
	}
}

func TestContainersDockerError(t *testing.T) {

	c := fakeDocker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"message":"daemon on fire"}`)
	})

	_, err := c.Containers(context.Background())
	if err == nil || !strings.Contains(err.Error(), "daemon on fire") {
		t.Fatalf("err = %v", err)
	}
}

func TestContainersSocketMissing(t *testing.T) {

	c := New(filepath.Join(t.TempDir(), "missing.sock"))

	if _, err := c.Containers(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestInspect(t *testing.T) {

	c := fakeDocker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/tty/json":
			io.WriteString(w, `{"Id":"tty","Config":{"Tty":true}}`)
		case "/containers/plain/json":
			io.WriteString(w, `{"Id":"plain","Config":{"Tty":false}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"No such container"}`)
		}
	})

	ctx := context.Background()

	if tty, err := c.Inspect(ctx, "tty"); err != nil || !tty {
		t.Fatalf("tty: %v, %v", tty, err)
	}
	if tty, err := c.Inspect(ctx, "plain"); err != nil || tty {
		t.Fatalf("plain: %v, %v", tty, err)
	}
	if _, err := c.Inspect(ctx, "nope"); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("nope: err = %v, want ErrContainerNotFound", err)
	}
}

func TestLogsQuery(t *testing.T) {

	var got []*http.Request
	c := fakeDocker(t, func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		w.Write(frame(1, "t1 hi\n"))
	})

	ctx := context.Background()

	for _, since := range []int64{0, 1700000000} {
		rc, err := c.Logs(ctx, "web", 100, since)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, rc)
		rc.Close()
	}

	base := url.Values{"follow": {"1"}, "stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {"100"}}
	withSince := url.Values{"follow": {"1"}, "stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {"100"}, "since": {"1700000000"}}

	for i, want := range []url.Values{base, withSince} {
		r := got[i]
		if r.Method != http.MethodGet || r.URL.Path != "/containers/web/logs" {
			t.Fatalf("request %d: %s %s", i, r.Method, r.URL.Path)
		}
		if !reflect.DeepEqual(r.URL.Query(), want) {
			t.Fatalf("request %d: query = %v, want %v", i, r.URL.Query(), want)
		}
	}
}

func TestLogsNotFound(t *testing.T) {

	c := fakeDocker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	if _, err := c.Logs(context.Background(), "nope", 10, 0); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("err = %v, want ErrContainerNotFound", err)
	}
}

func TestInvalidContainerIDNeverReachesDocker(t *testing.T) {

	called := false
	c := fakeDocker(t, func(http.ResponseWriter, *http.Request) { called = true })
	ctx := context.Background()

	if _, err := c.Inspect(ctx, "../images/create"); !errors.Is(err, ErrInvalidContainerID) {
		t.Fatalf("Inspect err = %v", err)
	}
	if _, err := c.Logs(ctx, "a/b", 10, 0); !errors.Is(err, ErrInvalidContainerID) {
		t.Fatalf("Logs err = %v", err)
	}
	if called {
		t.Fatal("invalid id reached the Docker socket")
	}
}

func TestValidContainerID(t *testing.T) {

	for _, id := range []string{
		"b6897581ea8b",
		strings.Repeat("a", 64),
		"my-app_1.web",
		strings.Repeat("a", 128),
	} {
		if !ValidContainerID(id) {
			t.Errorf("ValidContainerID(%q) = false, want true", id)
		}
	}

	for _, id := range []string{
		"",
		"../images",
		"a/b",
		".hidden",
		"-flag",
		"web?all=1",
		"web%2F..",
		strings.Repeat("a", 129),
	} {
		if ValidContainerID(id) {
			t.Errorf("ValidContainerID(%q) = true, want false", id)
		}
	}
}
