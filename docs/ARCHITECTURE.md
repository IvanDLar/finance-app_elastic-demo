# Microservice architecture

The diagrams describe the current Compose configuration. Solid arrows show
application or data requests; dashed arrows show telemetry or optional flows.

## Application and data

```mermaid
flowchart LR
    Person([User]) -->|Browser| UI["client-ui<br/>Next.js · :3000"]
    UI -->|"HTTP + trace context<br/>:8080"| Gateway["external-communications<br/>Go gateway"]

    Gateway -->|"HTTP :8081"| Users["users<br/>Go"]
    Gateway -->|"HTTP :8082"| Money["money<br/>Go"]
    Gateway -->|"checkout commands"| Kafka["Kafka<br/>payment-requests topic"]
    Kafka -->|"consumer group"| Payments["payments<br/>Go"]
    Gateway -->|"catalog, status, cancellation"| Payments
    Users --> UsersDB[("users-db<br/>PostgreSQL")]
    Money --> MoneyDB[("money-db<br/>PostgreSQL<br/>private transactions + analytics outbox<br/>shared spaces, transactions, notes and notifications")]
    Payments --> PaymentsDB[("payments-db<br/>PostgreSQL<br/>orders + subscriptions")]
    Payments -->|"HTTP :8084"| MockStripe["mock-stripe<br/>separate simulated provider"]
    Money -->|"Analytics documents<br/>finance-transactions"| Analytics["Elasticsearch<br/>local by default; configurable"]
    Load["load-generator<br/>optional load-test profile"] -.->|"HTTP"| Gateway
    Load -.->|"HTTP"| Users
```

The gateway calls Users to validate the owner when creating a transaction and
when checking out. Checkout is accepted asynchronously after Kafka acknowledges
the message; the client polls for the final result. Money is the source of truth for transactions; its
database-backed outbox drives the denormalized Elasticsearch index. The
payment provider is a local simulation: it does not connect to Stripe or
process real payments. Each domain service owns its own database.

For Shared Spending, the gateway validates the selected demo user through Users
and resolves the invitee's email to an ID. Money checks membership and authorship,
stores invitations and notes together with their bell notifications in PostgreSQL,
and limits its Elasticsearch outbox to private transactions. The web client polls
the gateway for updates while visible.

`kafka-init` creates or verifies the three-partition `payment-requests` topic
before the gateway and payment consumer start. Checkout messages use the
canonical user UUID as their Kafka key, so requests for one user go to the same
partition and retain Kafka partition order. Different users can share a
partition. Do not change the partition count without planning key remapping and
ordering across old and new partitions.

The current Kafka image logs show its data directory as `/tmp/kafka-logs`,
while Compose mounts `kafka-data` at `/var/lib/kafka/data`. Consequently the
named volume does not currently protect the broker's log data. Preserve and
migrate the existing broker logs before changing that path or recreating the
broker; otherwise retained messages and consumer offsets can be lost.

## Observability and Elastic destinations

```mermaid
flowchart LR
    Browser["Browser<br/>client-ui"] -->|"OTLP/HTTP traces :4318"| Collector
    subgraph Apps["Go application services"]
        Gateway[external-communications]
        Users[users]
        Money[money]
        Payments[payments]
    end
    Apps -->|"OTLP/HTTP traces + metrics :4318"| Collector["OpenTelemetry Collector<br/>receivers → processors → exporters"]
    Mock["mock-stripe service"] -->|"OTLP/HTTP traces + metrics"| Collector
    Mock -->|"JSON logs"| Logs
    Apps -->|"JSON logs to named volumes"| Logs[("Application log volumes")]
    Logs -->|"filelog receivers"| Collector
    Collector -->|"OTLP/HTTP + API key<br/>configured managed intake"| Cloud["Elastic Cloud OTLP intake"]
    Collector -->|"debug exporter"| Debug["Collector container logs"]
    Cloud --> CloudData[("Managed Elastic data")]
    CloudData --> CloudKibana["Managed Kibana<br/>Observability / Discover"]

    LocalAPM["Local APM Server :8200<br/>available in Compose"] --> LocalES[("Local Elasticsearch :9200")]
    LocalKibana["Local Kibana :5601"] -->|"queries"| LocalES
    Agent["Elastic Agent<br/>optional fleet profile"] -.->|"enrolls using configured Fleet URL"| Fleet["Configured Fleet Server"]
```

The Collector's current exporter uses `ELASTIC_OTLP_ENDPOINT` and
`ELASTIC_OTLP_API_KEY`; it is **not currently configured** to send telemetry
to the local APM Server. The Money analytics index is a separate destination,
controlled by `ELASTICSEARCH_URL`, and defaults to the local Elasticsearch
container. Those settings can point to different Elastic deployments, so the
Kibana instance containing traces may differ from the one containing
`finance-transactions`. Local APM Server and Kibana remain available, but
arrows from the Collector to local APM would require a configuration change.

The `fleet` and `load-test` Compose profiles are optional. Elastic Agent's
configured Fleet destination is separate from the Collector's OTLP pipeline.
See [docker-compose.yml](../docker-compose.yml),
[Collector configuration](../observability/otel-collector.yml), and the
[OpenTelemetry guide](OTEL_OBSERVABILITY_GUIDE.md) for details.
