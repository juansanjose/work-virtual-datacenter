"""Failed SSH must not discard the kubeconfig or report a successful teardown."""
from pathlib import Path
import os
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class TeardownChecks(unittest.TestCase):
    def test_failed_stop_preserves_kubeconfig(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            config = root / "kubeconfig.yaml"
            config.write_text("recovery-config")
            mock = root / "bin"
            mock.mkdir()
            for name, body in (("ssh", "exit 255"), ("kubectl", "exit 0")):
                file = mock / name
                file.write_text("#!/bin/sh\n" + body + "\n")
                file.chmod(0o755)
            script = (ROOT / "bin/lustre-csi-lab-down.sh").read_text().replace(
                "/srv/vdc/lustre-csi-lab/kubeconfig.yaml", str(config))
            runner = root / "down.sh"
            runner.write_text(script)
            result = subprocess.run(["bash", str(runner)], env={**os.environ, "PATH": f"{mock}:{os.environ['PATH']}"}, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertTrue(config.exists())
            self.assertIn("preserving the kubeconfig", result.stdout)


if __name__ == "__main__":
    unittest.main()
