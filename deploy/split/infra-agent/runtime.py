#!/usr/bin/env python3
"""Render the collector configuration into root-only volatile storage."""
import json
import os
import pathlib
import re
import socket
import subprocess
import sys
import urllib.request

BASE = pathlib.Path("/opt/coinleaf/infra-agent")
SETTINGS = pathlib.Path("/etc/coinleaf-edot/settings.json")
COINLEAF = pathlib.Path("/etc/coinleaf/config.json")
RUN = pathlib.Path("/run/coinleaf-edot")


def instance_id():
    """Use IMDSv2 when available. Local hostname remains usable if IMDS is blocked."""
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        request = urllib.request.Request(
            "http://169.254.169.254/latest/api/token", method="PUT",
            headers={"X-aws-ec2-metadata-token-ttl-seconds": "60"})
        with opener.open(request, timeout=1) as response:
            token = response.read().decode()
        request = urllib.request.Request(
            "http://169.254.169.254/latest/meta-data/instance-id",
            headers={"X-aws-ec2-metadata-token": token})
        with opener.open(request, timeout=1) as response:
            value = response.read().decode().strip()
        if re.fullmatch(r"i-[0-9a-f]+", value):
            return value
    except (OSError, ValueError):
        pass
    return socket.gethostname()


def get_secret(settings):
    result = subprocess.run(
        ["aws", "secretsmanager", "get-secret-value", "--region", settings["region"],
         "--secret-id", settings["secret_arn"], "--query", "SecretString", "--output", "text"],
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True, timeout=45)
    secret = json.loads(result.stdout)
    endpoint = secret["ELASTIC_OTLP_ENDPOINT"]
    key = secret["ELASTIC_OTLP_API_KEY"]
    if not isinstance(endpoint, str) or not endpoint.startswith("https://"):
        raise ValueError("invalid endpoint")
    if not isinstance(key, str) or not key or any(c in key for c in "\r\n"):
        raise ValueError("invalid key")
    if any(c in endpoint for c in "\r\n"):
        raise ValueError("invalid endpoint")
    return endpoint, key


def render(template, values):
    # JSON strings are also valid YAML scalars. Replace in one pass so that
    # text supplied by a secret cannot introduce another template marker.
    pattern = r"__(?:HOST_NAME|HOST_ID|REGION|ROLE|ENVIRONMENT|ENDPOINT|AUTHORIZATION)__"
    return re.sub(pattern, lambda match: json.dumps(values[match.group()], ensure_ascii=True), template)


def main():
    settings = json.loads(SETTINGS.read_text())
    role = json.loads(COINLEAF.read_text())["role"]
    if role not in ("app", "payments", "users", "money", "payments_db"):
        raise ValueError("unknown role")
    endpoint, key = get_secret(settings)
    template = (BASE / ("docker.yml" if settings["docker"] else "host.yml")).read_text()
    config = render(template, {
        "__HOST_NAME__": socket.gethostname(), "__HOST_ID__": instance_id(),
        "__REGION__": settings["region"], "__ROLE__": role,
        "__ENVIRONMENT__": settings.get("environment", "production"),
        "__ENDPOINT__": endpoint, "__AUTHORIZATION__": "ApiKey " + key,
    })
    RUN.mkdir(mode=0o700, parents=True, exist_ok=True)
    os.chmod(RUN, 0o700)
    temporary = RUN / "config.yml.tmp"
    fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as output:
        output.write(config)
    os.replace(temporary, RUN / "config.yml")
    redaction = RUN / "redact"
    fd = os.open(redaction, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as output:
        output.write(key)


def run_collector():
    key = (RUN / "redact").read_text()
    if not key:
        raise ValueError("missing redaction key")
    process = subprocess.Popen(
        [str(BASE / "elastic-agent/otelcol"), "--config=" + str(RUN / "config.yml")],
        cwd=BASE / "elastic-agent", stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        env=dict(os.environ, ELASTIC_AGENT_OTEL="true"))
    for line in process.stdout:
        message = line.decode(errors="replace").replace(key, "[REDACTED]")
        print(message.rstrip(), flush=True)
    return process.wait()


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["--run"]:
            sys.exit(run_collector())
        main()
    except Exception:
        # Never emit AWS output, configuration, or exception values.
        print("Unable to prepare Coinleaf EDOT runtime configuration.", file=sys.stderr)
        sys.exit(1)
