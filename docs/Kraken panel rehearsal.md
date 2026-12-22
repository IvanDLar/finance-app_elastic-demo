# Kraken Cloud Services · Partner Solutions Architect panel rehearsal

**Decision to earn in 40 minutes:** Kraken names a customer, an engineer and a commercial owner for a measured pilot. By its end, a second Kraken engineer can onboard the next customer and run the incident demo unaided. Reserve the final 10 minutes for two-way discussion.

## Discovery and engagement · 0–10 minutes

| Time | Ask it this way | What the answer changes |
|---|---|---|
| 0–2 | “How do you sell observability today? When a customer’s estate doubles, who absorbs the extra platform costs and on-call hours?” | Fixed-fee contracts make margin variance central. For pass-through billing, focus on renewal risk and explaining the bill. |
| 2–4 | “Which mid-market customer has both a renewal date and a workload they want to instrument with OTel? What decision happens on that date, and who signs?” | Select one pilot with urgency, permission and a sponsor. If the incumbent relationship is healthy, look for a new service the customer is bringing online. |
| 4–6 | “Walk me through the last time a customer said a payment was stuck. What could the on-call engineer see, how long until they had an owner, and what did the customer experience?” | Capture a real baseline and the incumbent workflow worth preserving. Use their definition of impact in the demo. |
| 6–8 | “Who owns your existing Elastic deployment? Who could shadow that engineer, then teach the next cohort? What would the practice lead need to see to fund this?” | Identify the technical champion, second operator, commercial owner and explicit success criteria. Ask which residency or access requirement could rule out the pilot. |
| 8–10 | “I heard [customer], [renewal date] and [operational or margin risk]. Have I got that right? Can we judge this pilot on [time to identify the owner], [cost variance] and [independent engineer handoff]?” | Agree targets with the panel. Offer the sequence below and ask them to change one thing before proceeding. |

**For the incumbent champion:** “You already operate Datadog and Dynatrace at scale. Which part of that service do customers renew for? Let’s preserve that workflow and test one OTel workload where you have an unresolved cost or triage problem.” If they cannot name one, ask what would justify revisiting the conversation.

**Proposed engagement, timed backwards from renewal:** Week 1, Kraken’s account lead secures one customer’s consent, bill and incident baseline. Its SE and Elastic instrument one checkout journey and define the SLI. Week 2, the SE leads the incident drill while Elastic observes. In week 3, a second SE repeats it from the runbook, and the practice lead prices the offer using observed volume and labor. At the decision meeting, expand only if the agreed gates pass. Otherwise identify the failed gate and choose remediation or exit.

**Transition:** “You said the hard part is knowing who should act while the customer is still waiting. Let’s put your on-call engineer in that seat.”

## Partner engineer demo · 10–30 minutes

| Demo clock | Show | Say or ask |
|---|---|---|
| 0–2 | Spend at most 20 seconds establishing Kraken’s authorized access to Coinleaf’s customer environment. Then show one pending checkout beside the normal completed outcome or a rehearsed incident capture. | “Coinleaf accepted the checkout. The shopper is still waiting for confirmation. Who gets paged if the storefront looks healthy?” |
| 2–5 | Open the Coinleaf alert and its SLO in a saved incident window. Explain the good event, eligible event and time window in customer language. | “The warning gives the on-call team time to investigate.” Ask, “Would your team page on this, or open a ticket? What would change that decision?” |
| 5–11 | Open the gateway and payments services in APM. Use the service map for orientation, then a known transaction trace. Locate publish to Kafka, consumption by payments and the mock provider call. | “The gateway returns 202 when Kafka acknowledges the message. Where would you look for the time the shopper actually spent waiting?” Contrast the producer-to-consumer gap with time spent in the consumer and provider. |
| 11–15 | Compare one normal trace to the incident trace. Follow the trace ID to a relevant structured log if available. Show the corroborating evidence for the rehearsed cause. | “A long gap points us toward queueing or consumer availability. A long provider span points us downstream.” Ask the partner SE which owner they would page and which observation supports that call. |
| 15–17 | Show recovered checkouts or a saved recovery window. Explain the actual corrective action used in the rehearsal. | “New checkouts are completing inside the agreed time again. What else would you verify before closing the incident?” Outstanding older orders matter too. |
| 17–20 | Give the floor to a Kraken engineer. | “You have a second retail customer tomorrow. Walk me through the first three checks. What changes for that customer?” Leave them the alert definition, trace example, investigation steps and onboarding checklist. |

**Proposed SLI to validate:** percentage of eligible accepted checkouts that reach their agreed terminal outcome within 30 seconds, evaluated over a rolling window. Thirty seconds is illustrative. Define which declines count with the partner, count each logical checkout once, and count overdue pending requests as misses. A success-only duration histogram hides stuck orders. The app’s HTTP request counters and 202 responses alone cannot calculate this indicator. A burn-rate warning concerns the internal error budget. A claim about contractual breach requires the customer’s SLA definition and measurement window.

**Evidence to rehearse:** Coinleaf implements the asynchronous flow, propagates trace context through Kafka headers and records database spans. The consumer stores a result before committing its offset. Confirm a populated trace with both sides of Kafka, one matching log, alert history and recovery before selecting the incident. A gap alone cannot establish broker lag. Confirm lag or a known consumer interruption independently before naming it as the cause. The simulated provider decline is a supported fallback for demonstrating trace investigation; label it a different failure mode.

**Day-before checklist:** Sign in through Cognito, select a shared demo profile, generate synthetic traffic, save a normal and affected checkout trace ID, pin the time range and verify assets through the role used on the call. Keep screenshots of the incident, alert, trace and recovery in presentation order. If the alert or SLI has not been built, identify it as a proposed design and use the captured checkout investigation. If the live view is empty, switch immediately to the saved window. Never present a mock-up as a fired alert. Avoid live fault injection during the interview.

**Transition:** “Your engineer has just run the investigation for one customer. Now let’s decide what Kraken standardizes, what belongs to each customer and what you charge for operating it.”

## Architecture and economics · 30–40 minutes

| Time | Whiteboard or discuss |
|---|---|
| 0–3 | Draw customer A: browser spans and Go traces/metrics → application Collector; five application log files → same Collector → that customer’s managed OTLP endpoint → APM and Discover. Draw Docker socket → Docker stats Collector → same endpoint for container metrics if deployed. Duplicate the design for customer B with separate credentials and destination. Kraken owns the reusable configuration, runbook and on-call process. |
| 3–5 | Propose a customer-owned Cloud organization and region-approved Observability project for each customer requiring that management boundary. Grant named Kraken operators scoped project access; keep organization administration tightly held. Ask who owns billing, offboarding and emergency access. Compare with customer-specific projects in a Kraken-owned organization if shared administration and billing meet the contract. Prove separation with a negative access test and key rotation drill. Avoid promises about physical isolation or an alert console spanning organizations. |
| 5–7 | State the demo limit: one EC2 host, Docker Compose and a single Kafka broker. For a production tier, agree RTO/RPO, distribute critical components across failure domains, test backup restoration, size collector queues for brief outages, monitor rejected and dropped items, and stage version updates on one customer before wider rollout. Select permitted regions for collection, storage and support access. |
| 7–9 | Price one customer from a representative sample. Measure daily ingest by signal and retained GB, model a normal month and a peak month, then apply tier, region and contract rates. Add applicable egress and optional services. Include Kraken labor, infrastructure, escalation coverage and onboarding cost. Model gross margin as (service revenue − delivery cost) / service revenue. Show which assumption moves margin most. |
| 9–10 | “If your budget falls 25%, which promise must survive?” Offer to cut duplicate logs and low-value high-volume signals first, then shorten retention where permitted. Preserve the payment SLI, minimum incident evidence and contracted isolation. Ask whether the partner would sell onboarding at a fixed fee and tuning or 24/7 response as recurring tiers. |

**Whiteboard boundary:** Kibana is where engineers investigate. OTLP carries telemetry. Money’s PostgreSQL outbox publishes transaction documents directly to the finance-transactions Elasticsearch index for business analytics. Keep those transaction records out of the observability cost model unless the proposal explicitly includes them. Cognito controls the Coinleaf demo login. Customer telemetry isolation belongs in the Elastic design. The two seeded application profiles share demo data.

**Commercial example, hypothetical only:** At a monthly service price of $3,000 and total delivery cost of $1,800, gross margin is 40%. If peak ingest adds $450 and price stays fixed, margin falls to 25%. Ask whether Kraken prefers included volume bands, overage terms or a retention change. Compare the same workload, retention, support and coverage against the customer’s actual incumbent bill before claiming savings. Elastic lists ingest, retention and additional billable dimensions. [Observability billing dimensions](https://www.elastic.co/docs/deploy-manage/cloud-organization/billing/elastic-observability-billing-dimensions) · [Serverless pricing](https://www.elastic.co/pricing/serverless-observability/) · [Cloud organizations](https://www.elastic.co/docs/deploy-manage/cloud-organization)

## Two-way conversation · 40–50 minutes

Close the role-play first: “Can we agree on the pilot customer, the Kraken engineer who will lead the second demo, the billing baseline and the decision date?” Leave room for a real objection.

Then ask the panel: “What observable change tells you a partner engineering team has become self-sufficient?” and “Where do partners most often stall between their first technical win and a profitable managed offering?” Use the answers to discuss how you would operate in the role.

**Rehearsal scorecard:** By minute 10, can you repeat one real priority in the panel’s words? By minute 30, can the partner SE explain why an accepted checkout can still be stuck? By minute 40, can the practice lead name the owner, isolation boundary, cost driver and next decision? If time slips, cut the Collector configuration walkthrough first.
