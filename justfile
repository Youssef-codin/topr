# Default: list all recipes
default:
    @just --list

# ── Dev ────────────────────────────────────────────────────────────────────────

[group('dev')]
run: up
    air

[group('dev')]
stripe:
    stripe listen --forward-to localhost:3000/webhook/stripe --events payment_intent.processing,payment_intent.succeeded,payment_intent.canceled,payment_intent.payment_failed

# ── Build ──────────────────────────────────────────────────────────────────────

[group('build')]
build:
    go build -o bin/app ./cmd

# One zip for all three Lambdas (provided.al2023, arm64).
[group('build')]
build-lambda:
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags lambda.norpc -o bin/bootstrap ./cmd
    cd bin && zip -q -FS lambda.zip bootstrap

# ── Test ───────────────────────────────────────────────────────────────────────

[group('test')]
test:
    go test ./...

[group('test')]
testv:
    go test -v ./...

[group('test')]
test-unit:
    go test ./... -run '^Test[^_]+$' -v

[group('test')]
test-integration:
    go test ./... -tags=integration -run '_Integration$' -v -p 1

[group('test')]
coverage:
    mkdir -p docs
    go test -tags=integration -coverprofile=coverage.out -coverpkg=./internal/... ./...
    go tool cover -html=coverage.out -o docs/coverage.html

# ── Code Quality ───────────────────────────────────────────────────────────────

[group('quality')]
fmt:
    gofmt -w .

[group('quality')]
lint:
    golangci-lint run

[group('quality')]
tidy:
    go mod tidy

# ── Docker ─────────────────────────────────────────────────────────────────────

[group('docker')]
up:
    docker compose up -d db

[group('docker')]
down:
    docker compose down db

[group('docker')]
logs *args:
    docker compose logs -f {{args}}

# ── Clean ──────────────────────────────────────────────────────────────────────

[group('clean')]
clean:
    rm -rf bin/ coverage.out tmp/

# ── SQL / Database ───────────────────────────────────────────────────────────

[group('db')]
sqlc-gen:
    sqlc generate

[group('db')]
migrate-up:
    goose up

[group('db')]
migrate-down:
    goose down

[group('db')]
migrate-status:
    goose status

[group('db')]
migrate-create NAME="migration":
    goose create {{NAME}} sql

# ── Setup ─────────────────────────────────────────────────────────────────────

[group('setup')]
setup: tidy sqlc-gen
    @echo "Setup complete!"
