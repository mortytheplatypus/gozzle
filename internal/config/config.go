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
	defaultDockerSocket                   = "/var/run/docker.sock"
	defaultLogTailDefault                 = 100
	defaultLogTailMax                     = 5000
)

type Config struct {
	ListenAddr                     string
	AllowedHosts                   string
	GracefulShutdownTimeoutSeconds int
	DockerSocket                   string
	LogTailDefault                 int
	LogTailMax                     int
}

func Load() *Config {

	loadDotEnv()

	return &Config{
		ListenAddr:                     envOrDefault("GOZZLE_LISTEN", defaultListenAddr),
		AllowedHosts:                   os.Getenv("GOZZLE_ALLOWED_HOSTS"),
		GracefulShutdownTimeoutSeconds: envIntOrDefault("GOZZLE_GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS", defaultGracefulShutdownTimeoutSeconds),
		DockerSocket:                   envOrDefault("GOZZLE_DOCKER_SOCKET", defaultDockerSocket),
		LogTailDefault:                 envIntOrDefault("GOZZLE_LOG_TAIL_DEFAULT", defaultLogTailDefault),
		LogTailMax:                     envIntOrDefault("GOZZLE_LOG_TAIL_MAX", defaultLogTailMax),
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
		log.Printf("config: warning: %s=%q is not a whole number above 0, using %d", key, v, fallback)
		return fallback
	}

	return n
}
