package docker

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// dockerWithMany fakes "web" and "tty", whose logs end, and "nolog", whose log driver can't be read.
func dockerWithMany(t *testing.T) *Client {

	return fakeDocker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/web/json", "/containers/nolog/json":
			io.WriteString(w, `{"Config":{"Tty":false}}`)
		case "/containers/tty/json":
			io.WriteString(w, `{"Config":{"Tty":true}}`)
		case "/containers/web/logs":
			w.Write(append(frame(1, "t1 one\n"), frame(2, "t2 two\n")...))
		case "/containers/tty/logs":
			io.WriteString(w, "t3 three\r\n")
		case "/containers/nolog/logs":
			w.WriteHeader(http.StatusNotImplemented)
			io.WriteString(w, `{"message":"configured logging driver does not support reading"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func merged(c *Client, query string) *httptest.ResponseRecorder {

	rec := httptest.NewRecorder()
	NewHandler(c, 100, 5000).MergedStream(rec, httptest.NewRequest(http.MethodGet, "/api/logs/stream?"+query, nil))
	return rec
}

// of keeps the events that mention container, in order.
func of(events []string, container string) []string {

	return slices.DeleteFunc(slices.Clone(events), func(e string) bool {
		return !strings.Contains(e, `"container":"`+container+`"`)
	})
}

func TestMergedStream(t *testing.T) {

	rec := merged(dockerWithMany(t), "container=web&container=tty&container=nolog&container=gone&container=web")

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content-type %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	events := strings.Split(strings.TrimSuffix(rec.Body.String(), "\n\n"), "\n\n")

	for container, want := range map[string][]string{
		"web": {
			`data: {"container":"web","stream":"stdout","time":"t1","message":"one"}`,
			`data: {"container":"web","stream":"stderr","time":"t2","message":"two"}`,
			"event: stopped\n" + `data: {"container":"web"}`,
		},
		"tty": {
			`data: {"container":"tty","stream":"stdout","time":"t3","message":"three"}`,
			"event: stopped\n" + `data: {"container":"tty"}`,
		},
		"nolog": {"event: warning\n" + `data: {"container":"nolog","message":"configured logging driver does not support reading"}`},
		"gone":  {"event: warning\n" + `data: {"container":"gone","message":"Container not found"}`},
	} {
		if got := of(events, container); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q, want %q", container, got, want)
		}
	}

	if len(events) != 8 || events[7] != "event: end\ndata: {}" {
		t.Fatalf("got %d events, last %q", len(events), events[len(events)-1])
	}
}

func TestMergedStreamDockerDown(t *testing.T) {

	rec := merged(New(filepath.Join(t.TempDir(), "missing.sock")), "container=web")

	want := "event: warning\n" + `data: {"container":"web","message":"Docker unavailable"}` + "\n\nevent: end\ndata: {}\n\n"
	if rec.Body.String() != want {
		t.Fatalf("body = %q, want %q", rec.Body, want)
	}
}

func TestMergedStreamBadInput(t *testing.T) {

	c := fakeDocker(t, func(http.ResponseWriter, *http.Request) { t.Error("bad input reached Docker") })

	tooMany := ""
	for i := range maxMergedContainers + 1 {
		tooMany += "&container=c" + string(rune('a'+i))
	}

	for _, query := range []string{
		"",
		"container=",
		"container=web&container=../images",
		"container=web&tail=-1",
		"container=web&since=abc",
		tooMany,
	} {
		if rec := merged(c, query); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status = %d, want 400", query, rec.Code)
		}
	}
}

func TestMergedStreamPingsAndClosesEveryDockerStreamOnDisconnect(t *testing.T) {

	closed := make(chan string, 2)
	c := fakeDocker(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/json") {
			io.WriteString(w, `{"Config":{"Tty":false}}`)
			return
		}
		// "busy" never stops writing, "quiet" never writes.
		w.(http.Flusher).Flush()
		for strings.Contains(r.URL.Path, "busy") && r.Context().Err() == nil {
			w.Write(frame(1, "t1 hi\n"))
		}
		<-r.Context().Done()
		closed <- r.URL.Path
	})

	h := NewHandler(c, 100, 5000)
	h.pingInterval = 10 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(h.MergedStream))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"?container=busy&container=quiet", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var got strings.Builder
	buf := make([]byte, 4096)
	for !strings.Contains(got.String(), ": ping\n\n") || !strings.Contains(got.String(), `"message":"hi"`) {
		n, err := resp.Body.Read(buf)
		if err != nil {
			t.Fatalf("no line and ping before %v", err)
		}
		got.Write(buf[:n])
	}
	cancel()

	for range 2 {
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("a Docker stream is still open after the client left")
		}
	}
}
