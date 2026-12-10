# Topr

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go)](https://go.dev/)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-336791?style=flat&logo=postgresql)](https://www.postgresql.org/)
[![AWS Lambda](https://img.shields.io/badge/AWS-Lambda-FF9900?style=flat&logo=awslambda)](https://aws.amazon.com/lambda/)
[![Stripe](https://img.shields.io/badge/Stripe-payments-635BFF?style=flat&logo=stripe)](https://stripe.com/)
[![Docker](https://img.shields.io/badge/Docker-24+-2496ED?style=flat&logo=docker)](https://www.docker.com/)

**Frontend:** [topr-web](https://github.com/Youssef-codin/topr-web)

A digital wallet API in Go, inspired by Telda. Users hold a balance in piastres
(1 EGP = 100 piastres), top it up with Stripe, and send money to each other now
or on a schedule.

The design is in [docs/SPEC.md](docs/SPEC.md).

## How it fits together

Topr does not handle sign-up, login, sessions or rate limits. A gateway and
identity service sit in front of it, check who the user is and name them to Topr
in `X-User-Id`. Topr verifies nothing itself and decides only what that user may
do.

One binary runs as three Lambdas over one Postgres database:

| `TOPR_ROLE` | Does | Invoked by | Needs, besides `DB_URL` |
|---|---|---|---|
| `api` | the user-facing API | the gateway | `STRIPE_SECRET_KEY` |
| `webhook` | credits paid top-ups | Stripe | `STRIPE_WEBHOOK_SECRET` |
| `scheduler` | runs due transfers | EventBridge, every minute | |

Only the ledger (`internal/ledger`) writes balances, and every money move is one
database transaction.

```
cmd/                 entrypoints and the Lambda adapter
internal/
  accounts/          open and search accounts
  auth/              the caller, from X-User-Id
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
[air](https://github.com/air-verse/air), [just](https://github.com/casey/just)
and a Stripe test key.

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

There is no gateway locally, so name the user yourself:

```bash
curl -H 'X-User-Id: usr_dev' -d '{"username":"dev"}' http://localhost:3000/accounts
```

**Keep the local server local.** It believes any `X-User-Id`, so whoever can reach
it can act as any user. It listens on `127.0.0.1` only. Do not put a tunnel, port
forward or reverse proxy in front of it; `just stripe` needs none.

## API

Clients log in through identity at `/auth/*`, open the `topr` product there, and
call these through the gateway under `/topr` with `Authorization: Bearer <token>`.
The gateway checks the token and calls Topr with `X-User-Id`. A request without
that header gets 403.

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
| `GET /healthx` | | No user needed. |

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

No test calls Stripe.

## Deploying

`just build-lambda` writes `bin/lambda.zip` for the `provided.al2023` runtime on
arm64. Upload it to three functions and set each one's `TOPR_ROLE` and variables
from the table above. Run the migrations against the database yourself.

- **api:** a function URL with `AWS_IAM` auth that only the gateway may invoke
  (below).
- **webhook:** a public function URL (below). In Stripe, point an endpoint at
  `<url>/webhook/stripe` for `payment_intent.processing`, `.succeeded`,
  `.canceled` and `.payment_failed`.
- **scheduler:** an EventBridge rule with `rate(1 minute)`. No function URL.

### Who may invoke the API

Anyone who can invoke the `api` function can act as any user, so this is the only
thing protecting accounts. Never give it `NONE` auth.

A function URL needs both `lambda:InvokeFunctionUrl` and
`lambda:InvokeFunction`. Grant them to the gateway's IAM principal (ask the
gateway's operator for the ARN) and to nobody else:

```bash
aws lambda create-function-url-config --function-name <api-function> --auth-type AWS_IAM
aws lambda add-permission --function-name <api-function> \
    --statement-id portl-gateway-url --action lambda:InvokeFunctionUrl \
    --principal <gateway-arn> --function-url-auth-type AWS_IAM
aws lambda add-permission --function-name <api-function> \
    --statement-id portl-gateway-invoke --action lambda:InvokeFunction \
    --principal <gateway-arn> --invoked-via-function-url
```

The gateway's IAM policy must allow the same two actions on this function, which
is required if it is in another AWS account. Principals in your own account with a
broad IAM policy can invoke it too, whatever the function's policy says, so check
who has Lambda invoke rights there. The gateway's relay needs no grant, as Topr
takes no user events.

### The webhook stays public

Stripe cannot sign AWS requests. Its own signature on each event is the check, and
this function serves nothing else.

```bash
aws lambda create-function-url-config --function-name <webhook-function> --auth-type NONE
aws lambda add-permission --function-name <webhook-function> \
    --statement-id webhook-public-url --action lambda:InvokeFunctionUrl \
    --principal '*' --function-url-auth-type NONE
aws lambda add-permission --function-name <webhook-function> \
    --statement-id webhook-public-invoke --action lambda:InvokeFunction \
    --principal '*' --invoked-via-function-url
```

There are no infrastructure templates.
