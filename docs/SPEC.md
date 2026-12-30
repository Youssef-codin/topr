# Topr architecture spec

_Rewrite design as of 28 Nov 2026. Source: https://claude.ai/artifact/MATjwK6sqPLyasbSBS2cEE_

A modular Go monolith on Lambda behind a Hono gateway. Modules own jobs, not tables. Only the ledger writes balances, and every money move is one Postgres transaction.

## 1. System map

```
Client app (web/mobile) ──HTTPS──▶ Hono gateway (Heroku; better-auth, rate limit)
Client app ──pays with client_secret──▶ Stripe

Hono ──X-User-Id (SigV4)──▶ API Lambda (function URL, AWS_IAM)
Stripe ──payment_intent.*──▶ Webhook Lambda (public URL)
EventBridge at :00 and :30 ──tick──▶ Scheduler Lambda (RunDue())

All three Lambdas import the same Go modules (same binary):
  Accounts · Transfers · Top-ups · Providers (Stripe now, Paymob later) · Ledger (only balance writer)

Go modules ──one tx per money move──▶ Postgres (accounts, ledger_entries, transfers, topups)
```

- Three Lambdas share one Go codebase.
- The API Lambda is reachable only from Hono.
- The webhook Lambda is public; Stripe's signature check guards it.
- No Redis. Rate limiting and other edge concerns live in the Hono gateway, not in Go.
- Only the ledger writes `accounts.balance` and `ledger_entries`. Every other module owns its own table and uses its own narrow set of sqlc queries.

## 2. Top-up flow

| # | From → To | Action |
|---|-----------|--------|
| 1 | Client → Hono | `POST /topups {id, amount}` |
| 2 | Hono → API Lambda | forward + `X-User-Id` |
| 3 | API Lambda → Postgres | `INSERT` pending top-up |
| 4 | API Lambda → Stripe | create PaymentIntent, `Idempotency-Key` = top-up id |
| 5 | Stripe → API Lambda | intent id + `client_secret` |
| 6 | API Lambda → Postgres | save intent id |
| 7 | API Lambda → Client | `client_secret` |
| 8 | Client → Stripe | confirm payment (card) |
| 9 | Stripe → Webhook Lambda | `succeeded`; verify signature, `ParseEvent` |
| 10 | Webhook Lambda → Postgres | guarded `UPDATE` (**tx start**) |
| 11 | Webhook Lambda → Postgres | `Ledger.Move(clearing → user)` |
| 12 | Webhook Lambda → Postgres | `COMMIT` (**tx end**) |
| 13 | Webhook Lambda → Stripe | `200 OK` |

- The top-up id is the client's UUIDv7 and doubles as Stripe's Idempotency-Key, so a retried request returns the same row and PaymentIntent.
- The credit (steps 10–12) is one transaction.
- A guarded update that matches zero rows means it's already credited: return 200 and do nothing.
- The amount comes from our row, not the webhook.

## 3. Transfers: send now, schedule, cancel

```
POST /transfers ─▶ Insert (ON CONFLICT (id) → replay) ─▶ scheduled_at?
                     │                                    ├─ empty ─▶ Execute(id): claim pending → Ledger.Move → completed | failed
                     │  [all of the above is ONE tx]      └─ set ───▶ stays pending
DELETE /transfers/{id} ─▶ cancel pending → cancelled
EventBridge tick ─▶ RunDue(): claim 1 due row (FOR UPDATE SKIP LOCKED) ─▶ same Execute, one tx per transfer
```

- Send-now inserts and executes in one transaction, so a row never sits unattempted.
- Scheduled transfers stay pending until a tick claims them.
- Cancel and Execute race safely: the row lock decides and the loser updates zero rows.
- Insufficient funds marks the transfer `failed` in the same transaction.
- A due transfer that errors unexpectedly stays pending. `RunDue` skips it for the rest of that run and the next tick retries it.
- Replaying the same id returns the stored result.

## 4. Status lifecycles

### Transfers

| From | To | Trigger | Moves money |
|------|----|---------|-------------|
| pending | completed | Execute, Move succeeded | yes |
| pending | failed | Execute, `insufficient_funds` (now or when due) | no |
| pending | cancelled | Cancel by sender, scheduled only | no |

### Top-ups

| From | To | Trigger | Moves money |
|------|----|---------|-------------|
| pending | processing | provider reports processing | no |
| processing | succeeded | credit: `Move(clearing → user)` | yes |
| pending | succeeded | credit: `Move(clearing → user)` | yes |
| pending | canceled | canceled | no |
| processing | canceled | canceled | no |
| pending | expired | never paid | no |
| pending | pending | `payment_failed` keeps it pending | no |

- Every transition is a guarded `UPDATE … WHERE status = …`; only `completed` / `succeeded` move money.
- `processing` only mirrors what Stripe or Paymob reports, for the user's benefit. It never moves money.

## 5. Decisions (locked)

- **Shape** — Modular monolith. Modules own jobs, not tables. Rules in Go; database constraints as the safety net.
- **Auth** — Hono + better-auth (shared identity service) own sign-up, login, sessions, tokens, routing and rate limiting. Hono checks the token and sends `X-User-Id`. Go takes the user from that header (identity's `usr_…` id, stored as `accounts.user_id`), trusts no other header about who the user is, and rejects a request without it. It verifies no token, so this is only as safe as the network rule. What a user may do is still checked in Go. Go does no rate limiting, throttling or other gateway concerns.
- **No Redis** — No Redis/Upstash anywhere. No caches in front of Postgres; Postgres is the only store. The current `internal/db/redisDb` caches, Redis-backed rate limiting and the Redis service in compose/tests all go.
- **Network** — The API Lambda's function URL is `AWS_IAM`, with invoke (`lambda:InvokeFunctionUrl` and `lambda:InvokeFunction`) granted only to Hono's AWS identity. Webhook Lambda has a public URL. EventBridge invokes the scheduler Lambda at :00 and :30, the only times topr-web offers, so the database can sleep between ticks. A transfer scheduled through the API for another time runs at the next tick.
- **accounts** — `id` (v7), `user_id` (identity, unique), `username` (picked by the user when opening the account: 3–30 of `a-z 0-9 _`, unique, immutable), `provider` (set instead of `user_id` on clearing accounts), `balance` (`CHECK ≥ 0`, piastres), `created_at`. One clearing account per payment provider (seeded: `stripe_clearing`), and `demo_clearing` for demo resets; only clearing accounts may go negative.
- **Open account** — Idempotent through `ON CONFLICT (user_id)`. The client first opens the `topr` product in identity, so that Hono lets its requests through.
- **Search** — By username prefix over Topr accounts only. No email search.
- **Identity events** — Topr does not subscribe to them; usernames are its own.
- **Ledger** — `Move(txCtx, from, to, amount, ref)` is the only balance writer. Guarded debit, then credit, then entries that sum to zero. Never starts its own transaction.
- **Transactions** — Via `txCtx`. Rewrite `StartTx` so it doesn't nest, use a `WithTx` helper, and always check commit errors.
- **Top-ups** — Minimum 1000 piastres. Client UUIDv7 serves as both the row id and the Stripe Idempotency-Key. Guarded status update, no `processed_events` table for now. `payment_failed` is not final.
- **Transfers** — One table with `scheduled_at` and one `Execute`. Client UUIDv7 key, scoped to the sender; a replay returns the stored result. Insufficient funds stores the transfer as `failed`, both now and when due. Cancel only applies to pending scheduled transfers.
- **Demo account** — `rich` is shared by everyone who presses "Try the demo". topr-web calls `POST /demo/reset` on each demo visit, which moves the difference between its balance and EGP 1,216,025 from or to `demo_clearing` (ref type `demo_reset`). History and scheduled transfers stay.
- **Pagination** — Cursor-based on `GET /transfers`, `GET /topups` and account search. UUIDv7 ids sort by creation time, so the cursor is just the last id: `WHERE id < $cursor ORDER BY id DESC LIMIT $n`. Default 20, max 100. Responses are `{items, next_cursor}`. Transfers lists sent and received (`from_account = me OR to_account = me`), with an index on each column paired with `id`. Search pages by `username`, since that's the order it sorts in.
- **Out of scope** — Paymob, AI analytics, editing scheduled transfers, notifications, withdrawals.
