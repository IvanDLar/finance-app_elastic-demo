# Finance microservices × OpenTelemetry × Elastic APM

The Collector is configured to send traces, metrics, and application logs to
Elastic Cloud's managed OTLP intake. Set `ELASTIC_OTLP_ENDPOINT` and
`ELASTIC_OTLP_API_KEY` in the ignored `.env` file; see `.env.example`. Elastic storage and Kibana
are provided by your cloud project. See the [architecture diagrams](docs/ARCHITECTURE.md)
for the application and telemetry paths.

For a code-first explanation of traces, metrics, logs, propagation, the
Collector pipelines, and Elastic verification, read the
[OpenTelemetry follow-along guide](docs/OTEL_OBSERVABILITY_GUIDE.md).

A runnable local simulation of the supplied architecture. It deliberately keeps the business domain small, while making a single transaction operation travel through the pieces that matter for APM:

The client adapts the Next.js frontend from `IvanDLar/finance-app` to this
stack. Local development uses a demo profile selector. The [EC2 deployment](#single-host-ec2-deployment) requires an invitation and Amazon Cognito sign-in. The original simulation client is preserved in `client-legacy/`.
See [the integration specification](docs/FRONTEND_INTEGRATION_SPEC.md) for the
field mapping and supported functionality.

```mermaid
flowchart LR
  UI["Next.js client"] --> Gateway["Go gateway"]
  Gateway --> Users["Users"] --> UDB[("Users DB")]
  Gateway --> Money["Money"] --> MDB[("Money DB")]
  Gateway --> Kafka["Kafka payment requests"] --> Payments["Payments"] --> PDB[("Payments DB")]
  Gateway -->|"status and catalog"| Payments
  Payments --> Mock["Mock Stripe"]
  Money --> Analytics["Elasticsearch analytics"]
  Gateway -. telemetry .-> Collector["OTel Collector"]
  Users -. telemetry .-> Collector
  Money -. telemetry .-> Collector
  Payments -. telemetry .-> Collector
  UI -. browser traces .-> Collector
  Collector --> Cloud["Elastic Cloud OTLP intake"]
```

The [complete architecture](docs/ARCHITECTURE.md) shows the separate log,
analytics, local Elastic, and optional service paths.

The gateway validates the owner with `users` before creating a transaction in `money`. That intentionally produces a useful distributed trace: browser → gateway → users → gateway → money → PostgreSQL.

## What is included

| Container | Responsibility | Persistent state |
| --- | --- | --- |
| `client-ui` | Next.js dashboard and transaction create, update, delete UI | browser-local mock session |
| `external-communications` | Browser-facing Go API and service orchestration | none |
| `users` | User profile domain API | `users-db` only |
| `money` | Transaction domain API | `money-db` only |
| `payments` | Mock checkout and premium billing | `payments-db` only |
| `otel-collector` | OTLP ingestion, batching, log collection and export fan-out | none |

The three domain databases are isolated. The demo picker includes Alex Morgan and Blair Chen.

## Domain and HTTP contract

`users` owns a small `users` table: UUID, email, display name, tier, and audit timestamps. `money` owns `transactions`: UUID, user UUID, description, signed `NUMERIC(14,2)` amount, ISO currency, category, date, and audit timestamps. No foreign key joins the databases; the gateway confirms that a user exists through the Users HTTP API.

The React app uses the gateway only.

## Shared Spending

Select Alex Morgan, open **Shared Spending**, create a space and invite
`blair@example.test`. In a separate browser profile, select Blair Chen and
open the notification bell to accept or decline. Alex can cancel a pending
invitation. Acceptance gives Blair access to the full space history and fixes
the membership at two people. Each account can join multiple spaces.

Add a transaction from the space or select its name in the personal
transaction form. Only the chosen dashboard includes the new entry in its
history and totals. Each member can edit or delete entries they created.
Both can add notes to any shared entry. The other member receives a bell
notification linked to the conversation. Notes added before someone joins
stay in the thread without sending a retroactive alert.

The gateway validates `X-Demo-User-ID` against the demo directory and resolves
invitation emails there. Anyone using the simulation can select either identity.
Use synthetic data. Money owns spaces, invitations, shared transactions,
comments and persistent bell entries. The shared tables are separate from
the private transaction API and its Elasticsearch outbox.
Existing database volumes are upgraded when Users and Money start.

| Gateway route | Purpose |
| --- | --- |
| `GET /api/shared-spaces`, `POST /api/shared-spaces` | List memberships or create a space with `name` and a UUID `request_id` |
| `GET /api/shared-spaces/{id}` | Read one space and any pending invitation |
| `POST /api/shared-spaces/{id}/invitations` | Invite an existing account using `email` and a UUID `request_id` |
| `POST /api/invitations/{id}/{accept\|decline\|cancel}` | Resolve a pending invitation |
| `GET /api/notifications`, `POST /api/notifications/{id}/read` | List the selected account's notifications or mark one read |
| `GET`, `POST /api/shared-spaces/{id}/transactions` | List or create transactions in a space |
| `GET`, `PATCH`, `DELETE /api/shared-spaces/{id}/transactions/{tx}` | Read a transaction or change your own |
| `GET`, `POST /api/shared-spaces/{id}/transactions/{tx}/comments` | Read the thread or add a plain-text `body` of up to 2,000 characters |

Use the private transaction fields for shared creates and updates, omitting
`user_id`. Money assigns authorship from the selected demo identity. Include
a UUID `request_id` when creating a transaction or comment and reuse it for
retries of the same submission. Deleting a transaction removes its comments
and related bell notifications.

Run `npm test` from `client/` for React component and telemetry checks.
From the repository root, run `python3 tests/shared_spending.py` with Go 1.24 and Docker available.
The suite builds the three services and launches a disposable PostgreSQL
container. Repeat with `TEST_EXISTING_VOLUME=1` to test the private-only
schema upgrade. The suite points telemetry and analytics to a closed local
port, so exporter connection messages are expected during shutdown.

## Mock store and payments

The Store offers a simulated premium subscription at **$1 per day** and
one-time demo items. The gateway publishes checkout requests to Kafka; the Go
`payments` service consumes them and uses its own PostgreSQL database. A separate
mock Stripe container is called over HTTP: it does not contact Stripe, collect card details, or
charge real money. Other catalog items are demonstration purchases, not enabled
product features. The profile selector switches between shared demo datasets.

The first premium day is simulated at checkout. A worker checks every 30
seconds for daily renewals, including missed periods after a restart.
Cancellation stops later renewals and leaves access active until the paid
period expires. A checkout idempotency key prevents duplicate orders when
retrying the same request; the Store also offers a simulated decline to test
error monitoring. Checkout returns HTTP 202 after Kafka acknowledges it, and the
Store polls for the final result. The consumer commits its Kafka offset after
the result is stored; redelivery uses the checkout idempotency key. The
single-node Kafka deployment is a local demo, not a highly available broker.

The gateway exposes `GET /api/store/products`, `POST /api/store/checkout`,
`GET /api/store/premium?user_id=…`, `POST /api/store/premium/cancel`, and
`GET /api/store/orders?user_id=…`. The service uses the same OpenTelemetry
HTTP, database, metrics and log patterns as the other services. Payment request
bodies are not recorded as telemetry; card information is rejected. For the
full implementation and validation plan see [payments plan](docs/PAYMENTS_PLAN.md).

To start the added database and services after updating the app:

```bash
docker compose up -d --build payments external-communications client-ui otel-collector
```

| Method | Gateway route | Domain route | Purpose |
| --- | --- | --- | --- |
| `GET` | `/api/users` | `users /v1/users` | Select a user |
| `GET` | `/api/transactions?user_id={uuid}` | `money /v1/transactions` | List transactions |
| `POST` | `/api/transactions` | `users /v1/users/{id}`, then `money /v1/transactions` | Validate owner, create transaction |
| `GET` | `/api/transactions/{id}` | `money /v1/transactions/{id}` | Read one transaction |
| `PATCH` | `/api/transactions/{id}` | `money /v1/transactions/{id}` | Replace editable fields |
| `DELETE` | `/api/transactions/{id}` | `money /v1/transactions/{id}` | Delete transaction |

Example create body:

```json
{
  "user_id": "00000000-0000-0000-0000-000000000001",
  "description": "Coffee with colleagues",
  "amount": "-4.50",
  "currency": "USD",
  "category": "food",
  "transaction_date": "2026-12-01"
}
```

## Run it locally

1. Configure the managed OTLP endpoint and API key in `.env` using
   `.env.example` as a template. Set the cloud Elasticsearch endpoint and key
   if you want transaction analytics.

2. Start the stack.

   ```bash
   docker compose up --build
   ```

3. Open [Coinleaf](http://localhost:3000). Explore telemetry in your
   Elastic Cloud project.

4. Add, edit, and delete at least one transaction. In Kibana, use **Observability → APM → Services** and open `external-communications`, `money`, `users`, or `client-ui`. The transaction creation trace includes all four service hops. The UI creates browser spans and injects the W3C `traceparent` header into the gateway call.

For a low-level delivery check, watch the Collector while you use the UI:

```bash
docker compose logs -f otel-collector
```

The `debug` exporter gives an immediate second destination for traces, metrics and logs; the `otlphttp/elastic-apm` exporter is the production-path destination in this demo.

To reset the local databases and Docker volumes, use this destructive command:

```bash
docker compose down -v
```

## Transaction analytics index

Money maintains a separate `finance-transactions` Elasticsearch index from the
PostgreSQL transactions table. Set `ELASTICSEARCH_URL` to the Elasticsearch
API endpoint and `ELASTICSEARCH_API_KEY` in `.env`; use `ANALYTICS_SERVERLESS=true`
for an Elastic Serverless project. The publisher requires HTTPS when an API key
is configured. A PostgreSQL trigger queues creates, updates,
and deletes atomically in `analytics_outbox`; a Money background publisher
retries delivery and uses the transaction ID as the document ID. Existing rows
are queued when Money starts. Delivery is eventually consistent, and it does
not prevent a successful database write if Elasticsearch is unavailable.

Open Kibana Discover, create a data view for `finance-transactions`, and use
`transaction_date` as its time field. Description maps to searchable `title`;
amount maps to numeric `quantity`. Bank and notes are absent because the
current SQL entity does not contain them. To add loans or shared accounts,
extend the projection builder and index mapping, and arrange for changes to
those entities to enqueue every affected transaction ID. Elasticsearch cannot
join independent SQL tables automatically. Mapping changes for existing
indices may require a versioned index and reindexing.

Set `ANALYTICS_SERVERLESS=true` for Serverless, which manages shard settings.
Without `ELASTICSEARCH_URL`, the analytics publisher is disabled. Watch `docker compose logs -f money` for retry errors, and inspect
`analytics_outbox` in PostgreSQL to see pending work. This is a demo polling
publisher: it holds a database transaction during each Elasticsearch request;
production use should account for throughput, failures, schema migrations,
reconciliation and operational monitoring.

## Telemetry implementation

### Traces

* Go server handlers use `otelhttp`, which extracts W3C context and creates server spans.
* Gateway HTTP clients use an `otelhttp` transport, preserving the same trace across `users` and `money` calls.
* Each important domain operation and database query creates a named manual child span. Database attributes identify the PostgreSQL namespace but never include statement text or transaction values.
* The React client creates spans around every API request and injects W3C trace headers into `fetch`.

### Metrics

Each Go service exports the OpenTelemetry SDK's regular runtime metrics plus application measurements:

* `http.server.request.count`
* `http.server.request.duration` in milliseconds

The metric dimensions are method, logical route, and response status — deliberately bounded to avoid a high-cardinality ID or description label.

### Logs

Each Go service writes JSON to stdout and to its own named Docker volume. Every request-completion and error entry includes `trace_id` and `span_id` when a span is active. The Collector's three `filelog` receivers parse those files, attach `service.name` and `deployment.environment`, batch them, and export them over OTLP alongside traces and metrics. This is why the log volumes remain separate from the two database volumes.

### Collector to Elastic

The pipeline is intentionally explicit:

```text
Go OTLP/HTTP (4318) ┐
Browser OTLP/HTTP ─┼─► Collector receivers ─► memory limit + batch ─► configured Elastic OTLP intake
JSON app files ────┘                                      └──────► debug exporter
```

The current Collector configuration uses the managed OTLP endpoint and API key
from the environment. The local APM Server remains available but is not the
configured Collector destination. See Elastic's [upstream Collector guidance](https://www.elastic.co/docs/solutions/observability/get-started/opentelemetry/use-cases/upstream-collector) and [OTLP intake API](https://www.elastic.co/docs/solutions/observability/apm/opentelemetry-intake-api).

## Incremental boot plan

The committed stack implements all phases, but this sequence makes failures easy to isolate when adapting it to a real environment.

1. **Boot the backing services.** Start the PostgreSQL databases and confirm their health checks. Verify your managed Elastic endpoint is configured.
2. **Verify the Collector boundary.** Start `otel-collector`; its `debug` exporter makes it possible to prove receipt before relying on Kibana. Test its own endpoint with `curl http://localhost:8888/metrics`.
3. **Start the domain services.** The Users and Money services wait for their dedicated database, expose `/healthz`, and can be tested directly from inside the Docker network. Confirm a call to Money creates database spans and request metrics in Collector logs.
4. **Start the gateway.** Confirm `GET /healthz` verifies both upstream services. Test `POST /api/transactions` to establish trace propagation across the two domain services.
5. **Start the UI and generate CRUD traffic.** Use the browser UI to create, edit, and delete transactions. This supplies real browser-to-gateway trace context rather than isolated service traces.
6. **Validate in two places.** First use `docker compose logs -f otel-collector`; then inspect APM Services/Traces in the Kibana instance associated with the configured OTLP intake. If the Collector receives data but Kibana is empty, check exporter errors, credentials, endpoint, and the destination deployment.
7. **Harden before any shared environment.** Enable local Elastic security, use TLS and scoped credentials, move passwords to Docker secrets or a secret manager, constrain CORS, and set resource limits.

## Project map

```text
client/                    React UI and browser trace propagation
services/cmd/external/     Gateway binary
services/cmd/users/        Users domain binary
services/cmd/money/        Money domain binary
services/internal/         Shared OTEL, logging and JSON helpers
db/                        One initialization script per database
observability/             Collector and APM Server configuration
docker-compose.yml         Full local topology
```

## Useful development commands

## Single-host EC2 deployment

The EC2 deployment uses Amazon Cognito for invite-only access. Coinleaf hosts
the sign-in entry and signed-out pages. Cognito serves the branded credential,
first-time password setup and password recovery screens. See the
[authentication PRD](docs/COGNITO_AUTH_PRD.md) and
[engineering design and ERD](docs/COGNITO_AUTH_ERD.md). The local Compose stack
uses mock profiles and must stay on a trusted network.
Use Terraform for EC2. The previous standalone AWS CLI launcher is disabled
because it cannot configure the login gate.

```mermaid
flowchart LR
    Browser -->|HTTPS| Caddy
    Caddy -->|Check session| Proxy[oauth2-proxy]
    Proxy -->|OIDC with verified email and PKCE| Cognito[Invite-only Cognito user pool]
    Caddy -->|Authenticated pages| UI[Next.js]
    Caddy -->|Verified subject and email| API[Go gateway]
    Caddy -->|Authenticated traces| OTLP[OTel Collector]
    API --> Services[Internal services and databases]
```

The web app, API and browser trace endpoint share a sign-in gate. Only Caddy
publishes container ports. HTTP redirects to HTTPS. The default address is the
Elastic IP with a short-lived Let's Encrypt certificate that Caddy renews.
Leave TCP 80 and 443 reachable for public certificate validation. A domain
and Route 53 are optional. To use an existing domain, point its A record at
the Elastic IP and set `app_hostname` in `terraform.tfvars` before applying.

An invited user lands on Home with a personal app profile linked to their
Cognito identity. Profile displays their verified sign-in email. Only the
configured test administrator sees **Test profiles** under **Profile**, where
they can open Alex Morgan or Blair Chen and then return to their own profile.
The two seeded profiles retain their test data. The local Compose profile
picker is still available for development with synthetic data.

### Deploy and invite the first user

Use Bash, Git, Terraform 1.5+, AWS CLI, OpenSSH, GNU tar and curl. The
default region is us-east-1. The deployment uses a default VPC and public
subnet, one Ubuntu 24.04 t3.large, a 40 GiB encrypted root disk, an Elastic
IP, an EC2 key pair and a security group. Retain existing EC2 deployment
permissions. An IAM administrator can add the [Cognito policy](deploy/terraform/cognito-iam.json)
to a dedicated Cognito manager in the same AWS account. Review the region and tag permissions first.
The policy grants management of pools tagged `Project=coinleaf` and allows
setting this tag. Use a dedicated demo account or narrow permissions to the
specific pool after creation.

```bash
cd deploy/terraform
export PATH="$PWD/.terraform/bin:$PATH"
export AWS_PROFILE=default
./prepare.sh
# For a separate Cognito manager, configure this profile once.
aws configure --profile demo-cognito
# Set cognito_profile = "demo-cognito" in terraform.tfvars
${EDITOR:-nano} terraform.tfvars
umask 077
terraform init
terraform plan
terraform apply
terraform output -raw web_url
```

Keep the default profile for EC2. Terraform uses the named profile for the
pool, domain and client, and checks that both profiles use the same AWS account.
The invitation script reads the profile from the last applied Terraform outputs.
If one identity manages everything, skip the named profile setup and omit
`cognito_profile`. Never put AWS secrets in Terraform variables.

Keep the SSH key, state, backups and saved plans private. Terraform state
includes the Cognito client secret.
The preparation script creates a deployment key and writes your current
IPv4 address to `terraform.tfvars` for SSH if the file is absent. Update
`ssh_cidr` when your IP changes. During upgrades check that Terraform keeps
the existing EC2 instance and disk. The release resource itself is replaceable.

After a successful apply, run the following in the same terminal.

```bash
read -rp 'Approved email: ' email
./access.sh invite "$email"
```

Cognito emails a temporary password directly to the approved address. Open
the link in the invitation, select **Sign in**, then enter the invited email
and temporary password. Choose a permanent password within seven days to
open your personal Home. Public sign-up is disabled. Use
`./access.sh resend "$email"` to replace an expired invitation. Once the
account is activated, **Forgot your password?** on the Cognito sign-in screen
sends a reset code to the verified email.

### Manage access and verify deployment

Create a user in the existing invite-only Cognito pool to grant app access.
Use `./access.sh invite "$email"` or create the user in the Cognito console
with a real email address and complete the verified-email onboarding. After
the initial deployment, inviting users takes effect through Cognito without a
release. To revoke access, disable the user in Cognito or run
`./access.sh revoke "$email"`. An existing proxy session can stay active for
up to 30 minutes after disablement. To invalidate all app sessions sooner,
publish a new release to rotate the cookie key. **Log out** clears the browser
and Cognito hosted login sessions for the current user.

```bash
url=$(terraform output -raw web_url)
curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' "$url/" # 302 to /sign-in
curl -fsS -o /dev/null "$url/sign-in"                           # 200
curl -sS -o /dev/null -w '%{http_code}\n' "$url/oauth2/start"    # 302 to Cognito
curl -sS -o /dev/null -w '%{http_code}\n' "$url/api/users"       # 401
ssh -i .ssh/coinleaf -o "UserKnownHostsFile=.ssh/$(terraform output -raw instance_id)" \
  "ubuntu@${url#https://}" 'sudo journalctl -u coinleaf -n 50 --no-pager'
```

Set `COINLEAF_ADMIN_EMAIL` in the private repository-root `.env` to the
designated administrator's exact sign-in address. The account still needs an
active Cognito identity and a verified email. An empty setting disables test
profile access. Keep the address out of tracked files.

Apply again for tracked app changes. For changes only to the repository
root `.env`, use `terraform apply -replace=terraform_data.release`. Set
`ELASTIC_OTLP_ENDPOINT` and `ELASTIC_OTLP_API_KEY` there to export telemetry.
Without them the collector logs locally. Terraform suppresses deployment
logs containing sensitive settings. Check the host journal if startup fails.

### Redeploy an existing EC2 instance

1. Check out the release commit in a clean checkout. Use the existing Terraform
   state, `terraform.tfvars`, `.ssh/` deployment key and known-hosts files,
   and repository-root `.env`. Keep these files private.
   If moving them from another checkout, use a single active copy of state
   after the move. Confirm the existing instance ID and URL are present before
   planning. Keep the same deployment and optional Cognito AWS profiles.
2. Review the AWS permissions in
   [the Cognito IAM policy](deploy/terraform/cognito-iam.json) before applying.
   An existing dedicated Cognito deployer needs the updated permissions for
   branding. If an operator previously configured branding outside Terraform,
   review and back it up before adopting the release's client-specific style.
3. For the profile follow-up, set `COINLEAF_ADMIN_EMAIL` in the private root
   `.env`. The Users service adds the account identity columns and unique index
   at startup on the existing PostgreSQL volume. Back up that volume before the
   upgrade.
4. When moving from the older file-based release, review the pool's enabled
   accounts before publishing. Confirm that each existing account with a
   verified email should have access. Use the **Users** tab to disable
   identified dummy accounts if appropriate. Preserve the pool and seeded
   demo data.

From the clean release checkout, run the following with the AWS profile that
owns the existing EC2 deployment. Update `ssh_cidr` in `terraform.tfvars` if the
operator's public IP has changed.

```bash
cd deploy/terraform
umask 077
export PATH="$PWD/.terraform/bin:$PATH"
export AWS_PROFILE=default
terraform init
terraform output -raw instance_id
terraform output -raw web_url
terraform plan -out=coinleaf-auth.tfplan
terraform show coinleaf-auth.tfplan
```

Confirm the plan keeps the EC2 instance, root disk, Elastic IP, Cognito pool and
app client. Terraform may replace `terraform_data.release` as part of
publishing the new build. Apply the reviewed plan and run the HTTPS checks
above.

```bash
terraform apply coinleaf-auth.tfplan
terraform output -raw web_url
```

Complete the browser checks using approved mailboxes. Verify the invitation,
first-time password setup, repeat sign-in, password reset, sign-out and
rejection of a disabled user. Verify a regular account opens Home and cannot
switch to Alex or Blair. Verify the designated administrator opens their own
Home first, sees **Test profiles** in **Profile**, and can return from either
test profile. Every publish rotates the proxy cookie key, so participants
sign in again.

After personal profiles have been created, roll back publicly only to a release
with the same profile access checks. If emergency recovery requires the older
shared-demo gateway, close public app and API ingress for the recovery window
before publishing it. Use the same state when redeploying, then rerun the
HTTPS and sign-in checks. A rollback to the older file-based release would
also require reconstructing its operator-managed list.

From the repository root, run `bash tests/test-cognito-access.sh` for the
mocked invitation tests and `bash tests/ec2_auth.sh` for the local Docker
gateway checks. Neither test sends invitations or requires AWS credentials.

`terraform destroy` removes the pool, EC2 host, application databases and
Elastic IP. Back up anything you need before destroying or replacing them.

### Transaction integration and load tests

The opt-in `load-test` profile runs a traffic generator against the real
application services. It creates or reuses synthetic users, then each concurrent
user repeatedly sends a transaction-create request followed by a transaction-list
request through the gateway. The resulting backend traces, metrics, logs, and
analytics indexing follow the normal application path. This is a workload
generator; the independent unit checks are described below.

The examples use the host Docker Engine's `default` context, where this project
currently runs. Check it with `docker context ls` and change the context in the
commands if your stack runs elsewhere.

#### Start and observe

First make sure the gateway, Users, Money, and their databases are running:

```bash
docker --context default compose ps
```

Start the generator using its defaults: five users, one cycle every 30 seconds
per user, and no automatic stop. `--no-deps` leaves the existing services alone.

```bash
docker --context default compose --profile load-test up -d --build --no-deps load-generator
```

Check its status and follow request results:

```bash
docker --context default compose --profile load-test ps -a load-generator
docker --context default compose --profile load-test logs -f load-generator
```

Each `operation=create` or `operation=list` line reports `result=ok` or an
error. Press `Ctrl+C` to stop following logs; this does **not** stop the
generator. If startup fails, check the generator logs and confirm the gateway
and Users service are healthy.

#### Change the workload

| Variable | Default | Meaning |
| --- | --- | --- |
| `LOAD_USERS` | `5` | Number of concurrent simulated users, from 1 to 1,000. |
| `LOAD_INTERVAL_SECONDS` | `30` | Target seconds between the start of each user's cycles; must be greater than zero. |
| `LOAD_CYCLES_PER_USER` | `0` | Number of attempted cycles per user; `0` runs indefinitely. |

For example, restart with 20 users and a 10-second interval:

```bash
LOAD_USERS=20 LOAD_INTERVAL_SECONDS=10 LOAD_CYCLES_PER_USER=0 \
  docker --context default compose --profile load-test up -d --build --no-deps --force-recreate load-generator
```

For a bounded run of five users with ten cycles each, use:

```bash
LOAD_USERS=5 LOAD_INTERVAL_SECONDS=30 LOAD_CYCLES_PER_USER=10 \
  docker --context default compose --profile load-test up -d --build --no-deps --force-recreate load-generator
```

Each cycle attempts one create and one list, so this bounded example attempts
50 creates and 50 lists before exiting. A failed request still counts toward
the cycle limit. Restarting an exited generator begins a new run.

You can instead put these variables in the project's ignored `.env` file.
Shell variables in the examples take precedence for that invocation. Re-run
the command with `--force-recreate` after changing settings; editing `.env`
alone does not change an already-running container.

Approximate gateway request rate is `2 × LOAD_USERS / LOAD_INTERVAL_SECONDS`
requests per second when requests complete within the interval. For example,
20 users at 10 seconds produce about four requests per second, plus downstream
service and database calls. Requests within each user's cycle are sequential;
slow responses can reduce the actual rate.

#### Stop and understand the data

Stop the generator without deleting its data:

```bash
docker --context default compose --profile load-test stop load-generator
```

Successful creates persist synthetic transactions in PostgreSQL and are sent
to the cloud analytics index. Descriptions begin with `[loadtest]`, and the
reusable users have `loadtest-...@example.test` emails. At the defaults, a
continuous run can create about 14,400 transactions per day, in addition to
telemetry and cloud ingest costs. Stopping the generator does not remove them.

To run the generator's local unit checks without sending requests:

```bash
cd load-generator
python3 -m unittest -v
```

```bash
# Rebuild only a changed service and its dependents.
docker compose up --build money external-communications client-ui

# Check the generated service health from the host.
curl -fsS http://localhost:8080/healthz

# Query the two databases without exposing database ports.
docker compose exec users-db psql -U users -d users -c 'SELECT id, email FROM users;'
docker compose exec money-db psql -U money -d money -c 'SELECT id, description, amount FROM transactions;'
```

## Deliberate demo boundaries

Use synthetic financial data in the simulation. Cognito and the EC2 gateway control access to personal profiles, and the Money service applies shared-space membership rules. The simulation has no data retention policy or centralized migration runner. The code keeps user emails, transaction descriptions, amounts, and SQL statements out of span attributes.

### Local Docker container metrics

For local Docker metrics, use the standalone OpenTelemetry receiver and the
managed OTLP endpoint configured in the root `.env`. This path collects
Docker stats and sends them to Elastic. The optional Fleet agent can remain
stopped when using this path to avoid duplicate collection.

```bash
docker --context default compose --profile fleet stop elastic-agent
docker --context default compose -f docker-compose.yml -f deploy/docker-metrics.yml \
  --profile docker-metrics up -d --no-deps docker-metrics
docker --context default compose -f docker-compose.yml -f deploy/docker-metrics.yml \
  --profile docker-metrics logs -f docker-metrics
```

Set `ELASTIC_OTLP_ENDPOINT` and `ELASTIC_OTLP_API_KEY` in the ignored
`.env` file. The key needs managed OTLP write access. Check
`metrics-*.otel-*` for documents with `resource.attributes.container.id`.
Elastic's Docker OpenTelemetry Assets dashboards display these metrics.
The collector needs access to the Docker socket, which grants powerful
access to the host even when mounted read only.

To stop the local metrics collector, run the following.

```bash
docker --context default compose -f docker-compose.yml -f deploy/docker-metrics.yml \
  --profile docker-metrics stop docker-metrics
```
