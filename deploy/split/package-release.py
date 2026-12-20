#!/usr/bin/env python3
"""Create a release archive from canonical runtime inputs. Never uploads it."""
import argparse
import hashlib
import pathlib
import shutil
import tarfile
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parent.parent


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=pathlib.Path)
    output = parser.parse_args().output.resolve()
    with tempfile.TemporaryDirectory() as directory:
        root = pathlib.Path(directory)
        for name in ("Caddyfile", "app.yml", "payments.yml", "database.yml", "start.py", "mount-db.sh"):
            shutil.copy2(HERE / "release" / name, root / name)
        shutil.copytree(REPO / "deploy/auth", root / "auth")
        for role in ("users", "money"):
            shutil.copy2(REPO / "db" / (role + "-init.sql"), root)
        collector = (REPO / "observability/otel-collector.yml").read_text()
        collector = collector.replace("value: local", "value: split")
        for receiver in ("users", "money", "external", "payments", "mock-stripe"):
            start = collector.index("  filelog/" + receiver + ":")
            end = collector.index("\nprocessors:", start)
            next_receiver = collector.find("\n  filelog/", start + 1)
            if next_receiver != -1:
                end = next_receiver
            section = collector[start:end] + "\n"
            marker = "          parse_from: attributes.level\n"
            if "type: trace_parser" not in section:
                section = section.replace(marker, marker + """      - type: trace_parser
        if: 'attributes.trace_id != nil and attributes.span_id != nil'
        trace_id:
          parse_from: attributes.trace_id
        span_id:
          parse_from: attributes.span_id
""")
            collector = collector[:start] + section + collector[end:]
        collector = collector.replace("  debug:\n    verbosity: basic\n", "").replace(", debug]", "]")
        (root / "otel-collector.yml").write_text(collector)
        (root / "otel-collector.yml").chmod(0o644)
        metrics = (REPO / "observability/docker-metrics.yml").read_text()
        metrics = metrics.replace("  resource_detection:\n", "  resource_detection:\n    override: false\n")
        (root / "docker-metrics.yml").write_text(metrics)
        with tarfile.open(output, "w:gz") as archive:
            for path in sorted(root.rglob("*")):
                archive.add(path, arcname=str(path.relative_to(root)), recursive=False)
    print(hashlib.sha256(output.read_bytes()).hexdigest(), output)


if __name__ == "__main__":
    main()
