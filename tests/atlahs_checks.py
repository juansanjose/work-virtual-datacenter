"""Regression checks for refusals and cached-workload claims; no simulator or Docker required."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
PIN = "fb51a99f908e550318056ebb3e084f3d2fff55bd"


class AtlahsChecks(unittest.TestCase):
    def run_check(self, revision=PIN, submodule=" abc123 sim/backend", oom=False):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            clone = root / "clone"
            for name in (".git", "data", "sim/LogGOPSim", "sim/htsim-backend"):
                (clone / name).mkdir(parents=True)
            for name in ("work.bin", "work.goal"):
                file = clone / "data" / name
                file.write_text("cached workload")
                os.utime(file, (1, 1))
            mock = root / "bin"
            mock.mkdir()
            git = mock / "git"
            git.write_text(f'#!/bin/bash\ncase "$*" in *rev-parse*) echo "{revision}";; *) echo "{submodule}";; esac\n')
            docker = mock / "docker"
            calls = root / "calls"
            docker.write_text(f'''#!/bin/bash
echo "$*" >> "{calls}"
case "$1" in
image) echo sha256:test;;
inspect) echo {str(oom).lower()};;
run) previous=''; for arg in "$@"; do [ "$previous" = --cidfile ] && echo test-cid > "$arg"; previous="$arg"; done
 echo 'Running command: /sim/LogGOPSim/LogGOPSim'; echo 'Running command: /sim/htsim-backend/htsim';;
esac
''')
            git.chmod(0o755)
            docker.chmod(0o755)
            script = (ROOT / "bin/atlahs-quick-test.sh").read_text()
            script = script.replace("CLONE=/srv/vdc/vendor/atlahs", f"CLONE={clone}")
            script = script.replace("/srv/vdc/atlahs-", f"{root}/atlahs-")
            runner = root / "check.sh"
            runner.write_text(script)
            result = subprocess.run(["bash", str(runner)], env={**os.environ, "PATH": f"{mock}:{os.environ['PATH']}"}, text=True, capture_output=True)
            return result, calls.read_text() if calls.exists() else ""

    def test_wrong_revision_stops_before_docker(self):
        result, calls = self.run_check(revision="wrong")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(calls, "")

    def test_uninitialized_submodule_stops_before_docker(self):
        result, calls = self.run_check(submodule="-abc123 sim/backend")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(calls, "")

    def test_cached_artifacts_do_not_require_recent_timestamps(self):
        result, calls = self.run_check()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("may be cached", result.stdout)
        self.assertIn("--memory 8g --memory-swap 8g --cpus 4", calls)

    def test_zero_exit_after_oom_is_not_a_pass(self):
        result, _ = self.run_check(oom=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("OOM-killed", result.stdout)


if __name__ == "__main__":
    unittest.main()
