// End-to-end tests: build the UI into the server, run it on an empty project
// in e2e/.work (recreated per run) and drive it with Chromium.
import { defineConfig, devices } from '@playwright/test';

const PORT = 8090;

export default defineConfig({
  testDir: './e2e',
  timeout: 60_000,
  retries: 0,
  reporter: 'list',
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    viewport: { width: 1600, height: 1000 },
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1600, height: 1000 } } }],
  webServer: {
    // The project folder starts with one empty file; the test checks what is written to it.
    command: `node e2e/reset.mjs && cd .. && make ui >/dev/null && GOWORK=off go run ./server -root web/e2e/.work -layouts web/e2e/.layouts -addr 127.0.0.1:${PORT}`,
    url: `http://127.0.0.1:${PORT}/healthz`,
    timeout: 180_000,
    reuseExistingServer: false,
  },
});
