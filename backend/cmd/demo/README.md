# QuickBite standalone demo

This separate Go module leaves the existing MongoDB API and React applications unchanged. It serves the customer checkout and operations board together.

## Run

Create a free Neon database dedicated to this demo. Set `DATABASE_URL` in the environment using its direct PostgreSQL connection URL with `sslmode=verify-full` (do not publish credentials). The database is initialized with schema migrations and ten synthetic bowls on startup. Run `go run .` from this directory, then open `http://localhost:8080`.

## Test

`go test -v ./...` runs fast unit tests. Set `DATABASE_TEST_URL` to a separate disposable Neon test database with the same TLS settings to run real integration tests. The tests create and remove uniquely named isolated schemas; never point them at the demo database. `go vet ./...` checks the module.

## Deploy

Render Hobby: new Web Service, Free instance, repository branch containing this directory, root directory `backend/cmd/demo`, native Go runtime, build `go build -o quickbite .`, start `./quickbite`, health check `/healthz`. Set `DATABASE_URL` in Render environment settings. No payment method, paid add-ons, or custom domain needed. `/readyz` checks database connectivity. The demo logs safe identifiers and status changes. Free hosting can sleep; checkout works when awake.

Only synthetic shared data is displayed, and the operator controls are public demo controls, not production authorization. Payments and deliveries are simulations. Each order's reservation is consumed when preparation starts, or released on cancellation before preparation. When inventory is consumed, the demo needs an explicit operator restock outside this slice.

## Demo the first two features

1. Set kitchen capacity to one, then checkout two one-portion orders. The second has a later preparation promise.
2. Start the oldest order. A second start is rejected while the station is busy.
3. Mark the first order ready. The nearest available courier is assigned automatically.
4. Take that courier offline before pickup. The assignment is revoked and another available courier takes the order.
5. Simulate pickup and delivery. The courier becomes available again; any ready waiting order can be assigned.

The capacity estimate is a deterministic FIFO lane simulation. Operating hours, real route calculation, batching, autonomous timed pickup and live drivers are deferred. The time estimates use synthetic durations; operator clicks advance physical milestones. The database records assignment history and enforces a maximum of one active order per courier and one active courier per order.

## Demo ETA and finance

The arrival interval updates on checkout, kitchen capacity changes, readiness, assignment, pickup and courier availability. Historical estimates and delivery milestones remain in the database. The dashboard compares the latest prediction with recorded delivery time; accelerated manual milestones are not real-world validation.

Checkout records a successful simulated provider capture and two balancing ledger entries in one transaction. Replay the capture callback to demonstrate deduplication. Cancel before preparation for an automatic complete refund, or issue a partial refund after delivery. The dashboard verifies provider events against their ledger entries; it does not contact a real provider or process real money. No card information is collected.

## Demo future orders and waste

Schedule portions in a future hour (a synthetic limit of ten portions per station per hour); the booking does not reserve physical stock or charge until release. Create a group, add fictional participants, then use the scheduler to advance eligibility beyond cutoff. Groups are frozen on cutoff and consolidated into a single organizer-paid simulated order. Daily/weekly recurring rules create one distinct occurrence per eligible tick. A failed availability check records an unavailable plan without charging or reserving stock. Cancel pending bookings or stop future recurrences.

Restock available portions or mark unreserved portions as waste. Every stock adjustment, order reservation, release and consumption creates a movement record; the inventory panel compares the movement totals against the balance. Expiry-aware suggestions and ingredient recipes are deferred. The scheduler runs manually on demand rather than depending on always-on compute.

## Google sign-in (account-enabled release)

Create a Google Cloud OAuth **Web application** client with the basic `openid email profile` scopes. For the existing Render URL, register `https://quikbite-evolved.onrender.com/auth/google/callback` as the exact authorized redirect URI. Set `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `QUICKBITE_BASE_URL=https://quikbite-evolved.onrender.com` and `QUICKBITE_ADMIN_EMAILS` (comma-separated verified staff emails) as Render environment variables, never in Git. For localhost, register `http://localhost:8080/auth/google/callback` and set the matching base URL.

The application refuses anonymous mutations and does not expose staff data to customer accounts. Sessions are hashed, revocable and expire after seven days. Existing synthetic orders have no account owner and are staff-only. Customer-created scheduled and recurring orders retain their owner after release. Group contributions are managed by the organizer within the synthetic demo. Email OTP is not enabled in this release: it needs a verified transactional email setup, and no paid service is assumed.
