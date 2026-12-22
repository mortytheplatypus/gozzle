package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"

	"github.com/mortytheplatypus/gozzle/internal/config"
	"github.com/mortytheplatypus/gozzle/internal/docker"
)

type Server struct {
	http *http.Server
}

func New(cfg *config.Config) (*Server, error) {

	containers := docker.NewHandler(docker.New(cfg.DockerSocket), cfg.LogTailDefault, cfg.LogTailMax)

	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", health)
	mux.HandleFunc("GET /api/containers", containers.Containers)
	mux.HandleFunc("GET /api/containers/{id}/logs/stream", containers.Stream)

	ctx, cancel := context.WithCancel(context.Background())

	srv := &http.Server{
		Addr:        cfg.ListenAddr,
		Handler:     mux,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	srv.RegisterOnShutdown(cancel)

	return &Server{http: srv}, nil

}

func (s *Server) ListenAndServe() error {
	return s.http.ListenAndServe()
}

// Shutdown stops accepting connections, cancels every request's context so open log streams end,
// and waits for in-flight requests to finish.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}

func health(w http.ResponseWriter, _ *http.Request) {

	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
