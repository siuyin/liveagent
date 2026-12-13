import { defineConfig, devices } from '@playwright/test';

import { APP_PORT, APP_URL, E2E_DIR } from './e2e-env';

// Deterministic suite only: the harness server runs the scripted fake
// session (LIVEAGENT_E2E_FAKE=1, read via cfg.Config.EnvFake) — no API
// keys, network, or quota. The webServer entry first runs
// build-server.mjs (docker Go build into e2e/.bin/), then exec's the
// binary. The harness is stateless, so no reset step is needed.
export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  workers: 1,
  reporter: 'list',

  use: {
    baseURL: APP_URL,
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    actionTimeout: 10000,
    navigationTimeout: 30000,
  },

  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],

  webServer: {
    command: 'node build-server.mjs && exec .bin/liveagent-e2e-host',
    cwd: E2E_DIR,
    url: APP_URL,
    reuseExistingServer: false,
    timeout: 180000,
    env: {
      PORT: String(APP_PORT),
      LIVEAGENT_E2E_FAKE: '1',
    },
  },
});
