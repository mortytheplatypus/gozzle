package docker

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// dockerWithLogs fakes a non-TTY container "web" whose log stream is body; any other id is 404.
// Each logs request's query is sent on queries.
func dockerWithLogs(t *testing.T, body []byte) (*Client, chan string) {

	queries := make(chan string, 10)

	c := fakeDocker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/web/json":
			io.WriteString(w, `{"Config":{"Tty":false}}`)
		case "/containers/web/logs":
			queries <- r.URL.RawQuery
			w.Write(body)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	return c, queries
}

func stream(h *Handler, id, query string) *httptest.ResponseRecorder {

	req := httptest.NewRequest(http.MethodGet, "/api/containers/"+id+"/logs/stream"+query, nil)
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	h.Stream(rec, req)
	return rec
}

func TestContainersHandler(t *testing.T) {

	c := fakeDocker(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `[{"Id":"abc123","Names":["/web"],"Image":"nginx","State":"running","Status":"Up","Created":1700000000}]`)
	})

	rec := httptest.NewRecorder()
	NewHandler(c, 100, 5000).Containers(rec, httptest.NewRequest(http.MethodGet, "/api/containers", nil))

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content-type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	want := `[{"id":"abc123","names":["/web"],"image":"nginx","state":"running","status":"Up","created":1700000000}]` + "\n"
	if rec.Body.String() != want {
		t.Fatalf("body = %s", rec.Body)
	}
}

func TestContainersHandlerEmpty(t *testing.T) {

	c := fakeDocker(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `[]`)
	})

	rec := httptest.NewRecorder()
	NewHandler(c, 100, 5000).Containers(rec, httptest.NewRequest(http.MethodGet, "/api/containers", nil))

	if rec.Code != http.StatusOK || rec.Body.String() != "[]\n" {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body)
	}
}

func TestContainersHandlerDockerDown(t *testing.T) {

	c := New(filepath.Join(t.TempDir(), "missing.sock"))

	rec := httptest.NewRecorder()
	NewHandler(c, 100, 5000).Containers(rec, httptest.NewRequest(http.MethodGet, "/api/containers", nil))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}

func TestStream(t *testing.T) {

	body := append(frame(1, "2026-12-22T04:30:01.1Z out 1\n"), frame(2, "2026-12-22T04:30:01.2Z err 1\n")...)
	c, _ := dockerWithLogs(t, body)

	rec := stream(NewHandler(c, 100, 5000), "web", "")

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content-type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	want := `data: {"stream":"stdout","time":"2026-12-22T04:30:01.1Z","message":"out 1"}` + "\n\n" +
		`data: {"stream":"stderr","time":"2026-12-22T04:30:01.2Z","message":"err 1"}` + "\n\n" +
		"event: end\ndata: {}\n\n"
	if rec.Body.String() != want {
		t.Fatalf("body =\n%s\nwant\n%s", rec.Body, want)
	}
}

func TestStreamNoLines(t *testing.T) {

	c, _ := dockerWithLogs(t, nil)

	rec := stream(NewHandler(c, 100, 5000), "web", "")

	if rec.Code != http.StatusOK || rec.Body.String() != "event: end\ndata: {}\n\n" {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body)
	}
}

func TestStreamNotFound(t *testing.T) {

	c, _ := dockerWithLogs(t, nil)

	if rec := stream(NewHandler(c, 100, 5000), "nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestStreamDockerDown(t *testing.T) {

	c := New(filepath.Join(t.TempDir(), "missing.sock"))

	if rec := stream(NewHandler(c, 100, 5000), "web", ""); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}

func TestStreamBadInput(t *testing.T) {

	c, queries := dockerWithLogs(t, nil)
	h := NewHandler(c, 100, 5000)

	for _, tc := range []struct{ id, query string }{
		{"../images", ""},
		{"a/b", ""},
		{"web", "?tail=-1"},
		{"web", "?tail=abc"},
		{"web", "?since=abc"},
		{"web", "?since=-5"},
	} {
		if rec := stream(h, tc.id, tc.query); rec.Code != http.StatusBadRequest {
			t.Errorf("%s%s: status = %d, want 400", tc.id, tc.query, rec.Code)
		}
	}

	if len(queries) != 0 {
		t.Fatalf("bad input reached Docker logs %d times", len(queries))
	}
}

func TestStreamTailAndSince(t *testing.T) {

	c, queries := dockerWithLogs(t, nil)
	h := NewHandler(c, 100, 5000)

	for query, want := range map[string]string{
		"":                  "tail=100",
		"?tail=0":           "tail=0",
		"?tail=20":          "tail=20",
		"?tail=999999":      "tail=5000",
		"?since=1700000000": "since=1700000000",
	} {
		stream(h, "web", query)
		if got := <-queries; !strings.Contains(got, want) {
			t.Errorf("%q: Docker query = %s, want %s", query, got, want)
		}
	}
}

func TestStreamClientDisconnectClosesDockerStream(t *testing.T) {

	sent := make(chan struct{})
	upstreamDone := make(chan struct{})

	c := fakeDocker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/web/json" {
			io.WriteString(w, `{"Config":{"Tty":false}}`)
			return
		}
		w.Write(frame(1, "t1 hi\n"))
		w.(http.Flusher).Flush()
		close(sent)
		<-r.Context().Done()
		close(upstreamDone)
	})

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/containers/web/logs/stream", nil).WithContext(ctx)
	req.SetPathValue("id", "web")

	done := make(chan struct{})
	go func() {
		NewHandler(c, 100, 5000).Stream(httptest.NewRecorder(), req)
		close(done)
	}()

	<-sent
	cancel()

	for name, ch := range map[string]chan struct{}{"handler": done, "Docker stream": upstreamDone} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s still open after client disconnect", name)
		}
	}
}
