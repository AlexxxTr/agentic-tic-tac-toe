import { defineConfig } from '@playwright/test';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

// E2E_PORT lets sibling worktrees run e2e concurrently.
const port = Number(process.env.E2E_PORT ?? 18080);
const dbPath = join(mkdtempSync(join(tmpdir(), 'ttt-e2e-')), 'ttt.db');

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { browserName: 'chromium' } }],
  webServer: {
    command: 'go run ./cmd/server',
    cwd: '..', // repo root
    url: `http://127.0.0.1:${port}/health`,
    env: { ADDR: `127.0.0.1:${port}`, DB_PATH: dbPath },
    reuseExistingServer: false,
    timeout: 120_000,
  },
});
