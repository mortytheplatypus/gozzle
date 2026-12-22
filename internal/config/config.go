package config

import (
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

const (
	defaultListenAddr                     = "127.0.0.1:9090"
	defaultGracefulShutdownTimeoutSeconds = 15
)

type Config struct {
	ListenAddr                     string
	GracefulShutdownTimeoutSeconds int
}

func Load() *Config {

	loadDotEnv()

	return &Config{
		ListenAddr:                     envOrDefault("GOZZLE_LISTEN", defaultListenAddr),
		GracefulShutdownTimeoutSeconds: envIntOrDefault("GOZZLE_GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS", defaultGracefulShutdownTimeoutSeconds),
	}
}

func loadDotEnv() {

	if _, err := os.Stat(".env"); err != nil {
		return
	}

	if err := godotenv.Load(); err != nil {
		log.Printf("config: warning: load .env: %v", err)
	}
}

func envOrDefault(key, fallback string) string {

	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}

func envIntOrDefault(key string, fallback int) int {

	v := os.Getenv(key)
	if v == "" {
		return fallback
	}

	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return fallback
	}

	return n
}
