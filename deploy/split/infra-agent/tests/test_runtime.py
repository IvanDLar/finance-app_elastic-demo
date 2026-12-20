import importlib.util
import json
import os
import pathlib
import tempfile
import unittest
from unittest.mock import patch

ROOT = pathlib.Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("edot_runtime", ROOT / "runtime.py")
runtime = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runtime)


class RuntimeTests(unittest.TestCase):
    def test_render_escapes_values_without_recursive_substitution(self):
        self.assertEqual(
            runtime.render("value: __AUTHORIZATION__", {"__AUTHORIZATION__": 'ApiKey "x" __ROLE__'}),
            'value: "ApiKey \\"x\\" __ROLE__"')

    def test_runtime_config_is_private_and_role_specific(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            settings = root / "settings.json"
            settings.write_text(json.dumps({"region": "us-east-1", "docker": True,
                                            "secret_arn": "example", "environment": "production"}))
            config = root / "coinleaf.json"
            config.write_text('{"role":"payments_db"}')
            with patch.multiple(runtime, BASE=ROOT, SETTINGS=settings, COINLEAF=config, RUN=root / "run"), \
                 patch.object(runtime, "get_secret", return_value=("https://example.com", "dummy-key")), \
                 patch.object(runtime, "instance_id", return_value="i-123"):
                runtime.main()
            rendered = (root / "run/config.yml").read_text()
            self.assertIn('value: "payments_db"', rendered)
            self.assertIn("docker_stats:", rendered)
            self.assertIn('Authorization: "ApiKey dummy-key"', rendered)
            self.assertEqual(os.stat(root / "run/config.yml").st_mode & 0o777, 0o600)
            self.assertEqual(os.stat(root / "run/redact").st_mode & 0o777, 0o600)
            self.assertEqual(os.stat(root / "run").st_mode & 0o777, 0o700)

    def test_host_only_has_no_docker_receiver(self):
        self.assertNotIn("docker_stats", (ROOT / "host.yml").read_text())
        self.assertNotIn("filelog", (ROOT / "docker.yml").read_text())
        self.assertNotIn("otlp:", (ROOT / "docker.yml").read_text())


if __name__ == "__main__":
    unittest.main()
