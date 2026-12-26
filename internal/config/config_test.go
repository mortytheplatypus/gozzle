package config

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
)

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

func TestEnvIntOrDefault(t *testing.T) {

	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	for _, tc := range []struct {
		value string
		want  int
		warns bool
	}{
		{"", 100, false},
		{"20", 20, false},
		{"abc", 100, true},
		{"0", 100, true},
		{"-5", 100, true},
		{"1.5", 100, true},
	} {
		logged.Reset()
		t.Setenv("GOZZLE_LOG_TAIL_DEFAULT", tc.value)

		if got := envIntOrDefault("GOZZLE_LOG_TAIL_DEFAULT", 100); got != tc.want {
			t.Errorf("%q: got %d, want %d", tc.value, got, tc.want)
		}
		if warned := strings.Contains(logged.String(), "GOZZLE_LOG_TAIL_DEFAULT"); warned != tc.warns {
			t.Errorf("%q: warned = %v, want %v", tc.value, warned, tc.warns)
		}
	}
}
