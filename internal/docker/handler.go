package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"
)

const (
	maxMergedContainers = 20
	pingInterval        = 30 * time.Second
)

type Handler struct {
	client       *Client
	tailDefault  int
	tailMax      int
	pingInterval time.Duration
}

func NewHandler(client *Client, tailDefault, tailMax int) *Handler {
	return &Handler{client: client, tailDefault: tailDefault, tailMax: tailMax, pingInterval: pingInterval}
}

// GET /api/containers: all containers, running or stopped.
func (h *Handler) Containers(w http.ResponseWriter, r *http.Request) {

	containers, err := h.client.Containers(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(containers)
}

// GET /api/containers/{id}/logs/stream?tail=&since=: the last tail lines, then new ones, as SSE.
// Each line is a "data:" event; when the container stops, an "end" event closes the stream.
func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	tail, since, err := h.streamParams(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	id := r.PathValue("id")

	tty, err := h.client.Inspect(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}

	logs, err := h.client.Logs(r.Context(), id, tail, since)
	if err != nil {
		writeError(w, err)
		return
	}
	defer logs.Close()

	startSSE(w, flusher)

	err = ReadLines(logs, tty, func(l Line) error {
		return writeEvent(w, flusher, "", l)
	})
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		log.Printf("docker: stream %s: %v", id, err)
		return
	}

	writeEvent(w, flusher, "end", struct{}{})
}

// One SSE event of a merged stream. A line has no name; "stopped" and "warning" are a container's last event.
type mergedEvent struct {
	name string
	data any
}

type mergedLine struct {
	Container string `json:"container"`
	Line
}

type containerEnd struct {
	Container string `json:"container"`
	Message   string `json:"message,omitempty"`
}

// GET /api/logs/stream?container=a&container=b&tail=&since=: several containers' logs as one SSE stream.
// A container that fails sends a "warning" event and the others go on; "end" comes when all are finished.
func (h *Handler) MergedStream(w http.ResponseWriter, r *http.Request) {

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	tail, since, err := h.streamParams(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	ids, err := containerParams(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	events := make(chan mergedEvent)
	for _, id := range ids {
		go h.follow(ctx, id, tail, since, events)
	}

	// nginx would otherwise hold lines back.
	w.Header().Set("X-Accel-Buffering", "no")
	startSSE(w, flusher)

	// Keeps proxies from closing a quiet stream.
	ping := time.NewTicker(h.pingInterval)
	defer ping.Stop()

	for open := len(ids); open > 0; {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case e := <-events:
			if err := writeEvent(w, flusher, e.name, e.data); err != nil {
				return
			}
			if e.name != "" {
				open--
			}
		}
	}

	writeEvent(w, flusher, "end", struct{}{})
}

// Sends one container's lines on events, then a "stopped" or "warning" event. Returns early when ctx ends.
func (h *Handler) follow(ctx context.Context, id string, tail int, since int64, events chan<- mergedEvent) {

	send := func(e mergedEvent) error {
		select {
		case events <- e:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	err := h.readContainer(ctx, id, tail, since, func(l Line) error {
		return send(mergedEvent{data: mergedLine{Container: id, Line: l}})
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		log.Printf("docker: stream %s: %v", id, err)
		send(mergedEvent{name: "warning", data: containerEnd{Container: id, Message: warningText(err)}})
		return
	}

	send(mergedEvent{name: "stopped", data: containerEnd{Container: id}})
}

func (h *Handler) readContainer(ctx context.Context, id string, tail int, since int64, emit func(Line) error) error {

	tty, err := h.client.Inspect(ctx, id)
	if err != nil {
		return err
	}

	logs, err := h.client.Logs(ctx, id, tail, since)
	if err != nil {
		return err
	}
	defer logs.Close()

	return ReadLines(logs, tty, emit)
}

// Reads every ?container=, without duplicates.
func containerParams(r *http.Request) ([]string, error) {

	var ids []string
	for _, id := range r.URL.Query()["container"] {
		if !ValidContainerID(id) {
			return nil, errors.New("Invalid container id")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
		if len(ids) > maxMergedContainers {
			return nil, fmt.Errorf("Too many containers, the most is %d", maxMergedContainers)
		}
	}

	if len(ids) == 0 {
		return nil, errors.New("Missing container")
	}

	return ids, nil
}

// Says why a container's stream failed, without internals such as the socket path.
func warningText(err error) string {

	var fromDocker *apiError

	switch {
	case errors.Is(err, ErrContainerNotFound):
		return "Container not found"
	case errors.Is(err, ErrFrameTooLarge), errors.Is(err, bufio.ErrTooLong):
		return "A log line is too long to read"
	case errors.As(err, &fromDocker) && fromDocker.message != "":
		return fromDocker.message
	default:
		return "Docker unavailable"
	}
}

// Reads ?tail= (default tailDefault, lowered to tailMax) and ?since= (Unix seconds, 0 if absent).
func (h *Handler) streamParams(r *http.Request) (tail int, since int64, err error) {

	tail = h.tailDefault
	if v := r.URL.Query().Get("tail"); v != "" {
		tail, err = strconv.Atoi(v)
		if err != nil || tail < 0 {
			return 0, 0, errors.New("Bad tail")
		}
	}

	if v := r.URL.Query().Get("since"); v != "" {
		since, err = strconv.ParseInt(v, 10, 64)
		if err != nil || since < 0 {
			return 0, 0, errors.New("Bad since")
		}
	}

	return min(tail, h.tailMax), since, nil
}

func startSSE(w http.ResponseWriter, flusher http.Flusher) {

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
}

// Writes one SSE event with v as JSON and flushes it to the client. An empty name leaves out the "event:" line.
func writeEvent(w http.ResponseWriter, flusher http.Flusher, name string, v any) error {

	b, err := json.Marshal(v)
	if err != nil {
		return err
	}

	if name != "" {
		if _, err := fmt.Fprintf(w, "event: %s\n", name); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
		return err
	}

	flusher.Flush()
	return nil
}

func writeError(w http.ResponseWriter, err error) {

	switch {
	case errors.Is(err, ErrInvalidContainerID):
		http.Error(w, "Invalid container id", http.StatusBadRequest)
	case errors.Is(err, ErrContainerNotFound):
		http.Error(w, "Container not found", http.StatusNotFound)
	default:
		log.Printf("docker: %v", err)
		http.Error(w, "Docker unavailable", http.StatusBadGateway)
	}
}
