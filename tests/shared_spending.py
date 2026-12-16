"""Run the real gateway, Users and Money against disposable PostgreSQL databases."""

import json
import os
import socket
import subprocess
import tempfile
import time
import unittest
import uuid
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

ROOT = Path(__file__).resolve().parents[1]
A = "00000000-0000-0000-0000-000000000001"
B = "00000000-0000-0000-0000-000000000002"
C = "00000000-0000-0000-0000-000000000003"


def key():
    return str(uuid.uuid4())


def docker(*args, sql=None):
    return subprocess.run(
        ["docker", *args], input=sql, text=True, check=True, timeout=45,
        stdout=subprocess.PIPE,
    ).stdout.strip()


def available_port():
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        return listener.getsockname()[1]


def wait_ready(check, description):
    for _ in range(150):
        try:
            if check():
                return
        except (URLError, subprocess.CalledProcessError):
            pass
        time.sleep(0.1)
    raise RuntimeError(f"{description} did not become ready")


def stop(service):
    service.terminate()
    try:
        service.wait(timeout=3)
    except subprocess.TimeoutExpired:
        service.kill()
        service.wait()


def launch(stack, binary, **settings):
    port = available_port()
    url = f"http://127.0.0.1:{port}"
    env = dict(os.environ, PORT=str(port), LOG_PATH="", ELASTICSEARCH_API_KEY="",
               ELASTICSEARCH_URL="http://127.0.0.1:1",
               OTEL_EXPORTER_OTLP_ENDPOINT="http://127.0.0.1:1", **settings)
    service = subprocess.Popen([binary], env=env, stdout=subprocess.DEVNULL)
    stack.callback(stop, service)

    def healthy():
        if service.poll() is not None:
            raise RuntimeError(f"{binary.name} exited with {service.returncode}")
        with urlopen(url + "/healthz", timeout=1) as response:
            return response.status == 200

    wait_ready(healthy, binary.name)
    return url


class SharedSpending(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        stack = ExitStack()
        cls.addClassCleanup(stack.close)
        binaries = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        subprocess.run(["go", "build", "-buildvcs=false", "-o", str(binaries) + "/", "./cmd/users",
                        "./cmd/money", "./cmd/external"], cwd=ROOT / "services", check=True)
        cls.container = docker("run", "--rm", "-d", "-p", "127.0.0.1::5432",
                               "-e", "POSTGRES_PASSWORD=demo", "postgres:16-alpine")
        stack.callback(docker, "rm", "-f", cls.container)
        port = docker("port", cls.container, "5432/tcp").split(":")[-1]
        wait_ready(lambda: "accepting connections" in docker(
            "exec", cls.container, "pg_isready", "-h", "127.0.0.1", "-U", "postgres"
        ), "PostgreSQL")
        urls = {}
        for name in ("users", "money"):
            cls.sql("postgres", f"CREATE DATABASE {name}")
            schema = (ROOT / "db" / f"{name}-init.sql").read_text()
            if name == "money" and os.getenv("TEST_EXISTING_VOLUME") == "1":
                # Reproduce the single-user, private-only installation.
                schema = schema[:schema.index(";", schema.index("CREATE INDEX transactions_user_id_date_idx")) + 1]
            cls.sql(name, schema)
            if name == "users":
                if os.getenv("TEST_EXISTING_VOLUME") == "1":
                    cls.sql(name, "ALTER TABLE users DROP COLUMN IF EXISTS recent_page_size")
                    cls.sql(name, f"DELETE FROM users WHERE id='{B}'")
                cls.sql(name, f"INSERT INTO users (id,email,display_name) VALUES "
                              f"('{C}','casey@example.test','Casey')")
            else:
                cls.sql(name, f"INSERT INTO transactions (id,user_id,description,amount,currency) "
                              f"VALUES ('{key()}','{A}','Existing row',-15,'USD')")
            dsn = f"postgres://postgres:demo@127.0.0.1:{port}/{name}?sslmode=disable"
            urls[name] = launch(stack, binaries / name, DATABASE_URL=dsn)
        cls.api = launch(stack, binaries / "external", USERS_URL=urls["users"],
                         MONEY_URL=urls["money"]) + "/api"

    @classmethod
    def sql(cls, database, statement):
        return docker("exec", "-i", cls.container, "psql", "-Atq", "-v", "ON_ERROR_STOP=1",
                      "-U", "postgres", "-d", database, sql=statement)

    def request(self, actor, path, method="GET", data=None, expected=(200,)):
        headers = {"Content-Type": "application/json"}
        if actor:
            headers["X-Demo-User-ID"] = actor
        body = json.dumps(data).encode() if data is not None else None
        try:
            response = urlopen(Request(self.api + path, body, headers, method=method), timeout=5)
        except HTTPError as error:
            response = error
        with response:
            content = response.read()
            self.assertIn(response.status, expected, (method, path, content))
            return json.loads(content) if content else None

    def create(self, actor, path, **fields):
        fields.setdefault("request_id", key())
        return self.request(actor, path, "POST", fields, (200, 201))

    def test_private_smoke(self):
        users = self.request(None, "/users")
        self.assertIn(A, [user["id"] for user in users])
        rows = self.request(None, "/transactions?user_id=" + A)
        self.assertEqual(["Existing row"], [row["description"] for row in rows])

    def test_recent_preferences(self):
        path = "/me/preferences"
        for actor in (A, B):
            self.assertEqual({"recent_page_size": 10}, self.request(actor, path))
        for invalid in (0, 11, 500):
            self.request(A, path, "PATCH", {"recent_page_size": invalid}, (400,))
        for size in (5, 25, 50, 10):
            saved = {"recent_page_size": size}
            self.assertEqual(saved, self.request(A, path, "PATCH", saved))
            self.assertEqual(saved, self.request(A, path))
            self.assertEqual(10, self.request(B, path)["recent_page_size"])
        self.request(None, path, expected=(400,))
        self.request(key(), path, expected=(404,))

    def test_transaction_insights(self):
        path = "/transactions/query"

        def query(**options):
            return self.request(C, path, "POST", {"direction": "asc", **options})

        self.request(None, path, "POST", {}, (400,))
        self.request(key(), path, "POST", {}, (404,))
        for invalid in ({"sort": "unknown"}, {"from": "2026-02-30"},
                        {"min_amount": "90", "max_amount": "10"}, {"page_size": 44}):
            self.request(C, path, "POST", invalid, (400,))
        self.assertEqual([], query()["items"])
        self.sql("money", f"""
            INSERT INTO transactions (id,user_id,description,payee,amount,currency,category,transaction_date)
            VALUES ('{key()}','{C}','Opening','',500,'USD','Income','2025-12-31'),
                   ('{key()}','{C}','Ignore','',300,'EUR','Income','2026-01-01');
            INSERT INTO transactions (id,user_id,description,payee,amount,currency,category,transaction_date,created_at)
            SELECT gen_random_uuid(),'{C}','Groceries ' || n,
                   CASE WHEN n=3 THEN 'A%_Market' ELSE 'Shop' END,
                   -n,'USD','Groceries','2026-01-01'::date + (n-1)/2,
                   '2026-01-01'::timestamptz + n * INTERVAL '1 minute'
            FROM generate_series(1,11) n
        """)
        options = {"from": "2026-01-01", "to": "2026-01-31", "page_size": 5}
        first = query(**options)
        self.assertEqual(["Groceries " + str(i) for i in range(1, 6)],
                         [item["description"] for item in first["items"]])
        self.assertEqual(11, first["period_count"])
        self.assertEqual(500, float(first["opening_balance"]))
        self.assertEqual(434, float(first["points"][-1]["balance"]))
        self.assertEqual(6, len(first["points"]))
        self.assertEqual(66, float(first["total_expenses"]))
        self.assertEqual({"EUR", "USD"}, set(first["currencies"]))
        self.assertEqual("Groceries 11", query(**options, sort="amount")["items"][0]["description"])
        last = query(**options, page=999)
        self.assertEqual((3, 1), (last["page"], len(last["items"])))
        self.request(None, "/transactions/" + last["items"][0]["id"], "DELETE", expected=(204,))
        self.assertEqual(2, query(**options, page=3)["page"])
        subset = query(**options, search="groc", category="Groceries", payee="%_",
                       min_amount="2.50", max_amount="3.00", kind="expense")
        self.assertEqual(1, subset["total"])
        self.assertEqual(-3, float(subset["subtotal"]))
        self.assertEqual(55, float(subset["total_expenses"]))
        self.assertEqual(445, float(subset["points"][-1]["balance"]))
        empty = query(**options, kind="income", page=2)
        self.assertEqual((1, 0), (empty["page"], empty["total"]))
        self.assertEqual(300, float(query(currency="EUR")["total_income"]))
        self.sql("money", f"""
            INSERT INTO transactions (id,user_id,description,amount,currency,transaction_date)
            SELECT gen_random_uuid(),'{C}',repeat('x', 25000),1,'USD','2024-01-01'
            FROM generate_series(1,50)
        """)
        # Even a page larger than the old gateway's 1 MiB cap must remain valid JSON.
        large = query(to="2024-01-01", page_size=50)
        self.assertEqual(50, len(large["items"]))
        self.assertEqual(25000, len(large["items"][-1]["description"]))

    def test_membership(self):
        self.request(None, "/shared-spaces", expected=(400,))
        self.request(key(), "/shared-spaces", expected=(400,))
        create_id = key()
        with ThreadPoolExecutor(max_workers=2) as pool:
            spaces = list(pool.map(lambda _: self.create(
                A, "/shared-spaces", name="Household", request_id=create_id
            ), range(2)))
        self.assertEqual(spaces[0]["id"], spaces[1]["id"])
        space = "/shared-spaces/" + spaces[0]["id"]
        invite = space + "/invitations"
        self.request(A, "/shared-spaces", "POST",
                     {"name": "Different", "request_id": create_id}, (409,))
        self.request(C, space, expected=(404,))
        for email in ("alex@example.test", "unknown@example.test"):
            self.request(A, invite, "POST", {"email": email, "request_id": key()}, (400,))

        for decision, actor in (("cancel", A), ("decline", B), ("accept", B)):
            request_id = key()
            invitation = self.create(A, invite, email=" Blair@example.test ", request_id=request_id)
            replay = self.create(A, invite, email="blair@example.test", request_id=request_id)
            self.assertEqual(invitation["id"], replay["id"])
            self.request(B, space, expected=(404,))
            self.request(A, invite, "POST", {"email": "casey@example.test", "request_id": key()}, (409,))
            inbox = self.request(B, "/notifications")
            matches = [item for item in inbox["items"] if item["invitation_id"] == invitation["id"]]
            self.assertEqual(1, len(matches))
            self.assertEqual(1, inbox["unread_count"])
            read = "/notifications/" + matches[0]["id"] + "/read"
            self.request(C, read, "POST", expected=(404,))
            self.request(B, read, "POST", expected=(204,))
            self.request(B, read, "POST", expected=(204,))
            self.assertEqual(0, self.request(B, "/notifications")["unread_count"])
            action = "/invitations/" + invitation["id"] + "/" + decision
            self.request(C, action, "POST", expected=(404,))
            self.request(B if actor == A else A, action, "POST", expected=(403,))
            self.request(actor, action, "POST")
            self.request(actor, action, "POST")
            self.assertFalse(self.request(B, "/notifications")["items"])
        self.assertEqual(B, self.request(A, space)["member_id"])
        self.assertEqual(A, self.request(B, space)["owner_id"])
        self.request(A, invite, "POST", {"email": "casey@example.test", "request_id": key()}, (409,))
        self.request(C, space, expected=(404,))

    def test_shared_transactions_and_comments(self):
        space = self.create(A, "/shared-spaces", name="Family")
        base = "/shared-spaces/" + space["id"]
        transactions = base + "/transactions"
        fields = {"description": "Groceries", "amount": "-24.90", "currency": "USD",
                  "category": "Groceries", "transaction_date": "2026-12-06", "payee": "Market"}
        create_id = key()
        row = self.create(A, transactions, **fields, request_id=create_id)
        self.assertEqual(A, row["user_id"])
        self.assertEqual(row["id"], self.create(A, transactions, **fields, request_id=create_id)["id"])
        self.request(A, transactions, "POST", dict(fields, amount="-25", request_id=create_id), (409,))
        target = transactions + "/" + row["id"]
        thread = target + "/comments"
        self.create(A, thread, body="Receipt saved")
        self.assertFalse(self.request(B, "/notifications")["items"])
        self.request(B, transactions, expected=(404,))
        self.request(B, thread, expected=(404,))
        invitation = self.create(A, base + "/invitations", email="blair@example.test")
        self.request(B, target, expected=(404,))
        self.request(B, "/invitations/" + invitation["id"] + "/accept", "POST")
        self.assertEqual("Receipt saved", self.request(B, thread)[0]["body"])
        self.assertFalse(self.request(B, "/notifications")["items"])
        self.assertEqual([row["id"]], [r["id"] for r in self.request(B, transactions)])
        self.request(B, target, "PATCH", fields, (403,))
        self.request(B, target, "DELETE", expected=(403,))
        self.request(C, target, expected=(404,))
        self.request(C, thread, "POST", {"body": "No access", "request_id": key()}, (404,))
        self.request(B, transactions, "POST", dict(fields, user_id=A, request_id=key()), (400,))
        self.request(A, target, "PATCH", dict(fields, user_id=B), (400,))
        self.request(A, target, "PATCH", dict(fields, amount="-25.00"))
        self.assertEqual("-25.00", self.request(B, target)["amount"])
        self.assertEqual(row["id"], self.create(A, transactions, **fields, request_id=create_id)["id"])
        self.assertEqual("-25.00", self.request(A, target)["amount"])
        second = self.create(B, transactions, **dict(fields, description="Trip", currency="MXN"))
        second_target = transactions + "/" + second["id"]
        self.request(A, second_target, "DELETE", expected=(403,))
        self.request(A, second_target, "PATCH", fields, (403,))
        self.request(B, second_target, "PATCH", fields)
        self.request(B, second_target, "DELETE", expected=(204,))

        other = self.create(A, "/shared-spaces", name="Different space")
        wrong_target = "/shared-spaces/" + other["id"] + "/transactions/" + row["id"]
        self.request(A, wrong_target, expected=(404,))
        self.request(A, wrong_target + "/comments", expected=(404,))
        for actor in (A, B):
            private = self.request(None, "/transactions?user_id=" + actor)
            self.assertNotIn(row["id"], [entry["id"] for entry in private])
        private_path = "/transactions/" + row["id"]
        self.request(None, private_path, expected=(404,))
        self.request(None, private_path, "PATCH", dict(fields, user_id=A), (404,))
        self.request(None, private_path, "DELETE", expected=(404,))
        self.assertEqual("0", self.sql("money", "SELECT count(*) FROM analytics_outbox "
                                      f"WHERE transaction_id = '{row['id']}'"))

        for text in (" ", "x" * 2001):
            self.request(B, thread, "POST", {"body": text, "request_id": key()}, (400,))
        comment_id = key()
        with ThreadPoolExecutor(max_workers=2) as pool:
            comments = list(pool.map(lambda _: self.create(
                B, thread, body="What did we buy?", request_id=comment_id
            ), range(2)))
        self.assertEqual(comments[0]["id"], comments[1]["id"])
        self.request(B, thread, "POST", {"body": "Changed question", "request_id": comment_id}, (409,))
        self.assertEqual(2, len(self.request(A, thread)))
        inbox = self.request(A, "/notifications")
        self.assertEqual(1, inbox["unread_count"])
        alert = inbox["items"][0]
        self.assertEqual(("comment", B, row["id"], space["id"]),
                         (alert["kind"], alert["actor_id"], alert["transaction_id"], alert["space_id"]))
        self.assertFalse(self.request(B, "/notifications")["items"])
        self.request(A, "/notifications/" + alert["id"] + "/read", "POST", expected=(204,))
        self.assertEqual(0, self.request(A, "/notifications")["unread_count"])
        self.create(A, thread, body="Household items")
        self.assertEqual(1, self.request(B, "/notifications")["unread_count"])
        self.request(A, target, "DELETE", expected=(204,))
        self.request(A, transactions, "POST", dict(fields, request_id=create_id), (404,))
        self.assertFalse(self.request(B, transactions))
        self.assertEqual("0", self.sql("money", "SELECT count(*) FROM shared_comments "
                                      f"WHERE transaction_id = '{row['id']}'"))
        self.request(B, thread, expected=(404,))
        self.request(B, target, expected=(404,))
        for actor in (A, B):
            self.assertFalse(self.request(actor, "/notifications")["items"])

    def test_simultaneous_decisions(self):
        space = "/shared-spaces/" + self.create(A, "/shared-spaces", name="Race")["id"]
        invitation = self.create(A, space + "/invitations", email="blair@example.test")
        path = "/invitations/" + invitation["id"] + "/"

        def decide(actor, action):
            result = self.request(actor, path + action, "POST", expected=(200, 409))
            return result.get("status")

        with ThreadPoolExecutor(max_workers=2) as pool:
            accept = pool.submit(decide, B, "accept")
            cancel = pool.submit(decide, A, "cancel")
            outcomes = [accept.result(), cancel.result()]
        self.assertIn(outcomes, [["accepted", None], [None, "canceled"]])
        current = self.request(A, space)
        self.assertEqual(B if outcomes[0] else None, current["member_id"])
        self.assertIsNone(current["pending_invitation_id"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
