import { defineConfig } from '@playwright/test'
export default defineConfig({
  testDir: 'e2e', workers: 1,
  webServer: [
    { command: 'rm -f /tmp/card-e2e.db && CARD_DB=/tmp/card-e2e.db ADDR=:8090 go run ../cmd/card-ops', url: 'http://localhost:8090/healthz', reuseExistingServer: false, timeout: 120000 },
    { command: 'npx vite', url: 'http://localhost:5174', reuseExistingServer: false },
  ],
  use: { baseURL: 'http://localhost:5174' },
})
