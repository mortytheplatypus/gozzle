import { defineConfig } from "@playwright/test";
import { tmpdir } from "node:os";
import { join } from "node:path";

const socket = join(tmpdir(), "gozzle-e2e-docker.sock");

export default defineConfig({
  testDir: "e2e",
  use: { baseURL: "http://127.0.0.1:9191", timezoneId: "UTC" },
  webServer: [
    {
      command: `go run ./test/e2e/fakedocker -socket "${socket}"`,
      cwd: "..",
      wait: { stderr: /listening/ },
    },
    {
      command: "go run ./cmd/gozzle",
      cwd: "..",
      url: "http://127.0.0.1:9191/api/health",
      env: { GOZZLE_LISTEN: "127.0.0.1:9191", GOZZLE_DOCKER_SOCKET: socket },
    },
  ],
});
