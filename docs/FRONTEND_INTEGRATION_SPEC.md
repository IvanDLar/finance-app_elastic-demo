# Finance frontend integration specification

Source: IvanDLar/finance-app, commit `42e54cf58bade9e83749f73d454e3c0c75c62cd3` (Next.js 15 App Router). Preserve its look, navigation, dashboard, transaction form, category picker, responsive layout, profile and login experience. The transaction form uses the selected user's personal dashboard and shared spaces as destinations.

## Runtime and identity

- Replace the running frontend with the upstream application and retain the existing frontend source as a backup in the workspace. Run Next.js in a container exposed on host port 3000. Do not depend on Google Fonts downloads during build. Remove runtime calls to Supabase, Datadog and the hardcoded github.dev URL.
- Implement plainly labeled mock login/logout backed by a browser-local session. Select a real seeded local user using `GET /api/users`; expose no claim of authentication or security. Do not depend on Supabase secrets or implement fake password recovery/signup. Handle unavailable API and empty users visibly.
- Only use the existing gateway at `http://localhost:8080/api` from the browser; configure at Next build time. All requests must have errors surfaced and preserve the selected user.

## Transactions and dashboard

- Keep title, payee, category, date, income/expense and amount in create form; preserve payee by adding a backwards-compatible optional `payee` string across gateway, Money API and database. Existing DB volumes must be migrated idempotently, no destructive reset. Ensure Money list/get/create/update responses and Elasticsearch projection include payee. Legacy calls that omit payee remain valid.
- Map title to `description`, numeric amount to signed decimal string (positive income, negative expense), date to `transaction_date`, and use USD as current UI default. Map API UUID IDs unchanged. Load the selected user's transactions; derive month totals, counts, lists and expense categories from those records. Avoid mixing user data. Category fallback must not break the chart.
- Support transaction create, delete and update with persistent database state, loading, empty and error states. Private updates explicitly submit `user_id`.

## Shared Spending

- Let a creator invite one other account by email. Show the full-history disclosure before sending. The recipient can read, accept or decline in the bell. The owner can cancel a pending invite. Once joined, both people see the same space history.
- Default a new transaction to the current dashboard. Let either person choose another destination when adding an entry. Keep each entry in one dashboard. Preserve the destination and author when editing. In shared views show the author and expose edit and delete only to that person.
- Show each transaction’s notes to both participants. Post a bell alert to the other current member for each note. Opening it marks it read and opens the thread. Refresh when the window regains focus and every 15 seconds while visible.
- Use `X-Demo-User-ID` for the selected demo identity on the [shared endpoints](../README.md#shared-spending). Send the same UUID on retries of an unchanged creation request. Reset drafts and ignore stale responses when switching contexts.

## Observability

- Instrument browser requests with OTel WebTracerProvider and OTLP HTTP batch exporter; use the existing Collector endpoint `http://localhost:4318/v1/traces`, `client-ui` resource, and W3C `traceparent`. Keep spans closed on failures and avoid recording PII, transaction values or credentials as attributes. Backend changes retain existing OTEL and analytics outbox behavior.

## Verification and review

- Frontend build; Go tests; Compose config; runtime test where possible: mock login, load users, create income and expense with payee, month dashboard, edit/delete, reload and persistent storage, user scoping, error handling, trace headers/Collector, and pre-existing DB migration.
- Two developers review one another's work and report actionable findings to each other; QA independently checks the specification, requests fixes, and escalates ambiguous requirements to the orchestrator. Reviews are local peer reviews; no remote PR is implied where this workspace has no configured remote.
