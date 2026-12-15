#!/usr/bin/env python3
"""Create a sample search index once and populate it with synthetic transactions."""
import datetime
import json
import random
import sys
import urllib.error
import urllib.request

BASE = "http://localhost:9200"
INDEX = "demo-user-transactions"


def request(method, path, body=None, content_type="application/json"):
    data = None if body is None else body.encode()
    req = urllib.request.Request(BASE + path, data=data, method=method,
                                 headers={"Content-Type": content_type})
    with urllib.request.urlopen(req, timeout=30) as response:
        return json.load(response)


mapping = {
    "settings": {"number_of_shards": 2, "number_of_replicas": 2},
    "mappings": {"dynamic": "strict", "properties": {
        "transaction_id": {"type": "keyword"}, "user_id": {"type": "keyword"},
        "title": {"type": "text", "fields": {"keyword": {"type": "keyword"}}},
        "bank": {"type": "text", "fields": {"keyword": {"type": "keyword"}}},
        "notes": {"type": "text"}, "currency": {"type": "keyword"},
        "category": {"type": "keyword"}, "quantity": {"type": "scaled_float", "scaling_factor": 100},
        "transaction_date": {"type": "date"},
    }},
}

examples = [
    ("Coffee and pastries", "food", "Breakfast with colleagues at the neighborhood cafe"),
    ("Weekly groceries", "groceries", "Fresh vegetables, fruit and supplies for dinner"),
    ("Electricity bill", "utilities", "Monthly electricity payment for the apartment"),
    ("Train ticket", "transport", "Commuting to the office by train"),
    ("Movie night", "entertainment", "Cinema tickets for a weekend with friends"),
    ("Monthly salary", "income", "Salary deposit from employer"),
    ("Bookstore purchase", "shopping", "Books on programming and personal finance"),
    ("Medical appointment", "health", "Routine checkup and pharmacy expenses"),
    ("Restaurant dinner", "food", "Dinner with family at a local restaurant"),
    ("Internet service", "utilities", "Monthly home internet subscription"),
]


def main():
    try:
        request("PUT", "/" + INDEX, json.dumps(mapping))
    except urllib.error.HTTPError as exc:
        print("Index creation failed; no documents were written:", exc.read().decode(), file=sys.stderr)
        return 1
    rng = random.Random(42)
    lines = []
    start = datetime.date(2026, 7, 1)
    for i in range(1, 201):
        title, category, notes = examples[(i - 1) % len(examples)]
        amount = round(rng.uniform(5, 350), 2) * (1 if category == "income" else -1)
        doc = {"transaction_id": f"txn-{i:04d}", "user_id": f"user-{(i % 5) + 1:03d}",
               "title": title, "bank": rng.choice(["Northstar Bank", "Cedar Credit Union", "Metro Bank"]),
               "currency": rng.choice(["USD", "MXN", "EUR"]), "quantity": amount,
               "category": category, "notes": notes,
               "transaction_date": (start + datetime.timedelta(days=i % 155)).isoformat()}
        lines.extend([json.dumps({"create": {"_index": INDEX, "_id": doc["transaction_id"]}}), json.dumps(doc)])
    try:
        result = request("POST", "/_bulk?refresh=wait_for", "\n".join(lines) + "\n", "application/x-ndjson")
        if result.get("errors"):
            print(json.dumps([x for x in result["items"] if x["create"].get("error")], indent=2), file=sys.stderr)
            return 1
    except (urllib.error.URLError, TimeoutError) as exc:
        print(f"Bulk load failed after index creation: {exc}. Inspect {INDEX} before retrying.", file=sys.stderr)
        return 1
    print(f"Created {INDEX} and indexed {len(lines) // 2} synthetic transactions.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
