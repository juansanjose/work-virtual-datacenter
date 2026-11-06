"""Fail closed when Docker fails or cannot establish the simulator's OOM state."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]

class CaseChecks(unittest.TestCase):
    def run_case(self, oom='false', docker_exit=0):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            case = root / 'clone/data/case_studies'
            out = case / 'case_study_lgs_vs_htsim'
            out.mkdir(parents=True)
            (case / 'llama_lgs_vs_htsim.bin').write_text('input')
            for name in ['llama_no_os_htsim.tmp', 'llama_os_htsim.tmp', 'llama_lgs.tmp']:
                (out / name).write_text('output')
            mock = root / 'docker'
            mock.write_text(f'''#!/bin/bash
case "$1" in
run)
 prev=''; for arg in "$@"; do [ "$prev" = --cidfile ] && echo test > "$arg"; prev="$arg"; done
 echo 'htsim_1os exit: 0'; echo 'htsim_4os exit: 0'; echo 'loggopsim exit: 0'
 exit {docker_exit};;
inspect) echo {oom};;
esac
''')
            mock.chmod(0o755)
            script = (ROOT / 'bin/atlahs-case-study.sh').read_text().replace('/srv/vdc/vendor/atlahs', str(root/'clone')).replace('/srv/vdc/atlahs-', str(root/'atlahs-'))
            runner = root/'run.sh'; runner.write_text(script)
            result = subprocess.run(['bash',str(runner)],env={**os.environ,'PATH':f'{root}:'+os.environ['PATH']},capture_output=True,text=True)
            verdict=(root/'atlahs-case-study.verdict').read_text()
            return result.returncode, verdict

    def test_success(self):
        rc, verdict = self.run_case()
        self.assertEqual(rc, 0)
        self.assertIn('exit: 0\n', verdict)

    def test_unknown_or_killed_is_failure(self):
        for oom in ('unknown', 'true'):
            with self.subTest(oom=oom):
                rc, verdict = self.run_case(oom=oom)
                self.assertNotEqual(rc, 0)
                self.assertNotIn('exit: 0\n', verdict)

    def test_docker_failure_cannot_pass_with_old_artifacts(self):
        rc, verdict = self.run_case(docker_exit=1)
        self.assertNotEqual(rc, 0)
        self.assertNotIn('exit: 0\n', verdict)

if __name__ == '__main__':
    unittest.main()
