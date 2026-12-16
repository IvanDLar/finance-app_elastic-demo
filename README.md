# Finance microservices × OpenTelemetry × Elastic APM

The Collector is configured to send traces, metrics, and application logs to
Elastic Cloud's managed OTLP intake. Set `ELASTIC_OTLP_ENDPOINT` and
`ELASTIC_OTLP_API_KEY` in the ignored `.env` file; see `.env.example`. The
local Elasticsearch/APM containers remain available but are no longer the
Collector's destination. See the [architecture diagrams](docs/ARCHITECTURE.md)
for the application and telemetry paths.

For a code-first explanation of traces, metrics, logs, propagation, the
Collector pipelines, and Elastic verification, read the
[OpenTelemetry follow-along guide](docs/OTEL_OBSERVABILITY_GUIDE.md).

A runnable local simulation of the supplied architecture. It deliberately keeps the business domain small, while making a single transaction operation travel through the pieces that matter for APM:

The client adapts the Next.js frontend from `IvanDLar/finance-app` to this
stack. Its sign-in is a local user selector for demonstration only, not real
authentication. The original simulation client is preserved in `client-legacy/`.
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
| `apm-server` | Elastic's OTLP intake and APM document conversion | Elasticsearch only |
| `elasticsearch`, `kibana` | Local telemetry storage and exploration UI | Elasticsearch volume |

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
product features. Existing user selection is mock authentication.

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

1. Give Elasticsearch the kernel setting it requires on Linux, if it is not already set:

   ```bash
   sudo sysctl -w vm.max_map_count=262144
   ```

2. Optionally copy the image version defaults, then build and start the stack:

   ```bash
   cp .env.example .env
   docker compose up --build
   ```

   The first run pulls the Elastic, PostgreSQL, Collector, Go, Node, and Nginx images. Elasticsearch and Kibana may take a minute to become ready.

3. Open the services:

   | URL | Use |
   | --- | --- |
   | [http://localhost:3000](http://localhost:3000) | Transaction UI |
   | [http://localhost:8080/healthz](http://localhost:8080/healthz) | Gateway health |
   | [http://localhost:5601](http://localhost:5601) | Kibana |
   | [http://localhost:9200](http://localhost:9200) | Elasticsearch API |
   | [http://localhost:8888/metrics](http://localhost:8888/metrics) | Collector's own Prometheus metrics |

4. Add, edit, and delete at least one transaction. In Kibana, use **Observability → APM → Services** and open `external-communications`, `money`, `users`, or `client-ui`. The transaction creation trace includes all four service hops. The UI creates browser spans and injects the W3C `traceparent` header into the gateway call.

For a low-level delivery check, watch the Collector while you use the UI:

```bash
docker compose logs -f otel-collector
```

The `debug` exporter gives an immediate second destination for traces, metrics and logs; the `otlphttp/elastic-apm` exporter is the production-path destination in this demo.

To reset databases and all Elasticsearch/APM data, use this intentionally destructive command:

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

For local Elasticsearch, the index requests two primaries and two replicas;
replicas remain unassigned on a single node. Serverless manages shard settings
and rejects explicit shard/replica counts. Watch `docker compose logs -f money` for retry errors, and inspect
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

1. **Boot the backing services.** Start `users-db`, `money-db`, Elasticsearch, Kibana, and APM Server. Confirm both PostgreSQL health checks and `curl http://localhost:9200` before introducing app traffic.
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

### Terraform

Terraform creates one Ubuntu 24.04 EC2 instance, an encrypted 40 GiB gp3 root
disk, an Elastic IP, a security group and an EC2 key pair. The default
`t3.large` runs the application, PostgreSQL, Kafka and Elastic services together.
Use a region with a default VPC and public default subnets.

From the repository root, use Bash, Git, Terraform 1.5+, OpenSSH, GNU tar,
curl and your configured AWS profile. The profile needs EC2 describe, launch,
tag, key pair, security group, Elastic IP and cleanup permissions. This path
uploads the working copies of Git-tracked runtime files over SSH.

```bash
cd deploy/terraform
export PATH="$PWD/.terraform/bin:$PATH"
export AWS_PROFILE=default
./prepare.sh
terraform init
terraform plan
terraform apply
terraform output -raw web_url
```

The preparation script creates a private deployment key in `.ssh/` and writes
your current IPv4 address to `terraform.tfvars` for SSH. Review the file before
applying. Update `ssh_cidr` if your IP changes. Optional settings include
`region = "us-east-1"`, `instance_type = "t3.large"` and `web_cidr = "0.0.0.0/0"`.
The default URL serves HTTP publicly. Anyone with access can modify the mock
data. Use synthetic data or restrict `web_cidr` to your IPv4 address with /32.

Caddy serves the UI, API and browser traces on port 80. Terraform waits for
the UI and `/api/users` to respond through Caddy. Allow several minutes for
the first build. The installer reads optional Elastic settings from the
repository root `.env` and sends them over SSH. Set `ELASTIC_OTLP_ENDPOINT`
and `ELASTIC_OTLP_API_KEY` for Elastic Cloud export. Without them the collector
logs locally. Keep the local Terraform state and deployment key private.

Run `terraform apply` again to publish tracked app changes. For changes only
to `.env`, run `terraform apply -replace=terraform_data.release`. To inspect
startup, use the following from `deploy/terraform`.

```bash
url=$(terraform output -raw web_url)
ssh -i .ssh/coinleaf -o "UserKnownHostsFile=.ssh/$(terraform output -raw instance_id)" \
  "ubuntu@${url#http://}" 'sudo journalctl -u coinleaf -n 50 --no-pager'
```

Run `terraform destroy` to terminate the instance and release its address.
Destruction or replacement deletes the root disk, including Compose volumes
and database records. Back up any data you need first.

### Alternative AWS CLI deployment

The repository includes [`deploy/ec2-deploy.sh`](deploy/ec2-deploy.sh), which
creates or updates one Amazon Linux 2023 EC2 instance, installs Docker Compose,
uploads the runtime environment, and starts the existing stack with a Caddy
reverse proxy. The public web app is served on port 80. Internal
service, database, Kafka, Elasticsearch, Kibana, and OTLP ports remain behind
the instance security group.

The script uses the default VPC and subnet in the selected region. It opens SSH
only to `SSH_CIDR` and opens HTTP/HTTPS to the internet. The default instance
type is `t3.large`, which can be changed for the workload. The script does not
create an Elastic IP, so associate one if the public address must survive an
instance replacement.

The AWS identity running the script needs permission to read the Amazon Linux
AMI parameter and describe VPCs, subnets, security groups, and instances. A new
deployment also needs permission to create a security group, authorize its
ingress rules, and launch and tag an instance.

Push the branch or tag you want to deploy, then run the script from the
repository checkout:

```bash
AWS_REGION=us-east-1 \
KEY_NAME=your-ec2-key \
SSH_KEY_PATH=~/.ssh/your-ec2-key.pem \
SSH_CIDR=203.0.113.10/32 \
DEPLOY_REF=main \
./deploy/ec2-deploy.sh
```

Set `DEPLOY_ENV_FILE` to a deployment `.env` file when using Elastic Cloud
endpoints and API keys. The file is copied to `/opt/finance-app/.env` on the
instance, so keep it out of Git. To redeploy an existing host, provide its
instance ID:

```bash
INSTANCE_ID=i-0123456789abcdef0 \
AWS_REGION=us-east-1 KEY_NAME=your-ec2-key \
SSH_KEY_PATH=~/.ssh/your-ec2-key.pem \
DEPLOY_REF=main ./deploy/ec2-deploy.sh
```

The script prints the web URL and SSH command after the Compose health checks
are running. The initial endpoint is HTTP by public IP. For automatic HTTPS,
set a DNS name to the instance or an Elastic IP, update `deploy/Caddyfile`
with that hostname, and expose port 443 in `deploy/docker-compose.ec2.yml`
before redeploying.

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

This is a simulation, not a production ledger. It has no authentication, authorization, idempotency key, pagination, data retention policy, migration runner, or distributed transaction/outbox. Those are good follow-up additions once the APM data flow is verified. The code avoids putting user emails, transaction descriptions, amounts, or SQL statements in span attributes, so extending it does not accidentally make sensitive business data a default APM dimension.
