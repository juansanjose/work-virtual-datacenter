"""Exercise installation and reinstallation without touching host services or credentials."""
import contextlib
import importlib.util
import io
import os
from pathlib import Path, PosixPath
import shutil
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch


class InstallationTest(unittest.TestCase):
    def test_install_and_upgrade_preserve_credentials(self):
        source = Path(__file__).resolve().parents[1] / 'bin/install-agent-control.py'
        spec = importlib.util.spec_from_file_location('agent_install', source)
        install = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(install)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for parent in ('etc/systemd/system', 'usr/local/bin'):
                (root / parent).mkdir(parents=True, exist_ok=True)
            binary = root / 'vdc-build'
            binary.write_text('first binary')
            commands = []

            def StagedPath(*parts):
                value = Path(*parts)
                if str(value).startswith(('/etc/', '/srv/', '/usr/local/')):
                    value = root / str(value).lstrip('/')
                return value

            copy = shutil.copy2
            replace = os.replace

            def staged_copy(src, dest):
                dest = StagedPath(dest)
                dest.parent.mkdir(parents=True, exist_ok=True)
                return copy(src, dest)

            def staged_replace(src, dest):
                return replace(StagedPath(src), StagedPath(dest))

            @contextlib.contextmanager
            def healthy(*args, **kwargs):
                commands.append(('health-probe',))
                yield SimpleNamespace(status=200)

            account = SimpleNamespace(pw_uid=os.getuid())
            group = SimpleNamespace(gr_gid=os.getgid())
            with patch.object(install, 'Path', StagedPath), \
                 patch.object(install.os, 'geteuid', return_value=0), \
                 patch.object(install.os, 'chown'), \
                 patch.object(install.os, 'replace', side_effect=staged_replace), \
                 patch.object(install.shutil, 'copy2', side_effect=staged_copy), \
                 patch.object(install.user_accounts, 'getpwnam', return_value=account), \
                 patch.object(install.grp, 'getgrnam', return_value=group), \
                 patch.object(install, 'run', side_effect=lambda *args: commands.append(args)), \
                 patch.object(install.urllib.request, 'urlopen', side_effect=healthy), \
                 patch('sys.argv', ['install', '--binary', str(binary)]), \
                 contextlib.redirect_stdout(io.StringIO()):
                install.main()
                operator = root / 'etc/vdc-agents/tokens/operator'
                original = operator.read_bytes()
                binary.write_text('second binary')
                install.main()
                self.assertEqual(operator.read_bytes(), original)
                self.assertEqual((root / 'usr/local/bin/vdc-agent-control').read_text(), 'second binary')
                self.assertTrue((root / 'usr/local/libexec/vdc-agent-runner').exists())
                self.assertTrue((root / 'etc/systemd/system/vdc-agent-executor.service').exists())
                self.assertIn(('systemctl', 'restart', 'vdc-agent-executor.service'), commands)
                self.assertLess(commands.index(('systemctl', 'restart', 'vdc-agents.service')), commands.index(('health-probe',)))
                self.assertLess(commands.index(('health-probe',)), commands.index(('systemctl', 'restart', 'vdc-agent-executor.service')))


if __name__ == '__main__':
    unittest.main()
