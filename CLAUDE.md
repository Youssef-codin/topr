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

### Transactions / database

`db.WithTx(ctx, fn)` (`internal/db/db.go`) runs `fn` in a pgx transaction carried by `txCtx`, joining an existing one instead of nesting. Code calls `db.GetDBTX(ctx)`, which uses that transaction if present and the pool otherwise. Only `internal/ledger` writes balances and ledger entries. The design is in `docs/SPEC.md`.

### Testing conventions

Integration tests are in `tests/integration/` and require a Docker-backed Postgres (via testcontainers). They are gated by the `integration` build tag.
