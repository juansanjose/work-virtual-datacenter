"""Check fresh and configured SONiC readiness without trusting supervisor state."""
from pathlib import Path
import os
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class ReadinessChecks(unittest.TestCase):
    def test_running_daemon_with_stopped_supervisor_entry_is_ready(self):
        with tempfile.TemporaryDirectory() as tmp:
            mock = Path(tmp)
            docker = mock / 'docker'
            docker.write_text('''#!/bin/sh
case "$*" in
*vtysh*) echo 'FRRouting 10.4.1';;
*pgrep*) exit 0;;
*supervisorctl*) echo 'bgpd STOPPED';;
*sh*) echo 1;;
esac
''')
            docker.chmod(0o755)
            sleep = mock / 'sleep'
            sleep.write_text('#!/bin/sh\nexit 0\n')
            sleep.chmod(0o755)
            for running in (True, False):
                with self.subTest(running=running):
                    if not running:
                        docker.write_text(docker.read_text().replace('*pgrep*) exit 0', '*pgrep*) exit 1'))
                    result = subprocess.run(['bash', str(ROOT / 'bin/netlab-wait-ready.sh'), 'clab-test-s1'], env={**os.environ, 'PATH': f'{mock}:{os.environ["PATH"]}'}, capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode, 0 if running else 1, result.stdout + result.stderr)
                    if running:
                        self.assertIn('all 1 nodes ready', result.stdout)

    def test_before_config_waits_for_zebra_and_redis_without_bgpd(self):
        with tempfile.TemporaryDirectory() as tmp:
            mock = Path(tmp)
            docker = mock / "docker"
            docker.write_text("""#!/bin/sh
case "$*" in
*vtysh*) echo 'FRRouting 10.4.1';;
*pgrep*zebra) exit 0;;
*pgrep*bgpd) exit 1;;
*redis-cli*) echo "$TEST_REDIS_REPLY";;
*sh*) echo 1;;
esac
""")
            docker.chmod(0o755)
            sleep = mock / "sleep"
            sleep.write_text("#!/bin/sh\nexit 0\n")
            sleep.chmod(0o755)

            for reply, expected in (("PONG", 0), ("LOADING", 1)):
                with self.subTest(redis_reply=reply):
                    result = subprocess.run(
                        ["bash", str(ROOT / "bin/netlab-wait-ready.sh"), "--before-config", "clab-test-s1"],
                        env={**os.environ, "PATH": f"{mock}:{os.environ['PATH']}", "TEST_REDIS_REPLY": reply},
                        capture_output=True,
                        text=True,
                        timeout=5,
                    )
                    self.assertEqual(result.returncode, expected, result.stdout + result.stderr)


if __name__ == '__main__':
    unittest.main()
