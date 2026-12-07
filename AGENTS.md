# Repository Guidelines

## Project Structure

This Go Telegram bot tracks debts in PostgreSQL. `cmd/main.go` starts the bot. Register Telegram commands in `internal/server/server.go`, implement their handlers in `internal/server/handlers.go`, and update the command examples in `readme.md` when their behavior changes.

`internal/model/` owns debt state and transitions. `internal/repository/` handles persistence, with SQL in `sql_queries.go`. Keep schema changes aligned with `migrations/init_table.sql`. The database pool and logger live in `pkg/postgres/` and `pkg/logger/`.

## Build and Local Development

Use Go 1.22.2 or newer. From the repository root, run `go build -o /tmp/debt-bot ./cmd` to compile the bot or `go vet ./...` to check all packages.

For a local Compose run, copy `env.example` to `.env` and set `TELEGRAM_TOKEN` and `POSTGRES_PASSWORD`. Compose supplies the PostgreSQL client settings for `bot_postgres`. Set `PG_CONNECT_STRING` in the environment to supply a custom connection string. Keep credentials out of commits.

1. `docker compose up -d --wait bot_postgres` starts PostgreSQL and waits for readiness.
2. `docker compose exec -T bot_postgres psql -U postgres -d postgres < migrations/init_table.sql` creates the debt table and index. Use the same database in the bot’s connection string.
3. `docker compose up --build bot` builds the image and starts Telegram polling.

## Coding Style and Tests

Format changed Go files with `gofmt -w`. Use tabs for indentation, lowercase package names, and Go mixed-case identifiers such as `createDebt` and `NewDebt`. Use snake_case for SQL columns and their matching struct tags.

Use Go’s `testing` package and place `*_test.go` files beside the code they exercise. For example, test debt transitions in `internal/model/debt_test.go` with `TestDebtSetPaid`. Run `go test ./...` from the root. The repository currently has no test files or coverage threshold. Tests in `internal/server` run its package initializer, which reads `/config.yaml` and initializes the Telegram client.

## Commits and Pull Requests

Any change should be made in a separate branch from main, named feature/<brief description>. You cannot commit anything yourself — this is done by the user. Before informing the user that work on the feature is complete, call the sub‑agent once for a code review of the changes and address their comments.
