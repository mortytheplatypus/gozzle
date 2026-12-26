package config

import "testing"

func TestLoadDefaults(t *testing.T) {

	for _, key := range []string{
		"GOZZLE_LISTEN",
		"GOZZLE_ALLOWED_HOSTS",
		"GOZZLE_GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS",
		"GOZZLE_DOCKER_SOCKET",
		"GOZZLE_LOG_TAIL_DEFAULT",
		"GOZZLE_LOG_TAIL_MAX",
	} {
		t.Setenv(key, "")
	}

	got := *Load()

	want := Config{
		ListenAddr:                     "127.0.0.1:9090",
		GracefulShutdownTimeoutSeconds: 15,
		DockerSocket:                   "/var/run/docker.sock",
		LogTailDefault:                 100,
		LogTailMax:                     5000,
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
