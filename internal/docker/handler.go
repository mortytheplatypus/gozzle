package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
)

type Handler struct {
	client      *Client
	tailDefault int
	tailMax     int
}

func NewHandler(client *Client, tailDefault, tailMax int) *Handler {
	return &Handler{client: client, tailDefault: tailDefault, tailMax: tailMax}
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
		return writeEvent(w, flusher, l)
	})
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		log.Printf("docker: stream %s: %v", id, err)
		return
	}

	fmt.Fprint(w, "event: end\ndata: {}\n\n")
	flusher.Flush()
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

// Writes one line as an SSE "data:" event and flushes it to the client.
func writeEvent(w http.ResponseWriter, flusher http.Flusher, l Line) error {

	b, err := json.Marshal(l)
	if err != nil {
		return err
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
