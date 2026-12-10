# Topr

A digital wallet API in Go, inspired by Telda. Users hold a balance in piastres
(1 EGP = 100 piastres), top it up with Stripe, and send money to each other now
or on a schedule.

The design is in [docs/SPEC.md](docs/SPEC.md).

## How it fits together

Topr does not handle sign-up, sessions or rate limits. A gateway and identity
service sit in front of it and forward each request with the user's access token.

One binary runs as three Lambdas over one Postgres database:

| `TOPR_ROLE` | Does | Invoked by | Needs, besides `DB_URL` |
|---|---|---|---|
| `api` | the user-facing API | the gateway | `AUTH_ISSUER`, `AUTH_JWKS_URL`, `STRIPE_SECRET_KEY` |
| `webhook` | credits paid top-ups | Stripe | `STRIPE_WEBHOOK_SECRET` |
| `scheduler` | runs due transfers | EventBridge, every minute | |

Only the ledger (`internal/ledger`) writes balances, and every money move is one
database transaction.

```
cmd/                 entrypoints and the Lambda adapter
internal/
  accounts/          open and search accounts
  auth/              access token verification
  db/                pool, transactions, migrations, sqlc
  httpapi/           routes and handlers
  ledger/            the only balance writer
  payment/           provider interface; stripe/ implements it
  topups/            top-ups and the provider webhook
  transfers/         send, schedule, cancel, run due
tests/integration/   tests against a real Postgres
```

## Running locally

You need Go 1.26+, Docker, [goose](https://github.com/pressly/goose),
[air](https://github.com/air-verse/air), [just](https://github.com/casey/just),
a Stripe test key and a running identity service to issue tokens.

```bash
cp .env.example .env.local     # then fill it in
just up                        # Postgres on localhost:5433
goose -env .env.local up       # migrate
just run                       # http://localhost:3000
just stripe                    # in another terminal: forward webhooks
```

The database from `compose.yaml`, for both `DB_URL` and `GOOSE_DBSTRING`:

```
postgres://joe-arch:password@localhost:5433/topr?sslmode=disable
```

`just stripe` prints the signing secret to use as `STRIPE_WEBHOOK_SECRET`.
Locally, one process serves the API and the webhook and runs the scheduler.

## API

Clients call these through the gateway under `/topr`. First open the `topr`
product in identity, so that the token's audience includes it, then send
`Authorization: Bearer <token>`. The gateway passes the token to Topr in
`X-Access-Token`; calling Topr directly, as in local development, set that header
to the bare token.

| Route | Body or query | |
|---|---|---|
| `POST /accounts` | `{username}` | Open your account. Needed before anything else. |
| `GET /accounts/me` | | Your account and balance. |
| `GET /accounts` | `username`, `cursor`, `limit` | Find accounts by username prefix. |
| `POST /topups` | `{id, amount}` | Returns `client_secret` to pay with Stripe. |
| `GET /topups` | `cursor`, `limit` | |
| `GET /topups/{id}` | | |
| `POST /transfers` | `{id, to, amount, note?, scheduled_at?}` | `to` is an account id. |
| `GET /transfers` | `cursor`, `limit` | Sent and received. |
| `GET /transfers/{id}` | | |
| `DELETE /transfers/{id}` | | Cancel a pending scheduled transfer. |
| `GET /healthx` | | No token needed. |

- Amounts are whole piastres. The smallest top-up is 1000.
- A username is 3–30 characters of `a-z`, `0-9` and `_`, and cannot be changed.
- `id` is a UUIDv7 the client generates. Retrying with the same id is safe and
  returns the stored result.
- A transfer without enough funds succeeds as a request and has status `failed`.
- A top-up is credited when Stripe's webhook arrives, not when the client pays.
- `scheduled_at` is an RFC 3339 time in the future.
- Lists return `{items, next_cursor}`, 20 items by default and at most 100.
- Errors are `{"error": "..."}`. Errors from the gateway are `{"message": "..."}`.

## Testing

```bash
just test                                         # unit tests
go test -race -tags=integration ./...             # everything; needs Docker
sqlc diff                                         # generated code is current
```

No test calls Stripe or identity.

## Deploying

`just build-lambda` writes `bin/lambda.zip` for the `provided.al2023` runtime on
arm64. Upload it to three functions and set each one's `TOPR_ROLE` and variables
from the table above. Run the migrations against the database yourself.

- **api:** a function URL with `AWS_IAM` auth that only the gateway may invoke.
- **webhook:** a public function URL. In Stripe, point an endpoint at
  `<url>/webhook/stripe` for `payment_intent.processing`, `.succeeded`,
  `.canceled` and `.payment_failed`.
- **scheduler:** an EventBridge rule with `rate(1 minute)`.

There are no infrastructure templates. `deploy.sh` and `Dockerfile` predate the
rewrite and do not deploy this.
