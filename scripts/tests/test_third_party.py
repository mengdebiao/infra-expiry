"""Dependency notices follow published image targets, independently of the host."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]


class ThirdPartyTests(unittest.TestCase):
    def test_notices_cover_both_image_architectures_and_ignore_host_only_modules(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root/'web').mkdir()
            for name in ['common', 'amd64', 'arm64', 'host', 'goroot']:
                directory = root/name
                directory.mkdir()
                (directory/'LICENSE').write_text('Synthetic BSD license fixture\n')
            go = root/'go'
            go.write_text('''#!/bin/sh
case "$1 $2" in
  "env GOROOT") echo "$FIXTURE_ROOT/goroot";;
  "env GOVERSION") echo go1.27.4;;
  "list -deps")
    echo "example.com/common|v1.0.0|$FIXTURE_ROOT/common"
    case "$GOOS/$GOARCH/$CGO_ENABLED" in
      linux/amd64/0) echo "example.com/amd64|v1.0.0|$FIXTURE_ROOT/amd64";;
      linux/arm64/0) echo "example.com/arm64|v1.0.0|$FIXTURE_ROOT/arm64";;
      *) echo "example.com/host|v1.0.0|$FIXTURE_ROOT/host";;
    esac;;
esac
''')
            go.chmod(0o700)
            pnpm = root/'pnpm'
            pnpm.write_text('#!/bin/sh\nprintf \'[{"dependencies":{}}]\\n\'\n')
            pnpm.chmod(0o700)
            launcher = '''import importlib.util, sys
from pathlib import Path
spec = importlib.util.spec_from_file_location('notices', sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
module.ROOT = Path(sys.argv[2])
module.main()
'''
            env = dict(os.environ, PATH=str(root)+':'+os.environ['PATH'], FIXTURE_ROOT=str(root),
                       GOOS='darwin', GOARCH='arm64', CGO_ENABLED='1')
            result = subprocess.run([sys.executable, '-c', launcher, str(ROOT/'scripts/third-party.py'), str(root)],
                                    env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            manifest = json.loads((root/'third_party/manifest.json').read_text())
            self.assertEqual({item['name'] for item in manifest['components']},
                             {'example.com/common', 'example.com/amd64', 'example.com/arm64', 'Go standard library'})
            self.assertNotIn(str(root), (root/'third_party/manifest.json').read_text())


if __name__ == '__main__':
    unittest.main()
