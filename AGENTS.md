# Repository Guidelines

## Project Structure & Module Organization

This Go backend starts at `cmd/api/main.go`. The campaign deployer worker starts at `cmd/deployer/main.go`, and the Pawfund log backfill at `cmd/backfill/main.go`. Application code lives under `internal/`: `http/handler` contains HTTP handlers and DTOs, `http/routes` maps Chi routes, `http/middleware` and `http/httpx` cover shared HTTP helpers, `service` implements business rules, `repository` holds persistence contracts, `infra/database` implements PostgreSQL adapters, and `domain` defines core types. Supporting packages cover auth, configuration, and infrastructure adapters under `infra/` (`cache`, `queue`, `storage`). Timestamped Goose migrations live in `migrations/`. Unit tests sit beside their packages; broader tests live in `internal/integration/`.

Keep dependencies flowing from transport to service to repository/domain. Wire new components in `internal/app/app.go` and register endpoints in `internal/http/routes/routes.go`.

## Build, Test, and Development Commands

- `docker compose up -d postgres minio redis` starts local dependencies.
- `go run github.com/pressly/goose/v3/cmd/goose@v3.27.3 -dir migrations postgres "$DATABASE_URL" up` applies migrations.
- `go run ./cmd/api` starts the API using environment variables from `.env`.
- `go run ./cmd/deployer` starts the campaign deployment consumer (`DATABASE_URL`, `QUEUE_URL`, `SIWE_CHAIN_ID`; optional `DEPLOYER_HTTP_ADDR`, default `:8081`). Use `DEPLOYMENT_MODE=live` with `CHAIN_RPC_URL`, `PAWFUND_ADDRESS`, and `DEPLOYER_PRIVATE_KEY` (the operator key) to call `Pawfund.createCampaign`; default `stub` keeps local development offline.
- `POST /v1/webhooks/alchemy` receives Alchemy Custom Webhook deliveries of Pawfund logs; set `ALCHEMY_WEBHOOK_SIGNING_KEY` and `PAWFUND_ADDRESS` on the API to enable it.
- `go run ./cmd/backfill` replays Pawfund logs with `eth_getLogs` (`DATABASE_URL`, `CHAIN_RPC_URL`, `PAWFUND_ADDRESS`, `PAWFUND_START_BLOCK`; optional `BACKFILL_TO_BLOCK`, `BACKFILL_BLOCK_RANGE`, default `200`) through the same idempotent path as the webhook.
- `make test` runs all non-integration Go tests.
- `make test-integration` starts isolated PostgreSQL/Redis services and runs `integration`-tagged tests.
- `make test-all` runs both suites; `make test-db-down` removes test services.
- `go fmt ./...` formats Go sources; `golangci-lint run` applies the checked-in lint configuration.

## Coding Style & Naming Conventions

Use `gofmt` formatting (tabs for Go indentation) and idiomatic import grouping. Package names are short and lowercase; exported identifiers use `PascalCase`, locals use `camelCase`, and filenames use lowercase snake case, such as `supporter_postgres.go`. Accept `context.Context` at I/O boundaries, wrap errors with operation context and `%w`, and keep HTTP envelopes in `internal/http/httpx`.

## Testing Guidelines

Use Go's `testing` package, `*_test.go` filenames, and `TestXxx` functions. Prefer table-driven cases with descriptive `t.Run` names. Add unit tests beside changed logic and integration coverage for database, Redis, migration, or endpoint behavior. No coverage threshold is enforced; cover success, validation, and failure paths. Integration tests must retain `//go:build integration` and clean shared state between cases.

## Commit & Pull Request Guidelines

Recent history follows Conventional Commits: `feat(auth): ...`, `fix(routes): ...`, `test(integration): ...`, and `chore(compose): ...`. Keep commits focused and use an accurate scope. Pull requests should explain behavior and architectural impact, link relevant issues, list verification commands, and call out new migrations, endpoints, or environment variables. Include example request/response payloads for API changes; screenshots are generally unnecessary.

## Security & Configuration

Copy `.env.example` to `.env`, never commit secrets, and use a random `JWT_SECRET` of at least 32 bytes. Keep SIWE domain, URI, and chain ID aligned with the frontend environment. Treat migrations as append-only once shared.

## Cursor Cloud specific instructions

Cloud Agent boot starts Docker with the `fuse-overlayfs` storage driver, then `postgres`, `minio`, `redis`, and `rabbitmq` from `compose.yml`. When `.env` is missing it is copied from `.env.example`. Boot also creates the `pawfund` MinIO bucket and applies Goose migrations. `cmd/api` listens on `:8080` and `cmd/deployer` on `:8081`, in tmux sessions `pawfund-api` and `pawfund-deployer`. Logs are `/tmp/pawfund-api.log` and `/tmp/pawfund-deployer.log`. Docker commands need `sudo`.

`make test` does not need those services. `make test-integration` starts the Compose `test` profile on Postgres `5433`, Redis `6380`, MinIO `9002`, and RabbitMQ `5673`. `goose` and `golangci-lint` are on `PATH`.
