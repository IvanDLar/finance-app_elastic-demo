#!/bin/bash
# Operator-run. Requires pre-created private ECR repositories.
set -euo pipefail
if [ "$#" -ne 4 ]; then
  echo "Usage: $0 REGION REGISTRY RELEASE_TAG OUTPUT_TFVARS_JSON" >&2
  exit 2
fi
region=$1 registry=$2 tag=$3 output=$4
prefix=${COINLEAF_ECR_PREFIX:-coinleaf}
[[ $prefix =~ ^[a-z0-9]+([._/-][a-z0-9]+)*$ ]] || exit 2
[[ $registry =~ ^[0-9]{12}\.dkr\.ecr\.[a-z0-9-]+\.amazonaws\.com$ ]] || exit 2
[[ $tag =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,100}$ ]] || exit 2
repo=$(cd "$(dirname "$0")/../.." && pwd)
aws ecr get-login-password --region "$region" | docker login --username AWS --password-stdin "$registry"
for key in caddy oauth2_proxy client_ui external users money payments mock_stripe collector docker_metrics postgres; do
  image="$registry/$prefix/$key:$tag"
  case "$key" in
    client_ui)
      docker build --platform linux/amd64 -t "$image" \
        --build-arg NEXT_PUBLIC_COGNITO_ENABLED=true \
        --build-arg NEXT_PUBLIC_API_BASE_URL=/api \
        --build-arg NEXT_PUBLIC_OTEL_TRACES_ENDPOINT=/v1/traces \
        --build-arg NEXT_PUBLIC_DEPLOYMENT_ENVIRONMENT=split "$repo/client" ;;
    external|users|money|payments|mock_stripe)
      service=${key/_/-}
      docker build --platform linux/amd64 -t "$image" --build-arg "SERVICE=$service" "$repo/services" ;;
    *)
      case "$key" in
        caddy) upstream=caddy:2.11.9-alpine ;;
        oauth2_proxy) upstream=quay.io/oauth2-proxy/oauth2-proxy:v7.15.6 ;;
        docker_metrics) upstream=otel/opentelemetry-collector-contrib:0.166.0 ;;
        collector) upstream=otel/opentelemetry-collector-contrib:0.119.0 ;;
        postgres) upstream=postgres:16-alpine ;;
      esac
      docker pull --platform linux/amd64 "$upstream"
      docker tag "$upstream" "$image" ;;
  esac
  docker push "$image"
done
python3 - "$region" "$tag" "$output" "$prefix" <<'PY'
import json, subprocess, sys
region, tag, output, prefix = sys.argv[1:]
images = {}
for key in "caddy oauth2_proxy client_ui external users money payments mock_stripe collector docker_metrics postgres".split():
    repository = prefix + "/" + key
    digest = subprocess.check_output(["aws", "ecr", "describe-images", "--region", region,
        "--repository-name", repository, "--image-ids", "imageTag=" + tag,
        "--query", "imageDetails[0].imageDigest", "--output", "text"], text=True).strip()
    images[key] = {"repository": repository, "digest": digest}
with open(output, "w") as f:
    json.dump({"images": images}, f, indent=2)
    f.write("\n")
PY
