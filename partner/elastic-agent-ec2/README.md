# Elastic Agent on EC2

This partner example installs Elastic Agent 9.6.0 in OpenTelemetry Collector mode on Linux x86_64 EC2 instances. It sends host metrics, configured log files, and OTLP traces, metrics, and logs to an Elastic Cloud Managed OTLP Direct endpoint. The optional Docker receiver adds container metrics. The Agent is a systemd service, and the example EC2 user data installs it on new Auto Scaling instances.

## Architecture

```mermaid
flowchart LR
    subgraph AWS["Customer AWS account"]
        direction LR
        ASG["Auto Scaling group<br/>EC2 launch template"]
        SM["AWS Secrets Manager<br/>OTLP writer key"]
        S3["Private S3 bucket<br/>versioned deployment package"]
        ExistingWorkloads["Existing instrumented<br/>workloads"]
        Existing["Existing customer<br/>OTLP Collector"]
        subgraph EC2["Each new EC2 instance"]
            direction TB
            Boot["User data<br/>retrying systemd bootstrap"]
            Java["EDOT Java agent<br/>optional startup hook"]
            App["Instrumented applications<br/>OTLP traces, metrics, logs"]
            Files["Configured log files"]
            Host["Host metrics<br/>CPU, memory, disk, network"]
            Docker["Docker metrics<br/>optional"]
            Agent["Elastic Agent<br/>OTel Collector mode"]
            Boot -->|"installs and configures"| Agent
            Boot -.->|"optional installation"| Java
            Java -.->|"attaches at JVM startup"| App
            App -->|"OTLP HTTP or gRPC"| Agent
            Files -->|"filelog receiver"| Agent
            Host -->|"host metrics receiver"| Agent
            Docker -.->|"docker_stats receiver"| Agent
        end
        ExistingWorkloads -->|"OTLP"| Existing
        ASG -->|"creates instance"| Boot
        S3 -->|"package download"| Boot
        SM -->|"instance role reads key"| Agent
    end
    Existing -->|"Configured OTLP export"| Elastic
    Agent -->|"OTLP over HTTPS<br/>traces, metrics, logs"| Elastic["Elastic Cloud<br/>Managed OTLP endpoint"]
    Elastic --> Views["Elastic Observability<br/>services, traces, logs, dashboards"]
```

The standalone [architecture.mmd](architecture.mmd) contains the diagram for slides and Mermaid editors. An existing OTLP Collector can also export directly to the Managed OTLP endpoint. See [Elastic's reference architecture](https://www.elastic.co/docs/reference/opentelemetry/architecture).

## Prerequisites

- A systemd-based Linux x86_64 AMI with `aws`, `curl`, `python3`, `tar`, `flock`, and `sha512sum` installed. The user-data example also requires `sha256sum`. Agent 9.6.0 and its official x86_64 SHA-512 are pinned in `install.sh`.
- The Elastic Cloud **Managed OTLP Direct endpoint**, an HTTPS hostname without `/v1/...` appended. The installer uses OTLP/HTTP for outbound export. The Managed endpoint and Elasticsearch endpoint are distinct. [Elastic Managed OTLP documentation](https://www.elastic.co/docs/reference/managed-inputs/managed-otlp-endpoint)
- A writer API key stored as the secret's plain text value, or JSON with `ELASTIC_OTLP_API_KEY` or `api_key`. An API key with the APM application's `event:write` privilege is the documented minimum for Managed OTLP. [Elastic OTLP quickstart](https://www.elastic.co/docs/solutions/observability/get-started/quickstart-elastic-cloud-otel-endpoint)
- An EC2 instance profile allowing `secretsmanager:GetSecretValue` for that secret. For the user-data example, allow `s3:GetObject` for the deployment package. If either uses a customer-managed KMS key, grant the instance role `kms:Decrypt` and allow it in the key policy.
- HTTPS connectivity to Elastic's artifact download service, the Managed OTLP endpoint, S3, and Secrets Manager. Private subnets need suitable NAT or endpoints. If using `--docker`, Docker must be available and its socket must exist before the installer runs.

The writer key is fetched at service startup and rendered into a root-only file under `/run/elastic-partner-otel`. It is never placed in EC2 user data. Rotated keys take effect after `sudo systemctl restart elastic-partner-otel.service`.

## Install on an existing host

Copy this package onto the host and run the installer as root:

```bash
sudo ./install.sh \
  --region us-east-1 \
  --endpoint 'https://YOUR-PROJECT.ingest.YOUR-REGION.gcp.elastic.cloud:443' \
  --secret-arn 'arn:aws:secretsmanager:us-east-1:123456789012:secret:YOUR-SECRET' \
  --environment production \
  --log-glob '/var/log/syslog' \
  --log-glob '/var/log/my-app/*.log' \
  --docker
```

Omit `--docker` on hosts without Docker. `--log-glob` can be repeated. The installer defaults to `/var/log/syslog` and `/var/log/messages` when no globs are supplied. It validates the rendered configuration with the downloaded Agent, enables the service, and restores the previous service configuration if activation fails. Repeated runs reuse a previously verified 9.6.0 package.

By default the OTLP receiver listens on `127.0.0.1:4318` for HTTP and `127.0.0.1:4317` for gRPC. Instrumented processes on the host can use those endpoints, for example `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318` with `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`. Applications need instrumentation that produces the desired telemetry. Language auto-instrumentation coverage and startup procedures vary.

For applications in containers, configure a reachable host IPv4 address using `--listen-address` and point the containers to that address. Docker's `host-gateway` mapping is one option. Validate the actual Docker network and restrict access to trusted senders. The example receiver has no inbound authentication or TLS, so do not expose it to untrusted networks. The endpoint to Elastic uses HTTPS.

The host and file-log pipelines attach the EC2 instance ID from IMDSv2, falling back to the hostname if metadata is unavailable. Application OTLP retains the resource attributes supplied by the application.

The default file receiver ships lines as log bodies. Add parsing and trace-context extraction for each application's log format if correlated structured logs are required. It starts at the end of files and has no persistent file-offset storage configured, so lines written while the Agent is stopped may be missed. This example uses an in-memory exporter queue, so buffered telemetry can be lost when the Agent restarts.

## Optional Java auto-instrumentation

The package can install the EDOT Java agent for one selected systemd service. It downloads Java agent 1.14.0 from Maven Central, verifies the pinned SHA-256, and writes a service-specific drop-in and environment file. The application sends OTLP/HTTP to the local Elastic Agent. Java 8 or newer and a supported application framework or library are required. The customer AMI also needs HTTPS access to Maven Central. [EDOT Java setup](https://www.elastic.co/docs/reference/opentelemetry/edot-sdks/java/setup) · [Supported technologies](https://www.elastic.co/docs/reference/opentelemetry/edot-sdks/java/supported-technologies)

For example, install the Collector and configure one selected Java service:

```bash
sudo ./install.sh \
  --region us-east-1 \
  --endpoint 'https://YOUR-PROJECT.ingest.YOUR-REGION.gcp.elastic.cloud:443' \
  --secret-arn 'arn:aws:secretsmanager:us-east-1:123456789012:secret:YOUR-SECRET' \
  --log-glob '/var/log/orders/*.log' \
  --java-unit orders.service \
  --java-service-name orders
```

The script configures the service without restarting it. The JVM loads the agent at its next start. Add `--restart-java` only when restarting that service is acceptable. To add Java instrumentation after the Collector is installed, use:

```bash
sudo ./install-java-auto.sh --unit orders.service --service-name orders
# During an agreed restart window:
sudo systemctl restart orders.service
```

Review the application's startup scripts, systemd `Environment=` and `EnvironmentFile=` values, existing OpenTelemetry SDKs and other Java agents before enabling. The drop-in sets `JAVA_TOOL_OPTIONS`, `OTEL_SERVICE_NAME`, the OTLP HTTP endpoint, and the trace and metric exporters for that service. If the service already sets `JAVA_TOOL_OPTIONS`, pass its existing value using `--java-existing-options` with `install.sh`, or `--existing-java-options` with `install-java-auto.sh`. The script checks systemd environment settings and readable environment files for conflicts, but a launch script can change the environment later. Do not put secrets in command arguments or user data. If the application already has instrumentation, assess duplicate spans before enabling a second agent.

The optional Java configuration leaves application resource attributes and log-exporter settings to the service. File logs remain governed by the Collector's `--log-glob` settings. Java auto-instrumentation covers supported frameworks and libraries. Application-specific spans and log-to-trace correlation can require additional configuration or code.

For a Java workload in a container, package or mount the verified Java agent JAR into the container, supply `JAVA_TOOL_OPTIONS` and `OTEL_*` variables in its deployment configuration, and expose a reachable, restricted host Agent listener. The systemd helper targets host services and does not modify containers. Other languages need runtime-specific setup. Go binaries do not load the Java agent. OpenTelemetry eBPF Instrumentation is a separate option for supported Go workloads, with kernel and privilege requirements. [OpenTelemetry Go zero-code instrumentation](https://opentelemetry.io/docs/zero-code/go/)

## Automatically install on new EC2s

From the directory containing `elastic-agent-ec2`, create a versioned deployment archive and compute the checksum:

```bash
tar -czf elastic-agent-ec2.tar.gz elastic-agent-ec2
sha256sum elastic-agent-ec2.tar.gz
aws s3 cp elastic-agent-ec2.tar.gz s3://YOUR-PRIVATE-BUCKET/partner/elastic-agent-ec2.tar.gz
```

Copy `user-data.example.sh` into an EC2 launch template. Replace the S3 URI, SHA-256, region, Direct endpoint, and secret ARN. Set the log globs and add `--docker` or `--listen-address` if the workload needs them. For a Java systemd service, set `JAVA_UNIT` and `JAVA_SERVICE_NAME` in the example. Set `RESTART_JAVA=true` only if the restart is acceptable. When preserving non-secret JVM options, set `JAVA_OPTIONS_SUPPLIED=true` and `JAVA_EXISTING_OPTIONS`. Use a versioned S3 object key and launch-template version for each release.

EC2 user data runs the setup on initial launch. It creates a systemd bootstrap service that retries failed installation and runs again after reboot. The Agent service also starts automatically after reboot. The AMI must already have the required tools before user data runs. State Manager is another option for reconciling existing hosts and newly registered instances.

## Verify

```bash
sudo systemctl status elastic-partner-bootstrap.service  # user-data deployments
sudo systemctl status elastic-partner-otel.service
sudo journalctl -u elastic-partner-otel.service -n 100 --no-pager
sudo ss -ltn | grep -E ':(4317|4318)[[:space:]]'
```

Generate a known request from an instrumented application, then check Elastic for its trace ID, associated logs if the application emits trace context, and fresh host/application metrics. For Docker, verify container metrics separately. A running process or successful export counter alone does not establish that the expected documents are indexed.

## Partner configuration choices

- **Existing collector** — keep its receivers and pipelines and add a separately named OTLP/HTTP exporter pointing to the Managed endpoint with a writer key. Confirm whether its existing pipelines already include the required host metrics, application traces, and logs before adding collection.
- **EC2 without a collector** — use this Agent example as a host-level edge collector. Configure application instrumentation and file globs for the customer's services.
- **Many hosts or central processing** — a dedicated gateway may be appropriate when centralized routing, redaction, sampling, or network boundaries are required. Design capacity and trace affinity for the customer's workload.

The package is a partner starting point. Test its IAM policy, resource limits, log parsing, network binding, cost, and rollout behavior against a representative non-production environment before adoption.
