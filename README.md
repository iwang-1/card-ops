# card-ops

[![CI](https://github.com/iwang-1/card-ops/actions/workflows/ci.yml/badge.svg)](https://github.com/iwang-1/card-ops/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

Warehouse tooling for a physical-goods marketplace: vendor intake with validation, an audit/ship state machine, an inventory dashboard, and card identification from a photo. Go backend (stdlib `net/http` + SQLite), React + TypeScript dashboard.

## What's inside

- **Intake (`POST /vendors/{vendor}/intake`)** - batch of up to 500 cards validated per row (required fields, condition enum, positive price), de-duplicated within the batch and against `(vendor, sku)`; accepted rows are inserted in one transaction and every rejected row is returned with its reason.
- **State machine** - `RECEIVED -> AUDITED -> SHIPPED` via compare-and-set `UPDATE ... WHERE status = ?`; out-of-order or repeated transitions return 409. A test fires 25 concurrent ship requests at one card: exactly one wins.
- **Card identification (`phash/`)** - 64-bit difference hash with Hamming-distance lookup, a max-distance cutoff and a runner-up margin check so ambiguous or unknown images return "no match" instead of a guess. Catalog hashes persist in SQLite and reload on restart.
- **Dashboard (`web/`)** - paste a CSV batch, audit/ship cards, see live status counts, upload a photo to identify it.

## Run the tests

```sh
go test -race ./...                       # unit + HTTP + concurrency tests
cd web && npm i && npx playwright test    # starts the Go server and Vite, drives the UI
```

## Scope and limits
Identification is evaluated on **synthetic** blocky images (200/200 correct after rescale, +15 brightness and +-12 noise), not photographs of real trading cards, so it says nothing about real-world accuracy under glare, angle or print variation. No computer-vision model, no additional card games, no React Native app, no auth, no marketplace or logistics integrations, no real vendors or users.
