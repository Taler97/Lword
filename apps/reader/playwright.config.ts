import { defineConfig, devices } from '@playwright/test';

const explicitBaseURL = process.env.READER_E2E_BASE_URL;
const channel =
  process.env.PLAYWRIGHT_CHANNEL === 'msedge'
    ? 'msedge'
    : process.env.PLAYWRIGHT_CHANNEL === 'chrome'
      ? 'chrome'
      : undefined;

export default defineConfig({
  testDir: './e2e',
  timeout: 45_000,
  expect: { timeout: 6_000 },
  fullyParallel: false,
  workers: 1,
  reporter: 'list',
  use: {
    baseURL: explicitBaseURL ?? 'http://127.0.0.1:4173',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    viewport: { width: 1280, height: 900 },
    ...(channel ? { channel } : {}),
  },
  webServer: explicitBaseURL
    ? undefined
    : {
        command: 'npm run build && npm run preview -- --port 4173 --strictPort',
        url: 'http://127.0.0.1:4173/reader/',
        reuseExistingServer: !process.env.CI,
        timeout: 120_000,
      },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
});
