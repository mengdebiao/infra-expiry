#!/usr/bin/env python3
"""Authenticated smoke checks without modifying assets or sending notifications."""
import argparse
import http.cookiejar
import json
from pathlib import Path
import stat
import urllib.error
import urllib.request


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--origin', default='http://localhost:8081')
    parser.add_argument('--credentials', type=Path, required=True,
                        help='private JSON containing username and password')
    args = parser.parse_args()
    info = args.credentials.stat()
    if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077:
        parser.error('credentials file must be a regular private file (0600 or 0400)')
    private = json.loads(args.credentials.read_text())
    origin = args.origin.rstrip('/')
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    csrf = ''
    count = 0

    def request(method, path, body=None, status=200):
        nonlocal count
        headers = {'Origin': origin, 'Accept': 'application/json', 'X-CSRF-Token': csrf}
        raw = None if body is None else json.dumps(body).encode()
        if raw is not None:
            headers['Content-Type'] = 'application/json'
        try:
            response = opener.open(urllib.request.Request(origin+path, raw, headers, method=method), timeout=15)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            if response.status != status:
                raise RuntimeError(f'{method} {path}: HTTP {response.status}, expected {status}')
            payload = response.read()
            content_type = response.headers.get('Content-Type', '')
        count += 1
        media_type = content_type.split(';', 1)[0].strip()
        if media_type == 'application/json' or media_type.endswith('+json'):
            value = json.loads(payload)
            return value.get('data', value)
        if path != '/health/ready' and 'text/html' not in content_type:
            raise RuntimeError(f'{path}: expected SPA HTML')
        return None

    request('GET', '/health/ready')
    request('GET', '/api/v1/domains', status=401)
    login = request('POST', '/api/v1/auth/login', {'username': private['username'], 'password': private['password']})
    csrf = login['csrf_token']
    try:
        for path in ['auth/me', 'dashboard', 'domains', 'servers', 'ssl-monitors', 'groups', 'jobs', 'events',
                     'notifications/deliveries', 'settings/notifications', 'settings/preferences', 'settings/automation',
                     'system/status', 'system/diagnostics']:
            request('GET', '/api/v1/'+path)
        for path in ['/login', '/', '/domains', '/servers', '/ssl', '/groups', '/tools', '/activity', '/system-status', '/settings']:
            request('GET', path)
    finally:
        request('POST', '/api/v1/auth/logout', {})
    request('GET', '/api/v1/auth/me', status=401)
    print(f'{count} 项基础 HTTP 检查通过；未创建、修改或删除资产，未发送通知。')


if __name__ == '__main__':
    main()
