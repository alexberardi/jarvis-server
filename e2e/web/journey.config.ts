// The journey lane (scripts/e2e journey): journey/ on one fresh --profile empty sandbox, its steps
// in order. No global setup: the journey makes its own superuser through the first-run wizard.
import { defineConfig, devices } from '@playwright/test'
import path from 'node:path'
import { outDir } from './helpers/env'

export default defineConfig({
  testDir: './journey',
  workers: 1,
  fullyParallel: false,
  retries: 0,
  timeout: 180_000,
  expect: { timeout: 15_000 },
  forbidOnly: true,
  outputDir: path.join(outDir(), 'artifacts'),
  reporter: [['list'], ['./reporter.ts']],
  use: {
    ...devices['Desktop Chrome'],
    baseURL: process.env.SBX_ADMIN,
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
    viewport: { width: 1440, height: 900 },
  },
})
