# Finance frontend integration specification

Source: IvanDLar/finance-app, commit `42e54cf58bade9e83749f73d454e3c0c75c62cd3` (Next.js 15 App Router). Preserve its look, navigation, dashboard, transaction form, category picker, responsive layout, profile and login experience. Its account selection is a visual placeholder, not an implemented account service; clearly indicate it is unavailable rather than fabricating data. No new loans, accounts or budget service is implied by the existing working features.

## Runtime and identity

- Replace the running frontend with the upstream application and retain the existing frontend source as a backup in the workspace. Run Next.js in a container exposed on host port 3000. Do not depend on Google Fonts downloads during build. Remove runtime calls to Supabase, Datadog and the hardcoded github.dev URL.
- Implement plainly labeled mock login/logout backed by a browser-local session. Select a real seeded local user using `GET /api/users`; expose no claim of authentication or security. Do not depend on Supabase secrets or implement fake password recovery/signup. Handle unavailable API and empty users visibly.
- Only use the existing gateway at `http://localhost:8080/api` from the browser; configure at Next build time. All requests must have errors surfaced and preserve the selected user.

## Transactions and dashboard

- Keep title, payee, category, date, income/expense and amount in create form; preserve payee by adding a backwards-compatible optional `payee` string across gateway, Money API and database. Existing DB volumes must be migrated idempotently, no destructive reset. Ensure Money list/get/create/update responses and Elasticsearch projection include payee. Legacy calls that omit payee remain valid.
- Map title to `description`, numeric amount to signed decimal string (positive income, negative expense), date to `transaction_date`, and use USD as current UI default. Map API UUID IDs unchanged. Load the selected user's transactions; derive month totals, counts, lists and expense categories from those records. Avoid mixing user data. Category fallback must not break the chart.
- Support transaction create, delete and update (existing simulation functionality) with persistent database state, loading, empty and error states. Updates preserve all fields and explicitly submit `user_id`.

## Observability

- Instrument browser requests with OTel WebTracerProvider and OTLP HTTP batch exporter; use the existing Collector endpoint `http://localhost:4318/v1/traces`, `client-ui` resource, and W3C `traceparent`. Keep spans closed on failures and avoid recording PII, transaction values or credentials as attributes. Backend changes retain existing OTEL and analytics outbox behavior.

## Verification and review

- Frontend build; Go tests; Compose config; runtime test where possible: mock login, load users, create income and expense with payee, month dashboard, edit/delete, reload and persistent storage, user scoping, error handling, trace headers/Collector, and pre-existing DB migration.
- Two developers review one another's work and report actionable findings to each other; QA independently checks the specification, requests fixes, and escalates ambiguous requirements to the orchestrator. Reviews are local peer reviews; no remote PR is implied where this workspace has no configured remote.
