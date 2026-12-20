# Coinleaf split AWS deployment

## Outcome

Keep the Compose-based application and existing sign-in, checkout, profiles, and telemetry behavior. Distribute compute across failure domains and remove the Kafka broker and production database containers from the application hosts. Keep the current single-host release available during migration.

## Target architecture

| Tier | Deployment and boundaries |
| --- | --- |
| Public entry | Internet-facing HTTPS ALB in two availability zones, ACM certificate and HTTP-to-HTTPS redirect. The ALB forwards only to Caddy. Caddy retains OAuth2 Proxy and Cognito enforcement, forwards traces, and uses a canonical HTTPS origin. Every application replica shares the OAuth2 cookie secret. |
| Application | Private EC2 Auto Scaling group across two zones, minimum and desired **2**, maximum **4**. Default small burstable x86 instance class is `t3.small`, an operator-adjustable input. Each runs Docker Compose for Caddy, OAuth2 Proxy, Next.js, External Communications, Users, Money and local telemetry. Use ALB target health and average ASG CPU target tracking at **60%**, with a **180-second** warmup. Build images outside those hosts. |
| Payments | One private dedicated EC2 running Payments, mock provider and local telemetry in Compose. App replicas reach it only on the private Payments API port. It alone runs the queue consumer, subscription renewal and a shared incident rehearsal timer. Keep its private address stable or use an operator-supplied stable private DNS record. |
| PostgreSQL | Three private EC2 instances, one each for Users, Money and Payments. Dedicated encrypted EBS storage persists independently of compute. Restrict TCP 5432 to the corresponding application or Payments security group. Use distinct credentials and backups. Existing schemas, records, ownership, sequences and migration ordering must be preserved. |
| Queue | SQS FIFO and FIFO DLQ. Use SQS rather than MSK because there is one producer/consumer flow with per-account ordering and no required replay or Kafka-specific integrations. MSK is the direct Kafka-compatible managed alternative if those requirements change. |
| Access and release | Production EC2 has no public application or database IPs or inbound SSH. Use IAM instance profiles, SSM, immutable images, and versioned deployment configuration. Keep secrets out of source, user data, Terraform plans, and logs. Existing single-host Terraform state and resources stay separate. Private networking needs a route for AWS APIs and Elastic OTLP. |

A dedicated Payments or database host is still a single point of failure for its tier. This project makes the application tier multi-host. It does not promise database or Payments failover. Provisioning several EC2s, an ALB and network egress introduces additional ongoing cost.

## Application requirements

1. Preserve checkout enqueue and pending-status APIs, session behavior across application hosts, normal decline semantics, order and subscription behavior, and trace-correlated logs.
2. Keep Kafka available for existing local and single-host configurations. Select SQS only when `PAYMENTS_QUEUE_URL` is set, using the AWS SDK credential chain and EC2 roles. Configuration failures stop the affected service or produce a visible enqueue error. Do not fall back to publishing into Kafka when SQS is configured.
3. On SQS, use the existing user key as FIFO group ID and a stable hash of account, idempotency key and payload for deduplication. Carry W3C trace headers and the private checkout rehearsal marker as message attributes. Delete only after terminal rehearsal handling or durable real checkout completion. Keep business idempotency in PostgreSQL. Keep retryable failures visible for retry and DLQ. Use long polling and an explicit bound below queue visibility. Preserve Payments transaction outcomes and model SQS as messaging in traces.
4. App replicas forward authenticated demo status and changes to one internal Payments controller with `PAYMENTS_DEMO_REMOTE=true`. On the dedicated Payments host `PAYMENTS_DEMO_ENABLED=true` enables the shared timer and endpoints at `/v1/store/checkout/demo`. An open Store tab sends checkout requests through the browser tracer and the regular checkout endpoint. The Payments consumer applies the shared ramp before the provider call. The reserved rehearsal identity and private queue marker keep these requests out of live checkout records.

## Migration and release gates

1. Validate the new environment separately with dedicated state, a staging hostname and test Cognito configuration. Verify browser sessions across targets. Confirm both targets healthy, exercise scaling, test application target loss, and verify Payments and all three databases are private.
2. Take consistent backups and rehearse restore into fresh encrypted volumes. Stop checkout admission and drain the existing Kafka consumer group. Stop writers and renewal, then take final database dumps. Confirm topic lag and in-flight work are clear before switching. Never run two active payment consumers or renewal workers across the old and new stacks during migration.
3. Restore and verify each database, start the new Payments tier, then enable the app fleet and SQS publication. Smoke-test real and synthetic flows before switching public DNS and Cognito URLs. Confirm queue age, DLQ depth, payment outcomes and backup restore.
4. Before writes resume, rollback by returning traffic to the old stack. After writes resume, freeze writes, reconcile SQS and the updated databases, and restore or reverse-migrate before resuming on the old stack. Retain the old environment and backups until reconciliation and sign-off. Do not apply this new environment or cut over production during implementation.

## Acceptance tests

- A reviewed Terraform plan creates two to four application hosts, a separate Payments host and three private database hosts with durable volumes. Only the ALB accepts public inbound traffic.
- One authenticated session survives routing across application replicas. Unauthorized APIs retain 401 responses. Account/profile behavior remains unchanged.
- Checkout reaches SQS and returns pending. Consumer outcomes match existing behavior. Redelivery creates no duplicate order, a retryable failure is never acknowledged early, and a poison message can reach the DLQ.
- Changing the mode from either app target controls the same Payments ramp. Verify an open Store tab produces browser-to-Payments traces over SQS. Severe mode still reaches 40% at five minutes, and Payments owns the mapping failure and stack trace.
- Compose config, Terraform formatting and validation, and Go tests pass. Cross-review by both developers and independent QA are required. AWS staging exercises and production cutover require actual provisioned resources and are separate release gates.

## Cutover checklist and ownership

| Gate | Owner | Evidence to record |
| --- | --- | --- |
| Staging | Infrastructure + QA | Terraform plan and state location, target health in both zones, ASG warmup and scaling, private reachability, one stack version and session secret across all live app hosts. |
| Data rehearsal | Database operator | Timestamped, encrypted backup for each database, successful restore, key table counts, schema and ownership checks, restore duration, and rollback rehearsal. |
| Freeze and drain | Release lead | Maintenance notice and write freeze, rehearsal stopped, Kafka consumer-group lag at zero, no in-flight checkout retries, and all old writers stopped before the final dump. |
| Restore and smoke | Application + QA | Final backups restored, one active Payments consumer and renewal worker, log-in with an ordinary account, admin profile behavior, checkout pending-to-complete, duplicate delivery, subscription check, Payments trace and DLQ. |
| Traffic switch | Release lead | Valid ACM certificate and Cognito callbacks for the production hostname, DNS switched to ALB, two healthy targets, checkout error/latency and queue depth watched during the observation window. |
| Close or roll back | Release lead | Confirm service and data health before retiring old resources. Record the last safe rollback point. Any rollback following new writes must account for both the latest database state and unfinished SQS messages. |

For validation, compare table counts plus sample key records, sequence positions and constraints. Focus on profiles and shared-space membership for Users, transactions and outbox for Money, and orders, subscriptions and idempotency results for Payments. Exercise a restore from backup before scheduling the live migration. Record data freeze and restore timings from staging for the maintenance estimate.

Observe the new ALB target count, target 5xx, ASG activity, oldest SQS message age, DLQ depth, PostgreSQL disk headroom and the Payments consumer rate during cutover. Stop traffic and keep the prior infrastructure intact if required evidence fails. Once the new stack has accepted writes, DNS alone is insufficient for rollback.

## Capacity and observability

The design starts at six EC2 instances and scales the application tier to eight total instances. Before approving staging costs, include instance-hours, ALB capacity, EBS volumes and backups, private egress, SQS requests and CloudWatch and Elastic ingestion. Record idle memory and CPU-credit behavior on the smallest app instance type before making it the production default.

Run one controlled scale-out and scale-in in staging. Use at least two healthy ALB targets before admitting traffic. Record recovery time if one app host is removed. Track queue age during app scaling separately because adding web hosts does not increase Payments consumer capacity. One app host losing its browser-facing process should fail the ALB readiness check. An outage of a shared database or Payments should be observable without treating every otherwise healthy app host as a machine failure.

References [SQS FIFO groups and visibility](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/sqs-visibility-timeout.html), [SQS duplicate delivery and recovery](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/designing-for-outage-recovery-scenarios.html), [EC2 target tracking](https://docs.aws.amazon.com/autoscaling/ec2/userguide/as-scaling-target-tracking.html), and [ALB health checks for Auto Scaling](https://docs.aws.amazon.com/autoscaling/ec2/userguide/getting-started-elastic-load-balancing.html).
