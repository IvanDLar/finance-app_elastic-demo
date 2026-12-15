#!/usr/bin/env python3
"""Generate opt-in, persistent transaction traffic through the gateway."""
import datetime
import json
import os
import random
import signal
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request


def config():
    users = int(os.getenv('LOAD_USERS', '5'))
    interval = float(os.getenv('LOAD_INTERVAL_SECONDS', '30'))
    cycles = int(os.getenv('LOAD_CYCLES_PER_USER', '0'))
    if not 1 <= users <= 1000 or interval <= 0 or cycles < 0:
        raise ValueError('LOAD_USERS must be 1–1000, LOAD_INTERVAL_SECONDS > 0, and LOAD_CYCLES_PER_USER >= 0')
    return users, interval, cycles


def request(method, url, payload=None):
    data = None if payload is None else json.dumps(payload).encode()
    req = urllib.request.Request(url, data=data, method=method, headers={'Content-Type': 'application/json'})
    with urllib.request.urlopen(req, timeout=10) as response:
        return json.load(response)


def prepare_users(users_url, count):
    existing = {u['email']: u['id'] for u in request('GET', users_url + '/v1/users')}
    ids = []
    for i in range(1, count + 1):
        email = f'loadtest-{i:04d}@example.test'
        if email not in existing:
            try:
                existing[email] = request('POST', users_url + '/v1/users', {
                    'email': email, 'display_name': f'Load Test {i:04d}', 'tier': 'standard',
                })['id']
            except urllib.error.HTTPError:
                # Another generator may have created the same user concurrently.
                existing = {u['email']: u['id'] for u in request('GET', users_url + '/v1/users')}
                if email not in existing:
                    raise
        ids.append(existing[email])
    return ids


def worker(number, user_id, api, interval, cycles, stop):
    rng = random.Random()
    # Spread the first burst out while still keeping all users active concurrently.
    if stop.wait(rng.uniform(0, min(interval, 2))):
        return
    completed = 0
    while not stop.is_set() and (cycles == 0 or completed < cycles):
        started = time.monotonic()
        try:
            payload = {
                'user_id': user_id, 'description': f'[loadtest] Simulated purchase {number}',
                'payee': 'Synthetic merchant', 'amount': f'-{rng.randint(100, 10000) / 100:.2f}',
                'currency': 'USD', 'category': 'Shopping',
                'transaction_date': datetime.date.today().isoformat(),
            }
            request('POST', api + '/api/transactions', payload)
            print(f'user={number} operation=create result=ok', flush=True)
        except (urllib.error.URLError, TimeoutError, OSError, ValueError) as exc:
            print(f'user={number} operation=create result=error error={type(exc).__name__}', flush=True)
        try:
            query = urllib.parse.urlencode({'user_id': user_id})
            request('GET', api + '/api/transactions?' + query)
            print(f'user={number} operation=list result=ok', flush=True)
        except (urllib.error.URLError, TimeoutError, OSError, ValueError) as exc:
            print(f'user={number} operation=list result=error error={type(exc).__name__}', flush=True)
        completed += 1
        if cycles and completed >= cycles:
            break
        stop.wait(max(0, interval - (time.monotonic() - started)))


def main():
    try:
        count, interval, cycles = config()
        api = os.getenv('GATEWAY_URL', 'http://external-communications:8080').rstrip('/')
        users_url = os.getenv('USERS_URL', 'http://users:8081').rstrip('/')
        ids = prepare_users(users_url, count)
    except (ValueError, KeyError, urllib.error.URLError, OSError) as exc:
        print(f'load generator startup failed: {type(exc).__name__}: {exc}', file=sys.stderr, flush=True)
        return 1
    stop = threading.Event()
    signal.signal(signal.SIGTERM, lambda *_: stop.set())
    signal.signal(signal.SIGINT, lambda *_: stop.set())
    print(f'load generator started: users={count} interval_seconds={interval} cycles_per_user={cycles} (0 means unlimited)', flush=True)
    threads = [threading.Thread(target=worker, args=(i, user_id, api, interval, cycles, stop)) for i, user_id in enumerate(ids, 1)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
    print('load generator stopped', flush=True)
    return 0


if __name__ == '__main__':
    sys.exit(main())
