package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/mortytheplatypus/gozzle/internal/config"
)

type Server struct {
	http *http.Server
}

func New(cfg *config.Config) (*Server, error) {

	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", health)

	return &Server{
		http: &http.Server{
			Addr:    cfg.ListenAddr,
			Handler: mux,
		},
	}, nil

}

func (s *Server) ListenAndServe() error {
	return s.http.ListenAndServe()
}

// Shutdown stops accepting connections and waits for in-flight requests to finish.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}

func health(w http.ResponseWriter, _ *http.Request) {

	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
