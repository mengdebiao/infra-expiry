import http.server
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
import unittest

SCRIPT = Path(__file__).resolve().parents[1]/'smoke.py'


class SmokeTests(unittest.TestCase):
    def test_expected_unauthorized_problem_json_is_accepted_without_asset_mutations(self):
        operations = []
        class Handler(http.server.BaseHTTPRequestHandler):
            authenticated = False
            def log_message(self, *args):
                pass
            def do_GET(self):
                operations.append(('GET', self.path))
                if self.path.startswith('/api/') and not self.authenticated:
                    self.send(401, {'status': 401}, 'application/problem+json')
                elif self.path.startswith('/api/') or self.path.startswith('/health/'):
                    self.send(200, {'data': {}}, 'application/json')
                else:
                    self.send(200, '<html>Fixture SPA</html>', 'text/html')
            def do_POST(self):
                operations.append(('POST', self.path))
                self.rfile.read(int(self.headers.get('Content-Length', '0')))
                Handler.authenticated = self.path.endswith('/login')
                self.send(200, {'data': {'csrf_token': 'fixture-csrf'}}, 'application/json')
            def send(self, code, data, content_type):
                body = (json.dumps(data) if 'json' in content_type else data).encode()
                self.send_response(code)
                self.send_header('Content-Type', content_type)
                self.send_header('Content-Length', str(len(body)))
                self.end_headers()
                self.wfile.write(body)
        server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        with tempfile.TemporaryDirectory() as directory:
            private = Path(directory)/'credentials.json'
            private.write_text(json.dumps({'username': 'fixture', 'password': 'fixture-only-private-password'}))
            private.chmod(0o600)
            result = subprocess.run(['python3', str(SCRIPT), '--origin', f'http://127.0.0.1:{server.server_port}',
                                     '--credentials', str(private)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn('fixture-only-private-password', result.stdout+result.stderr)
            self.assertEqual([p for method, p in operations if method == 'POST'],
                             ['/api/v1/auth/login', '/api/v1/auth/logout'])


if __name__ == '__main__':
    unittest.main()
