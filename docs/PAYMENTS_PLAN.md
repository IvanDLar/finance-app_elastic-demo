# Mock payments and store plan

## Scope and behavior

- Add a Store navigation item with a catalog, cart, checkout, payment outcome,
  premium status, and a way to cancel renewal. Prices and purchasable products
  come from the payment service; the server calculates the authoritative total.
- Premium is a simulated subscription costing USD $1 every 24 hours. The
  first day is charged at checkout, subsequent days are charged by a local
  renewal worker, and cancellation prevents future renewals while preserving the
  already-paid period. The UI must accurately label this as a simulation.
- Other catalog items are one-time demo purchases. Do not represent them as
  activating features that have not been implemented.
- The simulated Stripe provider never contacts Stripe and never collects card
  numbers, CVVs, credentials, or payment method details. It can simulate a
  decline to exercise alerts. No real payment is made.

## Architecture and reliability

- Browser → existing external-communications gateway → Kafka checkout topic →
  dedicated payments Go service → its own PostgreSQL database and separate
  simulated Stripe HTTP service. Keep
  application tables isolated from the Money and Users databases.
- Validate the demo user and product identifiers, quantities, subscription
  state and idempotency keys on the server. Use integer cents for prices and
  calculate totals server-side. A retry for the same checkout must not create
  duplicate charges, orders or premium time; concurrent renewal processing
  must not double-charge a billing period. Expose failures clearly.
- Instrument HTTP server, outbound calls, database work, metrics, and logs in
  the existing OpenTelemetry pattern. Never place user IDs, payment details,
  cart bodies, authorization material, or raw provider payloads in span
  attributes, metrics, logs, or error messages. Preserve trace propagation.
- Existing authentication is mocked; the app is a local demonstration and
  does not provide access control. No real Stripe secrets belong in code or
  Compose.

Checkout is asynchronous: the gateway returns 202 after Kafka acknowledges
the request, then the UI polls a status endpoint. The worker persists the result
before committing its consumer offset. Kafka can redeliver a request, so the
payments service's idempotency key protects the database operation. The topic
contains demo user IDs and cart data but never card data; do not log messages.
The single local Kafka broker and plaintext Docker network are for development,
not a production high-availability or security configuration. Status lookup
returns pending while no result exists, so after a timeout the client retries
using the same idempotency key rather than claiming payment succeeded.

## Acceptance checks

Verify catalog/cart totals, paid and declined checkout, safe retry,
subscription start/renew/cancel and restart persistence, existing app CRUD,
gateway-to-payment traces and privacy, healthy Compose configuration and
frontend layout/navigation on desktop and mobile. Test against isolated data
where feasible and report any integration checks that cannot be run.
