#!/usr/bin/env python3
"""Render a private OTel configuration from an AWS Secrets Manager writer key."""
import argparse
import ipaddress
import json
import os
from pathlib import Path
import re
import subprocess
import urllib.request


def instance_id():
    """Use IMDSv2 for EC2 identity, with hostname as a local fallback."""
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
    return os.uname().nodename


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--settings', required=True)
    parser.add_argument('--output', required=True)
    args = parser.parse_args()
    settings = json.loads(Path(args.settings).read_text())
    ipaddress.IPv4Address(settings['listen_address'])
    result = subprocess.run(
        ['aws', 'secretsmanager', 'get-secret-value', '--region', settings['region'],
         '--secret-id', settings['secret_arn'], '--query', 'SecretString', '--output', 'text'],
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True, timeout=45, text=True)
    secret = result.stdout.strip()
    try:
        decoded = json.loads(secret)
    except json.JSONDecodeError:
        decoded = secret
    if isinstance(decoded, dict):
        key = decoded.get('ELASTIC_OTLP_API_KEY') or decoded.get('api_key')
    else:
        key = decoded
    if not isinstance(key, str) or not key.strip() or any(c in key for c in '\r\n'):
        raise ValueError('Secret must contain an encoded API key')
    key = key.strip()
    if key.startswith('ApiKey '):
        key = key[7:]
    template = (Path(__file__).resolve().parent / 'collector.yaml').read_text()
    values = {
        '__ENDPOINT__': settings['endpoint'],
        '__AUTHORIZATION__': 'ApiKey ' + key,
        '__HTTP_LISTEN__': settings['listen_address'] + ':4318',
        '__GRPC_LISTEN__': settings['listen_address'] + ':4317',
        '__LOG_FILES__': settings['log_globs'],
        '__ENVIRONMENT__': settings['environment'],
        '__HOST_NAME__': os.uname().nodename,
        '__HOST_ID__': instance_id(),
        '__REGION__': settings['region'],
    }
    config = re.sub(r'__(?:ENDPOINT|AUTHORIZATION|HTTP_LISTEN|GRPC_LISTEN|LOG_FILES|ENVIRONMENT|HOST_NAME|HOST_ID|REGION)__',
                    lambda match: json.dumps(values[match.group()]), template)
    if settings['docker']:
        config = config.replace('  # DOCKER_RECEIVER', '  docker_stats:\n    endpoint: unix:///var/run/docker.sock\n    collection_interval: 30s')
        config = config.replace('    # DOCKER_PIPELINE', '    metrics/docker:\n      receivers: [docker_stats]\n      processors: [memory_limiter, resource/host, batch]\n      exporters: [otlp_http/elastic]')
    output = Path(args.output)
    output.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    temporary = output.with_name(output.name + '.tmp')
    descriptor = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(descriptor, 'w') as handle:
        handle.write(config)
    os.replace(temporary, output)


if __name__ == '__main__':
    try:
        main()
    except Exception:
        raise SystemExit('Could not render configuration. Check the instance role, secret, endpoint and settings.')
