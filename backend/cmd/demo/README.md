# QuickBite Application Reference

This is the Go/PostgreSQL application deployed at [quikbite-evolved.onrender.com](https://quikbite-evolved.onrender.com/). The original Go/MongoDB API and React applications are independent of this module.

## Configuration

Create a git-ignored `.env` file in this directory for local development, or set the same values in the hosting environment. Use a separate managed PostgreSQL database and synthetic orders.

| Variable | Purpose |
| --- | --- |
| `DATABASE_URL` | PostgreSQL URL with `sslmode=verify-full` |
| `DATABASE_TEST_URL` | Optional separate disposable test database |
| `GOOGLE_CLIENT_ID` | Google OAuth web client ID |
| `GOOGLE_CLIENT_SECRET` | Google OAuth web client secret |
| `QUICKBITE_BASE_URL` | Application origin, e.g. `http://localhost:8080` locally |
| `QUICKBITE_ADMIN_EMAILS` | Comma-separated allowlist of verified staff emails |
| `PORT` | HTTP port (defaults to 8080 locally; injected by Render) |

Register the exact Google redirect URI that matches the application origin, followed by `/auth/google/callback`. The deployed redirect is `https://quikbite-evolved.onrender.com/auth/google/callback`. Use the basic `openid email profile` scopes.

The app validates the Google ID token, verifies email and manages a seven-day revocable session. Session tokens are hashed in PostgreSQL; production cookies are HTTPS-only, HTTP-only and SameSite=Lax. Server-side authorization checks the account role and ownership before protected mutations. Without OAuth credentials, the application refuses protected access.

```bash
go mod download
go run .
```

The service applies migrations in filename order under a transaction and advisory lock. New databases receive synthetic inventory and courier records. The current schema contains four distinct menu dishes, each with independently tracked stock.

## Application endpoints

All state-changing requests use POST. Dashboard requests require a valid session; staff controls are authorized on the server.

| Method and path | Purpose | Access |
| --- | --- | --- |
| GET `/` | Customer storefront and permitted dashboard | Signed in |
| GET `/auth/google` | Start Google sign-in | Public |
| GET `/auth/google/callback` | Complete Google sign-in | Public |
| POST `/auth/logout` | Revoke session | Signed in |
| GET `/privacy` | Privacy information | Public |
| GET `/healthz` | HTTP liveness | Public |
| GET `/readyz` | Database readiness | Public |
| POST `/checkout` | Validate cart, reserve stock, create order | Signed in |
| POST `/advance` | Advance order lifecycle; customer can cancel their confirmed order | Authorized account |
| POST `/capacity` | Change kitchen station capacity | Staff |
| POST `/courier` | Update simulated courier availability | Staff |
| POST `/refund` | Simulate partial refund | Staff |
| POST `/replay-payment` | Replay capture callback without double charging | Staff |
| POST `/schedule` | Schedule a future meal | Signed in |
| POST `/recurring` | Create a daily or weekly rule | Signed in |
| POST `/group` | Create a group order | Signed in |
| POST `/contribute` | Update the organizer's group contribution | Authorized account |
| POST `/cancel-plan` | Cancel pending booking, group or recurrence | Authorized account |
| POST `/scheduler` | Release due work | Staff |
| POST `/inventory` | Restock or record waste for a specific dish | Staff |

## Data and consistency

The central tables represent orders, order items, dish inventory, order events, couriers, assignments, ETA estimates, payment events, ledger entries, future orders, recurring rules, group orders and participants, accounts and sessions.

A checkout transaction validates the canonical cart, locks the inventory coordination row, checks every dish's availability, reserves stock, persists the order and its item quantities, records stock and order movements, captures the simulated payment and updates the ETA. The entire operation commits together.

The inventory dashboard compares individual dish balances against their movement journal, the aggregate inventory against its journal, and the sum of dish balances against the aggregate. The dish inventory migration preserves historical reservations and consumption while introducing separate opening balances. For the earlier single-stock release, existing available portions and waste belong to the original paneer bowl; the additional three dishes receive five synthetic portions each.

| Event | Available | Reserved | Consumed | Waste |
| --- | --- | --- | --- | --- |
| Checkout | Decrease | Increase | Unchanged | Unchanged |
| Cancel before preparation | Increase | Decrease | Unchanged | Unchanged |
| Start preparation | Unchanged | Decrease | Increase | Unchanged |
| Restock | Increase | Unchanged | Unchanged | Unchanged |
| Record waste | Decrease | Unchanged | Unchanged | Increase |

Unique request keys, account-scoped checkout idempotency and database constraints protect against repeated operations and overselling. Payment events are recorded with two balancing ledger entries; reconciliation reports discrepancies without contacting a payment provider.

## Demonstration scenarios

1. **Order:** Add two different dishes with different spice levels, place the order, check that only those dishes' stock decreases, then cancel before preparation. Verify that both stocks return and the simulated refund equals the capture.
2. **Kitchen:** Set one preparation station, place two orders, and start the oldest one. A second start is rejected while the station is busy.
3. **Dispatch:** Mark a prepared order ready, then take the assigned courier offline before pickup. Verify reassignment to an eligible courier, simulate pickup and delivery, and inspect the ETA.
4. **Finance:** Replay a captured payment event and confirm the ledger does not double-count it. Use an eligible delivered order to simulate a partial refund.
5. **Planning:** Create a scheduled paneer-bowl order, a recurring rule or a group order. Add fictional group participants and run the scheduler when eligible. Future orders check stock and payment at release; group orders consolidate into one organizer-paid order.
6. **Inventory:** Restock a specific dish, record waste only from its unreserved stock, and confirm the journal reports zero mismatches.

## Tests

```bash
go test -v ./...
go vet ./...
go build .
```

Set `DATABASE_TEST_URL` to a dedicated synthetic Neon test database with TLS certificate verification to enable database integration tests. Each test creates an isolated schema and removes it during cleanup. Do not use the application database as the test target.

Test coverage includes validation, cart normalization, server-rendered templates, transition rules, ETA calculations, protected routes, scoped idempotency, database concurrency, persistence, account isolation, dish-level reservations, cancellation, consumption and finance reconciliation. Database-dependent tests skip when the separate test URL is absent.

## Deployment

The current Render web service uses the `quickbite-auth` branch, a Free instance, the Go runtime and the following configuration:

| Setting | Value |
| --- | --- |
| Root directory | `backend/cmd/demo` |
| Build command | `go build -o quickbite .` |
| Start command | `./quickbite` |
| Health check | `/healthz` |
| Base URL | `https://quikbite-evolved.onrender.com` |

Set database and OAuth variables in Render's environment settings, not in Git. The app uses the existing managed Neon database. Deployments are triggered from the existing service dashboard. Runtime logs record safe operation identifiers, status transitions and database error classifications without printing credentials.

The hosting and database free tiers can suspend or scale down idle workloads, so the first request after inactivity may be slower. No background worker or paid service is required. Do not upgrade plans or enable billing without reviewing limits and cost.

### Backup and export

Use the managed database's built-in restore or export options where available. For a portable logical backup, use PostgreSQL's client tools from a trusted environment; this does not require running a local PostgreSQL server.

```bash
pg_dump --format=custom --file=quickbite.backup "$DATABASE_URL"
```

Keep the SQL connection value in a protected environment variable, not a committed command or shell history. Store backups privately because they may contain verified user emails, session records and order history. Validate restore into a separate synthetic database before any production recovery. Never commit database dumps.

## Limitations

The application represents one kitchen and location. Payments, routes and physical milestones are simulated. Scheduled and recurring jobs are released manually; they do not depend on an always-running service. Google OAuth is in testing mode and email OTP is not enabled. Ingredient recipes, stock expiry, real checkout payments and GPS tracking are not part of this release.
