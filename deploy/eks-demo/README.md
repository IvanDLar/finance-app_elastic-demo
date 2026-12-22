# Coinleaf Payments autoscaling rehearsal

This stack creates a separate EKS Auto Mode cluster, VPC, and ECR repository.
It uses its own Terraform state, kubeconfig, Kafka broker, topic, and consumer
group. The existing EC2/Cognito deployment does not participate in the
rehearsal. The worker runs the same billing-country mapper as Coinleaf and
processes synthetic checkouts without a database or renewal scheduler.

## Provision and deploy

Use a named AWS deployment profile with permission to create the dedicated
IAM roles, pass them to EKS, and manage the project’s EKS, VPC and ECR
resources. The IAM resources are `CoinleafEksDemoCluster` and
`CoinleafEksDemoNode`. The cluster uses private worker subnets, one demo NAT
gateway, and an authenticated public Kubernetes API restricted to a trusted
IPv4 /32. The cluster, NAT and worker nodes incur AWS charges. The repository
contains only rebuildable demo images.

From the repo root, with Terraform, Docker with Buildx, AWS CLI, kubectl,
Helm and Python 3 available:

```bash
export AWS_PROFILE=your-eks-deploy-profile
terraform -chdir=deploy/eks-demo/terraform init
terraform -chdir=deploy/eks-demo/terraform plan -var="admin_cidr=YOUR_IP/32" -out=demo.tfplan
terraform -chdir=deploy/eks-demo/terraform apply demo.tfplan
./deploy/eks-demo/deploy
```

The deploy script uses the managed OTLP endpoint and key from
`ELASTIC_OTLP_ENDPOINT` and `ELASTIC_OTLP_API_KEY` in the environment or the
repo’s local `.env`. Use `COINLEAF_ENV_FILE` to point a separate checkout at
the existing local file. It sends them to a Kubernetes Secret via stdin.
EDOT collects cluster events, node and container metrics, application logs,
and OTLP spans. The dedicated kubeconfig is `deploy/eks-demo/.kubeconfig`.

## Run the demo

In one terminal:

```bash
export KUBECONFIG="$PWD/deploy/eks-demo/.kubeconfig"
kubectl get nodes -l karpenter.sh/nodepool=payments-demo -w
```

In another terminal, publish a burst with 40% of the messages exercising the
`US` → `USA` mapping regression:

```bash
./deploy/eks-demo/burst 2400 40
```

The broker spreads the burst across twelve partitions. KEDA reads lag for
`coinleaf-rehearsal-workers`, and the Payments deployment can grow from one
to six replicas. Each replica needs a different worker node. The workers are
deliberately paced at 350ms per event so the backlog can be shown live. Watch
lag with the consumer group tool:

```bash
kubectl -n coinleaf-eks-demo exec deployment/kafka -- \
  /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server localhost:9092 \
  --describe --group coinleaf-rehearsal-workers
kubectl -n coinleaf-eks-demo get hpa,pods
```

In Elastic, filter Kubernetes events and infrastructure metrics to cluster
`coinleaf-payments-demo`. Open **Payments → Transactions → Request →
payments.process** in environment `eks-payments-demo`, and compare failure
rate with node count. In a failed trace, open `payments.map_request` for the
country mismatch and Go stack. Use the trace’s pod and node metadata to
find the corresponding worker. Mock Stripe serves successful synthetic
checkouts and is outside the failure path.

Publish a small healthy burst with `./deploy/eks-demo/burst 120 0` after the
faulty batch drains to show recovery. KEDA scales down after the idle
window, and EKS consolidates empty worker nodes. Allow time for node
provisioning and Elastic indexing when rehearsing. The single demo broker
uses disposable storage. Restarting it clears the backlog and requires a
rerun of the deploy script to recreate the topic.

## Teardown

When finished, review a destroy plan for this dedicated Terraform stack.
The plan should list only demo infrastructure and the demo image
repository. Preserve the local demo state until teardown is complete.
