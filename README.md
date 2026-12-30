<p align="center">
  <img src="docs/assets/banner.svg" alt="topr: the wallet API and its ledger, in Go" width="100%">
</p>

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-007D9C?style=flat-square&logo=go&logoColor=white">
  <img alt="PostgreSQL" src="https://img.shields.io/badge/PostgreSQL-4169E1?style=flat-square&logo=postgresql&logoColor=white">
  <img alt="sqlc" src="https://img.shields.io/badge/sqlc-0C0D0F?style=flat-square">
  <img alt="AWS Lambda" src="https://img.shields.io/badge/AWS%20Lambda-C2570C?style=flat-square">
  <img alt="EventBridge" src="https://img.shields.io/badge/EventBridge-BE185D?style=flat-square">
  <img alt="Stripe" src="https://img.shields.io/badge/Stripe-635BFF?style=flat-square&logo=stripe&logoColor=white">
  <img alt="Terraform" src="https://img.shields.io/badge/Terraform-844FBA?style=flat-square&logo=terraform&logoColor=white">
  <img alt="Docker" src="https://img.shields.io/badge/Docker-1D63ED?style=flat-square&logo=docker&logoColor=white">
</p>

<p align="center">
  <a href="https://topr.portl.software"><strong>Try it live</strong></a> ·
  <a href="#how-it-fits-together">How it fits together</a> ·
  <a href="#running-locally">Run locally</a> ·
  <a href="#api">API</a> ·
  <a href="#testing">Testing</a> ·
  <a href="#deploying">Deploying</a> ·
  <a href="https://github.com/Youssef-codin/topr-web">Frontend</a>
</p>

# Topr

A digital wallet API in Go, inspired by Telda. Users hold a balance in piastres
(1 EGP = 100 piastres), top it up with Stripe, and send money to each other now
or on a schedule.

- **One balance writer.** Only the ledger changes a balance. Each move is one database transaction, with entries that sum to zero.
- **Safe to retry.** The client picks each top-up's and transfer's id, so sending the same request twice moves money once.
- **Paid means paid.** A top-up is credited when Stripe's signed webhook arrives, not when the browser says so.

| Read | For |
|---|---|
| [Spec](docs/SPEC.md) | the design, and why it is this way |
| [topr-web](https://github.com/Youssef-codin/topr-web) | the web app |
| [portl](https://github.com/Youssef-codin/portl) | sign-in, and the gateway in front of Topr |
| [Infrastructure](infra/) | the cloud side, in Terraform |

## How it fits together

```mermaid
flowchart LR
    web[topr-web] --> portl[portl gateway]
    portl -- X-User-Id --> api[api Lambda]
    stripe[Stripe] -- signed events --> webhook[webhook Lambda]
    clock["EventBridge<br/>:00 and :30"] --> scheduler[scheduler Lambda]
    api --> db[(Postgres)]
    webhook --> db
    scheduler --> db
```

Topr does not handle sign-up, login, sessions or rate limits. A gateway and
identity service sit in front of it, check who the user is and name them to Topr
in `X-User-Id`. Topr verifies nothing itself and decides only what that user may
do.

One binary runs as three Lambdas over one Postgres database:

| `TOPR_ROLE` | Does | Invoked by | Needs, besides `DB_URL` |
|---|---|---|---|
| `api` | the user-facing API | the gateway | `STRIPE_SECRET_KEY` |
| `webhook` | credits paid top-ups | Stripe | `STRIPE_WEBHOOK_SECRET` |
| `scheduler` | runs due transfers | EventBridge, at :00 and :30 | |

Only the ledger (`internal/ledger`) writes balances, and every money move is one
database transaction.

```
cmd/                 entrypoints and the Lambda adapter
internal/
  accounts/          open and search accounts
  auth/              the caller, from X-User-Id
  db/                pool, transactions, migrations, sqlc
  httpapi/           routes and handlers
  demo/              resets the shared demo account's balance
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
call these through the gateway under `/pay` with `Authorization: Bearer <token>`.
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
| `POST /demo/reset` | | Put the demo account's balance back. 403 for anyone else. |
| `GET /healthx` | | No user needed. |

- Amounts are whole piastres. The smallest top-up is 1000.
- A username is 3–30 characters of `a-z`, `0-9` and `_`, and cannot be changed.
- `id` is a UUIDv7 the client generates. Retrying with the same id is safe and
  returns the stored result.
- Transfers carry `from_username` and `to_username` beside the account ids.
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

The cloud side is Terraform, in [`infra/`](infra/): the three functions, their
URLs and roles, the scheduler's EventBridge rule, and topr-web's Cloudflare Pages
project and domain. It goes up after portl's `core`, whose gateway user it names.

You need Terraform 1.10 or later, the AWS CLI signed in to the account the gateway
signs for, a Cloudflare API token as `CLOUDFLARE_API_TOKEN` (Cloudflare Pages
edit on the account), and a Postgres database for `DB_URL`. Run the migrations against it yourself.

```bash
just build-lambda                                   # bin/lambda.zip, which Terraform uploads
cd infra
cp backend.hcl.example backend.hcl                  # portl's state bucket is fine
cp terraform.tfvars.example terraform.tfvars        # fill it in
terraform init -backend-config=backend.hcl
terraform plan -out=plan                            # read it first
terraform apply plan
```

**The state and saved plans hold secrets**: `DB_URL` and both Stripe keys, which
are also the functions' environment. Keep the bucket private.

After the first apply:

1. **Stripe:** add an endpoint at `<webhook_url>webhook/stripe` for
   `payment_intent.processing`, `.succeeded`, `.canceled` and
   `.payment_failed`. Put its signing secret in `stripe_webhook_secret` and apply
   again.
2. **portl:** add `api_function_arn` to `product_function_arns` in its `core`
   and apply there. Set the gateway's `TOPR_URL` to `api_url` and identity's
   `TOPR_WEB_ORIGIN` to `web_origin`.
3. **topr-web:** build with `VITE_API_URL=https://accounts.<your domain>/pay` and
   deploy. At the domain's DNS host, add a CNAME for `web_hostname` pointing at
   `web_cname`.

To ship new code, run `just build-lambda` and plan and apply again.

### Who may invoke the API

The `api` function believes any `X-User-Id`, so anyone who can invoke it can act
as any user. Its function URL is `AWS_IAM`, and its policy grants
`lambda:InvokeFunctionUrl` and `lambda:InvokeFunction` to
`gateway_principal_arn` only. Never give it `NONE` auth.

Principals in the same account with a broad IAM policy can invoke it too,
whatever the function's policy says, so check who has Lambda invoke rights there.

### The webhook stays public

Stripe cannot sign AWS requests. Its own signature on each event is the check,
and that function serves nothing else.

### The web app's domain

topr-web must be on the gateway's site (`topr.example.com` beside
`accounts.example.com`): the session cookie is `SameSite=Lax`, so a page on another
site, such as `*.workers.dev`, cannot get tokens. The gateway answers CORS for
that origin once it is `TOPR_WEB_ORIGIN`.

### Database compute

Each scheduler tick wakes the database. Neon's Free plan suspends a compute after 5
idle minutes and allows 100 CU-hours a month. By arithmetic, at 0.25 CU: a tick
every 30 minutes uses about 30 before any traffic, and one every minute never lets
it sleep, about 180. The ticks are at :00 and :30 because those are the only times
topr-web offers; `scheduler_schedule` changes them.
