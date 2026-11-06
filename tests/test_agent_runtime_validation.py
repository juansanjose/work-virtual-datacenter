import datetime
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch


source = Path(__file__).resolve().parents[1] / 'bin/validate-agent-runtime.py'
spec = importlib.util.spec_from_file_location('runtime_validation', source)
validation = importlib.util.module_from_spec(spec)
spec.loader.exec_module(validation)


class RuntimeMetadataTest(unittest.TestCase):
    def test_refresh_preserves_approval_and_filters_auth(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            home = root / 'home'
            home.mkdir()
            (home / 'auth.json').write_text(json.dumps({'version': 1, 'providers': {'nous': {'kind': 'fixture'}, 'other': {'kind': 'excluded'}}}))
            profile = root / 'profiles/vdc-go'
            profile.mkdir(parents=True)
            config_path, gate_path = root / 'config.json', root / 'gate.json'
            image = 'nousresearch/hermes-agent@sha256:' + 'a' * 64
            config = dict(image=image, state_dir=str(root / 'state'), profile_root=str(root / 'profiles'), auto_merge=False, pricing={model: dict(input=0.00000015, output=0.0000006, cache_read=0.000000003) for model in validation.MODELS})
            config_path.write_text(json.dumps(config))
            config_path.chmod(0o600)
            original = '2026-11-06T17:43:13+00:00'
            gate = dict(enabled=True, model=validation.MODELS[0], image=image, validated_at=original)
            gate_path.write_text(json.dumps(gate))
            models = [dict(id=model, pricing=dict(prompt='0.00000015', completion='0.0000006', input_cache_read='0.000000003')) for model in validation.MODELS]
            now = datetime.datetime(2026, 11, 7, tzinfo=datetime.timezone.utc)
            validation.refresh(config_path, gate_path, models, home, now)
            self.assertEqual(json.loads(gate_path.read_text()), gate)
            metadata = json.loads((root / 'runtime-metadata.json').read_text())
            self.assertEqual(metadata['validated_at'], now.isoformat())
            self.assertEqual((root / 'runtime-metadata.json').stat().st_mode & 0o777, 0o644)
            actual = gate.copy()
            self.assertFalse(json.loads(config_path.read_text())['auto_merge'])
            self.assertEqual(config_path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(set(json.loads((profile / 'auth.json').read_text())['providers']), {'nous'})
            before = gate_path.read_bytes()
            with self.assertRaises(ValueError):
                validation.refresh(config_path, gate_path, models[:1], home, now)
            self.assertEqual(gate_path.read_bytes(), before)
            # Revoke after the final authorization read, immediately before metadata commits.
            atomic = validation.atomic_json
            def concurrent_operator(path, value, **kwargs):
                if Path(path).name == 'runtime-metadata.json':
                    revoked = dict(gate, enabled=False)
                    gate_path.write_text(json.dumps(revoked))
                    updated = dict(config, auto_merge=True)
                    config_path.write_text(json.dumps(updated))
                atomic(path, value, **kwargs)
            with patch.object(validation, 'atomic_json', side_effect=concurrent_operator):
                validation.refresh(config_path, gate_path, models, home, now)
            self.assertFalse(json.loads(gate_path.read_text())['enabled'])
            self.assertTrue(json.loads(config_path.read_text())['auto_merge'])
            actual['enabled'] = False
            gate_path.write_text(json.dumps(actual))
            with self.assertRaises(ValueError):
                validation.refresh(config_path, gate_path, models, home, now)


if __name__ == '__main__':
    unittest.main()
