"""The retirement audit must reject a changed archive and accept retired VM absence."""
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
import yaml

ROOT = Path(__file__).resolve().parents[1]

class RetirementChecks(unittest.TestCase):
    def check_archive(self, corrupt=False):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            for directory in ('bin','inventory','recovered/vm-configs'):
                (root/directory).mkdir(parents=True)
            backup=root/'backup.vma.zst'; backup.write_bytes(b'validated archive')
            digest=hashlib.sha256(backup.read_bytes()).hexdigest()
            if corrupt: backup.write_bytes(b'changed archive')
            (root/'inventory/retirement.yaml').write_text(yaml.safe_dump({'assets':[{'id':110,'name':'old','state':'retired','backup_path':str(backup),'backup_sha256':digest,'backup_verified':'zstd-test + vma-verify'}]}))
            (root/'recovered/vm-configs/vm-110-old.conf').write_text('captured')
            script=root/'bin/verify-retirement.sh'; script.write_text((ROOT/'bin/verify-retirement.sh').read_text())
            for name,body in {'qm':'case "$2" in 100|101|102) echo "status: running";; *) exit 1;; esac','zfs':'exit 1'}.items():
                p=root/'bin'/name;p.write_text('#!/bin/bash\n'+body+'\n');p.chmod(0o755)
            return subprocess.run(['bash',str(script)],env={**os.environ,'PATH':str(root/'bin')+':'+os.environ['PATH']},capture_output=True,text=True)
    def test_absent_retired_vm_with_verified_backup(self):
        result=self.check_archive();self.assertEqual(result.returncode,0,result.stdout+result.stderr)
    def test_changed_backup_refuses_retirement(self):
        result=self.check_archive(corrupt=True);self.assertNotEqual(result.returncode,0);self.assertIn('FAIL  110 independent backup',result.stdout)

if __name__=='__main__':unittest.main()
