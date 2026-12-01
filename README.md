# QuickBite

QuickBite is an Indian food-ordering and fulfillment platform that connects a customer storefront with kitchen operations, dispatch, inventory and finance. It demonstrates how a food delivery system handles orders beyond checkout, including stock reservation, kitchen capacity, estimated delivery times and reliable payment accounting.

**Live application:** [quikbite-evolved.onrender.com](https://quikbite-evolved.onrender.com/)

The current release uses Google sign-in. Access is limited to approved Google OAuth test users while consent-screen publishing is pending. All payments and courier activity are simulated.

## Features

- **Customer storefront:** Indian menu, mixed-dish cart, spice customization, rupee pricing, order tracking and cancellation.
- **Kitchen operations:** FIFO preparation queue, configurable station capacity and capacity-aware preparation promises.
- **Dispatch:** simulated courier assignment, pickup, delivery and reassignment when a courier goes offline before pickup.
- **Delivery estimates:** dynamically updated ETA intervals with recorded predictions and delivery-time evaluation.
- **Payments:** simulated capture and refund events, idempotent callback replay and a balanced ledger with reconciliation.
- **Plan ahead:** scheduled, recurring and organizer-paid group orders with capacity reservation and manual release.
- **Dish-wise inventory:** independent available, reserved, consumed and waste counts, restocking, stock movement history and reconciliation.
- **Authentication:** verified Google identity, revocable sessions, customer-owned orders and staff-only operations.

## Technology stack

| Layer | Technology |
| --- | --- |
| Backend | Go 1.26+, standard-library HTTP server |
| Frontend | Server-rendered HTML templates, CSS, vanilla JavaScript |
| Database | Managed PostgreSQL on Neon |
| Identity | Google OpenID Connect (OAuth 2.0) |
| Hosting | Render Free web service |
| Testing | Go testing package, PostgreSQL integration tests |

## Architecture

```mermaid
flowchart LR
    Customer[Customer browser] --> App[Go web application]
    Staff[Staff dashboard] --> App
    App --> Identity[Google OpenID Connect]
    App --> DB[(Neon PostgreSQL)]
    App --> Assets[Embedded HTML, CSS and JavaScript]
    DB --> Orders[Orders and order items]
    DB --> Stock[Dish inventory and stock journal]
    DB --> Operations[Kitchen, couriers and ETA]
    DB --> Finance[Payment events and ledger]
    DB --> Planning[Scheduled, recurring and group orders]
```

Checkout validates dish quantities and computes prices on the server. A database transaction reserves each selected dish, creates the order, records its stock movements and captures the simulated payment. The same transaction also protects against concurrent stock reservations. Idempotency keys prevent duplicates when a request is retried.

```mermaid
stateDiagram-v2
    [*] --> Confirmed: Checkout / reserve stock
    Confirmed --> Cancelled: Cancel / release stock and refund
    Confirmed --> Preparing: Start / consume reserved stock
    Preparing --> Ready: Finish preparation
    Ready --> Assigned: Assign available courier
    Assigned --> PickedUp: Simulate pickup
    PickedUp --> Delivered: Simulate delivery
    Cancelled --> [*]
    Delivered --> [*]
```

## Repository structure

```text
QuikBite/
├── backend/
│   ├── cmd/demo/           # Current deployed application
│   │   ├── migrations/     # Versioned PostgreSQL schema
│   │   ├── main.go         # HTTP routes and application startup
│   │   ├── auth.go         # Google identity and session authorization
│   │   ├── store.go        # Transactions and order lifecycle
│   │   ├── menu.go         # Menu and cart validation
│   │   ├── inventory.go    # Dish stock and movement journal
│   │   ├── fulfillment.go  # Kitchen and courier assignment
│   │   ├── eta.go          # Delivery estimates
│   │   ├── finance.go      # Payment ledger
│   │   ├── scheduling.go   # Future and group order workflows
│   │   └── *.html, *.css, *.js
│   ├── cmd/api/            # Original Go API (legacy)
│   └── internal/           # Original API packages (legacy)
├── frontend/               # Original customer React app (legacy)
└── admin/                  # Original staff React app (legacy)
```

The current release is kept on the [quickbite-auth branch](https://github.com/anuj-jha-work/QuikBite/tree/quickbite-auth). The original React/MongoDB implementation remains in the repository for reference.

## Local development

Prerequisites: Go 1.26 or later, a managed PostgreSQL database and a Google OAuth web client. No local PostgreSQL server is required.

```bash
git clone --branch quickbite-auth https://github.com/anuj-jha-work/QuikBite.git
cd QuikBite/backend/cmd/demo
go mod download
```

Create a local, git-ignored `.env` in this directory:

```env
DATABASE_URL=postgresql://USER:PASSWORD@HOST/DB?sslmode=verify-full
GOOGLE_CLIENT_ID=YOUR_GOOGLE_CLIENT_ID
GOOGLE_CLIENT_SECRET=YOUR_GOOGLE_CLIENT_SECRET
QUICKBITE_BASE_URL=http://localhost:8080
QUICKBITE_ADMIN_EMAILS=staff@example.com
PORT=8080
```

Register `http://localhost:8080/auth/google/callback` as an authorized redirect URI in Google Cloud. Use separate synthetic development data and never commit credentials. The application applies versioned migrations on startup.

```bash
go run .
```

Open [http://localhost:8080](http://localhost:8080).

## Tests and verification

```bash
go test -v ./...
go vet ./...
go build .
```

The PostgreSQL integration suite runs when `DATABASE_TEST_URL` points to a separate disposable managed test database using TLS verification. Without it, those tests are skipped. Never point the test suite at the live application database.

Live smoke tests have verified Google sign-in and logout, mixed-dish checkout, stock reservation and restoration, cancellation/refund, dish restocking and waste recording, and stock reconciliation. The full database integration suite is available for independent verification.

## Deployment and documentation

The current release runs on Render Free and Neon with no paid services configured. The web service may sleep when idle, and free-tier limits apply. See the [application documentation](backend/cmd/demo/README.md) for the configuration, endpoint reference, test scenarios and backup instructions.

Historical documentation for the original implementation: [Architecture](ARCHITECTURE.md) · [Deployment](DEPLOYMENT.md) · [Test report](TEST_REPORT.md) · [Go guide](GO_LEARNING_GUIDE.md).

## Scope and limitations

QuickBite models a single kitchen and location. It is a deployed portfolio application, not a commercial food-delivery service. Real payment gateways, live GPS or delivery partners, automated background scheduling, email OTP, and ingredient-level inventory remain outside the current scope.
