#!/usr/bin/env bash
# Local smoke test. Uses synthetic secrets and loopback, never contacts Cognito.
set -euo pipefail
cd "$(dirname "$0")/.."
export APP_HOST=127.0.0.1 COGNITO_HOST=auth.example.invalid
export COGNITO_LOGOUT_URL_ENCODED=https%3A%2F%2Fauth.example.invalid%2Flogout%3Fclient_id%3Ddemo
export OAUTH2_PROXY_OIDC_ISSUER_URL=https://issuer.example.invalid
export OAUTH2_PROXY_CLIENT_ID=demo OAUTH2_PROXY_CLIENT_SECRET=dummy
export OAUTH2_PROXY_COOKIE_SECRET=12345678901234567890123456789012
tmp=$(mktemp -d)
name=coinleaf-auth-test-$$
cleanup() {
  docker rm -f "$name-web" "$name-auth" >/dev/null 2>&1 || true
  docker network rm "$name" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
compose=(docker compose --env-file /dev/null -f docker-compose.yml -f deploy/docker-compose.ec2.yml)
"${compose[@]}" config --format json | python3 -c '
import json, sys
services = json.load(sys.stdin)["services"]
assert "pricing" not in services
assert {k for k,v in services.items() if v.get("ports")} == {"caddy"}
assert {str(p["published"]) for p in services["caddy"]["ports"]} == {"443", "80"}
proxy = services["oauth2-proxy"]
assert "--email-domain=*" in proxy["command"]
assert "--insecure-oidc-allow-unverified-email=false" in proxy["command"]
assert all(not arg.startswith("--authenticated-emails-file") for arg in proxy["command"])
assert all("allowed-emails" not in mount["target"] for mount in proxy.get("volumes", []))
issuer = services["oauth2-proxy"]["environment"]["OAUTH2_PROXY_OIDC_ISSUER_URL"]
assert services["external-communications"]["environment"]["COINLEAF_COGNITO_ISSUER"] == issuer
assert services["money"]["environment"]["COINLEAF_COGNITO_ISSUER"] == issuer
assert "--set-xauthrequest=true" in services["oauth2-proxy"]["command"]
assert not any(flag.startswith("--user-id-claim=") for flag in services["oauth2-proxy"]["command"])
for name in ("oauth2-proxy", "caddy"):
    print(services[name]["image"])
print(*services["oauth2-proxy"]["command"], sep="\n")
' > "$tmp/args"
mapfile -t args < "$tmp/args"
docker network create "$name" >/dev/null
docker run -d --name "$name-auth" --network "$name" --network-alias oauth2-proxy \
  -e OAUTH2_PROXY_OIDC_ISSUER_URL -e OAUTH2_PROXY_CLIENT_ID \
  -e OAUTH2_PROXY_CLIENT_SECRET -e OAUTH2_PROXY_COOKIE_SECRET \
  "${args[0]}" "${args[@]:2}" \
  --skip-oidc-discovery --login-url=https://auth.example.invalid/authorize \
  --redeem-url=https://auth.example.invalid/token --oidc-jwks-url=https://issuer.example.invalid/jwks >/dev/null
caddy_env=(-e APP_HOST -e COGNITO_LOGOUT_URL_ENCODED)
docker run --rm --network none "${caddy_env[@]}" -v "$PWD/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
  "${args[1]}" caddy validate --config /etc/caddy/Caddyfile
# Substitute a local test CA to avoid ACME traffic.
sed '/^\s*tls {/,/^\s\{1\}}$/c\ tls internal' deploy/Caddyfile > "$tmp/Caddyfile"
docker run -d --name "$name-web" --network "$name" -p 127.0.0.1::443 \
  "${caddy_env[@]}" -v "$tmp/Caddyfile:/etc/caddy/Caddyfile:ro" \
  -v "$PWD/deploy/auth:/srv/coinleaf-auth:ro" "${args[1]}" >/dev/null
base="https://$(docker port "$name-web" 443/tcp)"
check() {
  local expected=$1 route=$2 code
  shift 2
  code=$(curl -ksS --max-time 5 -o /dev/null -D "$tmp/headers" -w '%{http_code}' "$base$route" "$@")
  if [[ $code != "$expected" ]]; then
    echo "$route returned $code, expected $expected" >&2
    docker logs "$name-auth"
    docker logs "$name-web"
    exit 1
  fi
}
for attempt in {1..20}; do
  if curl -kfs --max-time 1 -o /dev/null "$base/signed-out"; then break; fi
  sleep 0.5
done
check 302 /
grep -qi "^referrer-policy: same-origin" "$tmp/headers"
grep -qi '^location: /sign-in' "$tmp/headers"
check 200 /sign-in
grep -qi "^content-security-policy: default-src 'none'" "$tmp/headers"
curl -kfsS "$base/sign-in" | grep -q 'href="/oauth2/start"'
check 200 /signed-out
check 200 /auth-assets/auth.css
grep -qi '^content-type: text/css' "$tmp/headers"
check 200 /auth-assets/coinleaf-logo.png
grep -qi '^content-type: image/png' "$tmp/headers"
check 302 /auth-assets/sign-in.html
check 302 /sign-in.html
check 302 /_next/static/example.js
check 302 '/oauth2/start?rd=https://untrusted.example.invalid'
grep -qi '^location: https://auth.example.invalid/authorize?' "$tmp/headers"
grep -q 'code_challenge_method=S256' "$tmp/headers"
grep -qi '^set-cookie: __Host-coinleaf.*HttpOnly.*Secure' "$tmp/headers"
check 401 /api/users -H 'Authorization: Bearer fake' -H 'X-Auth-Request-Email: invited@example.invalid'
check 401 /api/store/checkout/demo
check 401 /api/store/checkout/demo -H 'Origin: https://127.0.0.1' -X POST
check 403 /api/store/checkout/demo -H 'Origin: https://other.example.invalid' -X POST
check 401 /v1/traces -H 'Origin: https://127.0.0.1' -X POST
check 401 /api/transactions -H 'Origin: https://127.0.0.1' -X POST
check 403 /api/transactions -X POST -H 'Origin: https://other.example.invalid'
check 403 /logout -X POST
check 302 /logout -b __Host-coinleaf=fake -X POST -H 'Origin: https://127.0.0.1'
grep -qi '^location: https://auth.example.invalid/logout?client_id=demo' "$tmp/headers"
grep -qi '^set-cookie: __Host-coinleaf=.*Max-Age=0' "$tmp/headers"
docker stop "$name-auth" >/dev/null
check 502 /api/users
echo "EC2 authentication checks passed"
