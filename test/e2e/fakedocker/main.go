// Command fakedocker serves canned Docker Engine API responses on a unix socket for the Playwright tests.
// "web" is running: its log stream sends history, then a live line every 300 ms.
// "worker" has exited: its log stream sends history, then ends.
// Their history lines interleave: web's are on even seconds, everyone else's one second later.
// unnamedID has no name and is dead; its log stream also ends.
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"
)

const unnamedID = "ccc333ccc333ccc333ccc333ccc333ccc333ccc333ccc333ccc333ccc333cccc"

var history = []string{
	"history 01", "history 02", "history 03", "history 04", "history 05 <b>not bold</b>",
	"history 06", "history 07", "history 08", "history 09", "history 10",
}

func main() {

	socket := flag.String("socket", "", "unix socket path to listen on")
	flag.Parse()

	os.Remove(*socket)
	l, err := net.Listen("unix", *socket)
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `[
			{"Id":"aaa111","Names":["/web"],"Image":"nginx","State":"running","Status":"Up 1 minute","Created":1700000000},
			{"Id":"bbb222","Names":["/worker"],"Image":"alpine","State":"exited","Status":"Exited (0) 1 minute ago","Created":1700000000},
			{"Id":"`+unnamedID+`","Names":null,"Image":"alpine","State":"dead","Status":"Dead","Created":1700000000}
		]`)
	})
	mux.HandleFunc("GET /containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		if !known(r.PathValue("id")) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.WriteString(w, `{"Config":{"Tty":false}}`)
	})
	mux.HandleFunc("GET /containers/{id}/logs", logs)

	// playwright.config.ts waits for this line before starting gozzle.
	log.Printf("listening on %s", *socket)
	log.Fatal(http.Serve(l, mux))
}

func known(id string) bool {
	return id == "web" || id == "worker" || id == unnamedID[:12]
}

func logs(w http.ResponseWriter, r *http.Request) {

	id := r.PathValue("id")
	if !known(id) {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	tail, err := strconv.Atoi(r.URL.Query().Get("tail"))
	if err != nil || tail > len(history) {
		tail = len(history)
	}

	start := time.Now().Truncate(2 * time.Second).Add(-time.Minute)
	if id != "web" {
		start = start.Add(time.Second)
	}

	for i, msg := range history[len(history)-tail:] {
		stream := byte(1)
		if i == tail-1 {
			stream = 2
		}
		writeFrame(w, stream, start.Add(time.Duration(2*i)*time.Second), msg)
	}
	w.(http.Flusher).Flush()

	if id != "web" {
		return
	}

	for n := 1; ; n++ {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(300 * time.Millisecond):
			writeFrame(w, 1, time.Now(), fmt.Sprintf("live %d", n))
			w.(http.Flusher).Flush()
		}
	}
}

func writeFrame(w io.Writer, stream byte, at time.Time, msg string) {

	payload := at.UTC().Format("2006-01-02T15:04:05.000000000Z07:00") + " " + msg + "\n"

	header := make([]byte, 8)
	header[0] = stream
	binary.BigEndian.PutUint32(header[4:], uint32(len(payload)))

	w.Write(append(header, payload...))
}
