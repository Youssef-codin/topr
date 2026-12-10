# CLAUDE.md

## Commands

```bash
just run              # start dev server with hot reload (starts Docker deps first)
just build            
just test             
just test-unit        # run unit tests only (no integration tag)
just test-integration # run integration tests (requires Docker)
just lint             
just fmt             
just migrate-up       # run goose migrations
just migrate-create NAME=foo  # create new migration
just sqlc-gen         # regenerate sqlc types after SQL changes
```

Run a single test:
```bash
go test ./internal/auth -run TestVerify -v
go test -tags=integration ./tests/integration -run TestTransfer_ConcurrentReplay -v
```

## Stack

Decided for the v2 rewrite. Do not swap, add a competing library, or drop one of these without asking first.

- Language: Go 1.26
- Router: chi v5 with RequestID, Logger and Recoverer middleware (not net/http ServeMux)
- DB: Postgres via sqlc + pgx v5 (no ORM)
- Migrations: goose (`internal/db/postgresql/migrations`)
- Deploy: AWS Lambda via aws-lambda-go (API, Stripe webhook and scheduler entrypoints)
- Payments: stripe-go v84
- Auth: user comes from the `X-User-Id` header (no jwtauth)
- Cache/rate limiting: none (Redis, httprate-redis and cors were dropped in v2)
- Config: env vars + godotenv
- Logging: log/slog
- Validation: hand-rolled
- Tests: std testing + testify; integration via testcontainers Postgres, behind the `integration` build tag

### Transactions / database

`db.WithTx(ctx, fn)` (`internal/db/db.go`) runs `fn` in a pgx transaction carried by `txCtx`, joining an existing one instead of nesting. Code calls `db.GetDBTX(ctx)`, which uses that transaction if present and the pool otherwise. Only `internal/ledger` writes balances and ledger entries. The design is in `docs/SPEC.md`.

### Testing conventions

Integration tests are in `tests/integration/` and require a Docker-backed Postgres (via testcontainers). They are gated by the `integration` build tag.
