#!/usr/bin/env python3
"""Fetch role secrets into a root-only ephemeral Compose override and start the pinned release."""
import json
import os
import pathlib
import socket
import subprocess
import sys
import urllib.parse

ROOT = pathlib.Path("/opt/coinleaf/release")
RUN = pathlib.Path("/run/coinleaf")


def call(args, **kwargs):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, **kwargs).stdout


def main():
    config = json.loads(pathlib.Path("/etc/coinleaf/config.json").read_text())
    role = config["role"]
    if not config["enabled"]:
        return
    secret = json.loads(call(["aws", "secretsmanager", "get-secret-value", "--region", config["region"],
                              "--secret-id", config["secret_arn"], "--query", "SecretString", "--output", "text"]))
    settings = {"APP_HOST": config["app_host"], "PRIVATE_ZONE": config["private_zone"],
                "PAYMENTS_QUEUE_URL": config["queue_url"], "AWS_REGION": config["region"],
                "AWS_DEFAULT_REGION": config["region"]}
    settings.update({"IMAGE_" + key.upper(): value for key, value in config["images"].items()})
    services = {}

    def env(service, values):
        services.setdefault(service, {}).setdefault("environment", {}).update(values)

    def require(*keys):
        for key in keys:
            if not isinstance(secret.get(key), str) or not secret[key] or "\n" in secret[key]:
                raise ValueError("missing or invalid secret field " + key)

    if role == "app":
        require("OAUTH2_PROXY_CLIENT_ID", "OAUTH2_PROXY_CLIENT_SECRET", "OAUTH2_PROXY_COOKIE_SECRET",
                "OAUTH2_PROXY_OIDC_ISSUER_URL", "COGNITO_HOST", "USERS_DATABASE_URL", "MONEY_DATABASE_URL",
                "ELASTIC_OTLP_ENDPOINT", "ELASTIC_OTLP_API_KEY")
        settings["COGNITO_HOST"] = secret["COGNITO_HOST"]
        logout = "https://" + secret["COGNITO_HOST"] + "/logout?" + urllib.parse.urlencode({
            "client_id": secret["OAUTH2_PROXY_CLIENT_ID"],
            "logout_uri": "https://" + config["app_host"] + "/signed-out"})
        settings["COGNITO_LOGOUT_URL_ENCODED"] = urllib.parse.quote(logout, safe="")
        env("oauth2-proxy", {k: secret[k] for k in ("OAUTH2_PROXY_CLIENT_ID", "OAUTH2_PROXY_CLIENT_SECRET",
                                                   "OAUTH2_PROXY_COOKIE_SECRET", "OAUTH2_PROXY_OIDC_ISSUER_URL")})
        env("external-communications", {"COINLEAF_COGNITO_ISSUER": secret["OAUTH2_PROXY_OIDC_ISSUER_URL"],
                                        "COINLEAF_ADMIN_EMAIL": secret.get("COINLEAF_ADMIN_EMAIL", ""),
                                        "AWS_REGION": config["region"]})
        env("users", {"DATABASE_URL": secret["USERS_DATABASE_URL"]})
        env("money", {"DATABASE_URL": secret["MONEY_DATABASE_URL"],
                      "COINLEAF_COGNITO_ISSUER": secret["OAUTH2_PROXY_OIDC_ISSUER_URL"],
                      "ELASTICSEARCH_URL": secret.get("ELASTICSEARCH_URL", ""),
                      "ELASTICSEARCH_API_KEY": secret.get("ELASTICSEARCH_API_KEY", "")})
    elif role == "payments":
        require("DATABASE_URL", "ELASTIC_OTLP_ENDPOINT", "ELASTIC_OTLP_API_KEY")
        env("payments", {"DATABASE_URL": secret["DATABASE_URL"], "AWS_REGION": config["region"]})
    elif role in ("users", "money", "payments_db"):
        require("POSTGRES_PASSWORD")
        settings["DB_NAME"] = "payments" if role == "payments_db" else role
        env("postgres", {"POSTGRES_PASSWORD": secret["POSTGRES_PASSWORD"]})
        if role in ("users", "money"):
            services["postgres"]["volumes"] = ["./" + role + "-init.sql:/docker-entrypoint-initdb.d/01-schema.sql:ro"]
    else:
        raise ValueError("unknown role")

    if role in ("app", "payments"):
        for collector in ("otel-collector", "docker-metrics"):
            env(collector, {k: secret[k] for k in ("ELASTIC_OTLP_ENDPOINT", "ELASTIC_OTLP_API_KEY")})
        env("docker-metrics", {"OTEL_RESOURCE_ATTRIBUTES": "deployment.environment=split,host.name=" + socket.gethostname()})
        for service in (("external-communications", "users", "money") if role == "app" else ("payments", "mock-stripe")):
            env(service, {"DEPLOYMENT_ENVIRONMENT": "split",
                          "OTEL_RESOURCE_ATTRIBUTES": "deployment.environment=split,host.name=" + socket.gethostname()})

    RUN.mkdir(mode=0o700, exist_ok=True)
    # Compose interpolates dollar signs even in JSON values. Escape them for literal secrets.
    def literal(value):
        if isinstance(value, str):
            return value.replace("$", "$$")
        if isinstance(value, dict):
            return {k: literal(v) for k, v in value.items()}
        if isinstance(value, list):
            return [literal(v) for v in value]
        return value

    override = RUN / "override.json"
    override.write_text(json.dumps(literal({"services": services})))
    os.chmod(override, 0o600)
    docker_config = RUN / "docker"
    docker_config.mkdir(mode=0o700, exist_ok=True)
    envvars = dict(os.environ, **settings, DOCKER_CONFIG=str(docker_config))
    password = call(["aws", "ecr", "get-login-password", "--region", config["region"]])
    call(["docker", "login", "--username", "AWS", "--password-stdin", config["registry"]], input=password, env=envvars)
    compose = ["docker", "compose", "--project-directory", str(ROOT), "-f",
               str(ROOT / ("app.yml" if role == "app" else "payments.yml" if role == "payments" else "database.yml")),
               "-f", str(override)]
    call(compose + ["pull"], env=envvars)
    call(compose + ["up", "-d", "--remove-orphans"], env=envvars)


if __name__ == "__main__":
    try:
        main()
    except Exception:
        # Subprocess output and exception values can contain credentials.
        print("Coinleaf startup failed. Check IAM, release, secret fields and local Docker state via SSM.", file=sys.stderr)
        sys.exit(1)
