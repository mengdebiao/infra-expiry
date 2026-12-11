import { statusFixture } from './status-fixtures.ts';
import test from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { createClient } from '../src/api.ts';
import {
  prepareAsset,
  blankAsset,
  jobLabel,
  statusLabel,
} from '../src/forms.ts';
import * as forms from '../src/forms.ts';

test('server prices reject more than two decimals without limiting configuration precision', () => {
  for (const price of ['发烧的方法', '1.001', '-1', '1e3', '12中文34']) {
    assert.throws(() => prepareAsset('servers', { ...blankAsset('servers'), name: 'VM', renewal_price: price }));
  }
  const draft = blankAsset('servers');
  draft.name = 'VM';
  draft.renewal_price = '12345678901234567890.01';
  draft.configuration.memory_size = '0.125';
  const payload = prepareAsset('servers', draft);
  assert.equal(payload.renewal_price, '12345678901234567890.01');
  assert.equal(payload.configuration.memory_size, '0.125');
});

test('duplicate asset errors explain the conflict in Chinese while retaining HTTP status', async () =>
  fixture(async (client) => {
    await assert.rejects(client.save('domains', undefined, { name: 'example.com' }), (error: any) => {
      assert.equal(error.status, 409);
      assert.match(error.message, /域名/);
      assert.match(error.message, /已存在/);
      assert.match(error.message, /编辑/);
      return true;
    });
  }, () => ({ status: 409, body: { title: 'Conflict', status: 409, detail: 'Resource already exists' } })));

const session = {
  user: { username: 'operator' },
  expires: '2026-12-10T09:00:00Z',
  absolute_expires: '2026-12-14T09:00:00Z',
  csrf_token: 'csrf-test',
};
async function fixture(
  run: (client: any, calls: any[]) => Promise<void>,
  response?: (path: string) => { status?: number; body: unknown },
) {
  const calls: any[] = [];
  const server = createServer(async (req, res) => {
    let body = '';
    for await (const part of req) body += part;
    calls.push({
      url: req.url,
      method: req.method,
      headers: req.headers,
      body: body ? JSON.parse(body) : undefined,
    });
    const result = response?.(req.url ?? '') ?? {
      body: {
        data: req.url?.includes('/auth/')
          ? session
          : { list: [], total: 0, page: 1, size: 20 },
      },
    };
    res.writeHead(result.status ?? 200, { 'content-type': 'application/json' });
    res.end(JSON.stringify(result.body));
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address() as { port: number };
  try {
    await run(createClient(`http://127.0.0.1:${address.port}/api/v1`), calls);
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
}

test('initializes the single operator session and sends CSRF on native mutation', async () =>
  fixture(async (client, calls) => {
    const restored = await client.restore();
    assert.deepEqual(restored, session);
    assert.deepEqual(client.session, session);
    await client.save('domains', undefined, {
      name: 'example.com',
      expires_on: null,
    });
    assert.equal(calls[0].url, '/api/v1/auth/me');
    assert.equal(calls[1].method, 'POST');
    assert.equal(calls[1].url, '/api/v1/domains');
    assert.equal(calls[1].headers['x-csrf-token'], 'csrf-test');
    assert.deepEqual(calls[1].body, { name: 'example.com', expires_on: null });
  }));
test('uses login response data.user and clears the session after logout', async () =>
  fixture(async (client, calls) => {
    await client.login('operator', 'secret');
    assert.equal(client.session.user.username, 'operator');
    await client.logout();
    assert.equal(client.session, null);
    assert.equal(calls[0].url, '/api/v1/auth/login');
    assert.deepEqual(calls[0].body, {
      username: 'operator',
      password: 'secret',
    });
    assert.deepEqual(calls[1].body, {});
  }));

test('reads authenticated runtime diagnostics through the system endpoint without mutation headers', async () =>
  fixture(async (client, calls) => {
    await client.restore();
    const value = await client.diagnostics();
    assert.equal(calls[1].url, '/api/v1/system/diagnostics');
    assert.equal(calls[1].method, 'GET');
    assert.equal(calls[1].headers.accept, 'application/json');
    assert.equal(calls[1].headers['x-csrf-token'], undefined);
    assert.equal(value.automation.pending, 4);
    assert.equal(value.automation.mean_attempt_ms, 1250);
    assert.equal(value.go_runtime.heap_alloc_bytes, 25690112);
    assert.equal(value.http[0].route, '/api/v1/domains/{id}');
  }, path => ({ body: { data: path.endsWith('/auth/me') ? session : {
    timestamp: '2026-12-10T12:00:00Z', uptime_seconds: 3600,
    http: [{ method: 'GET', route: '/api/v1/domains/{id}', requests: 3, client_errors: 0, server_errors: 0, mean_ms: 2, max_ms: 4, duration_buckets: [3, 0] }],
    duration_bucket_upper_ms: [10],
    database: { max_open_connections: 4, open_connections: 2, in_use: 1, idle: 1, wait_count: 0, wait_duration_ms: 0 },
    go_runtime: { heap_alloc_bytes: 25690112, heap_in_use_bytes: 33554432, goroutines: 8, gc_cycles: 2, memory_limit_bytes: 134217728 },
    automation: { running: true, workers: 2, capacity: 100, pending: 4, active: 2, oldest_wait_seconds: 65, worker_errors: 1, scheduler_errors: 2, last_error_at: '2026-12-10T11:30:00Z', execution_attempts: 10, mean_attempt_ms: 1250, max_attempt_ms: 2500, outcomes: { succeeded: 7, failed: 1, cancelled: 1, pending: 1 } },
  } } })));
test('reads native paginated list and encodes only active filters', async () =>
  fixture(async (client, calls) => {
    const page = await client.list('servers', {
      page: 2,
      size: 50,
      keyword: 'a & b',
      group_id: null,
      status: 'expired',
      provider: '',
      region: 'Tokyo',
      sort: 'expires_on',
      order: 'asc',
    });
    assert.equal(page.total, 0);
    assert.deepEqual(page.list, []);
    const query = new URL(calls[0].url, 'http://local').searchParams;
    assert.equal(query.get('page'), '2');
    assert.equal(query.get('keyword'), 'a & b');
    assert.equal(query.get('region'), 'Tokyo');
    assert.equal(query.has('group_id'), false);
    assert.equal(query.has('provider'), false);
    assert.equal(query.get('status'), 'expired');
  }));
test('edits, fetches detail, removes and applies batch operations with exact paths', async () =>
  fixture(async (client, calls) => {
    await client.save('ssl-monitors', 7, {
      host: 'example.com',
      port: 443,
      protocol: 'tls',
    });
    await client.detail('ssl-monitors', 7);
    await client.remove('groups', 3);
    await client.batchDelete('servers', [1, 2]);
    await client.batchUpdate('domains', [4], {
      remind_days: null,
      reminder_enabled: false,
    });
    assert.deepEqual(
      calls.map((c) => [c.method, c.url]),
      [
        ['PATCH', '/api/v1/ssl-monitors/7'],
        ['GET', '/api/v1/ssl-monitors/7'],
        ['DELETE', '/api/v1/groups/3'],
        ['POST', '/api/v1/servers/batch-delete'],
        ['POST', '/api/v1/domains/batch-update'],
      ],
    );
    assert.deepEqual(calls[4].body, {
      ids: [4],
      remind_days: null,
      reminder_enabled: false,
    });
  }));
test('queues real checks and uses renewal, cancel, retry and toolbox contract', async () =>
  fixture(async (client, calls) => {
    await client.check('domains', [1, 2]);
    await client.check('ssl-monitors', [9]);
    await client.renew('servers', 3, {
      request_key:'11111111-1111-4111-8111-111111111111',mode:'record',renewed_on:'2026-01-01',previous_expires_on:null,notes:'',
      expires_on: '2028-01-01T15:59:59.000Z',
      price: '0.10',
      currency: 'USD',
    });
    await client.cancelJob(5);
    await client.retryDelivery(8);
    await client.tool('ssl', {
      target: 'example.com',
      port: 443,
      protocol: 'tls',
    });
    assert.deepEqual(
      calls.map((c) => [c.method, c.url]),
      [
        ['POST', '/api/v1/domains/check'],
        ['POST', '/api/v1/ssl-monitors/9/check'],
        ['POST', '/api/v1/servers/3/renewals'],
        ['POST', '/api/v1/jobs/5/cancel'],
        ['POST', '/api/v1/notifications/deliveries/8/retry'],
        ['POST', '/api/v1/tools/ssl'],
      ],
    );
    assert.deepEqual(calls[0].body, { ids: [1, 2] });
    assert.deepEqual(calls[1].body, {});
    assert.equal(calls[2].body.price, '0.10');
  }));
test('settings omit an unchanged secret and can deliberately clear the Bark key', async () =>
  fixture(async (client, calls) => {
    await client.updateSettings('notifications', {
      enabled: true,
      bark_server: 'https://api.day.app',
    });
    await client.updateSettings('notifications', {
      enabled: false,
      bark_server: 'https://api.day.app',
      bark_device_key: '',
    });
    await client.changePassword('old', 'new-password');
    await client.testNotification();
    assert.equal(calls[0].method, 'PATCH');
    assert.equal(calls[0].url, '/api/v1/settings/notifications');
    assert.equal('bark_device_key' in calls[0].body, false);
    assert.equal(calls[1].body.bark_device_key, '');
    assert.deepEqual(calls[2].body, {
      current_password: 'old',
      new_password: 'new-password',
    });
    assert.equal(calls[3].url, '/api/v1/notifications/test');
  }));
test('session expiration is observable and 401 errors retain a useful message', async () =>
  fixture(
    async (client) => {
      await client.restore();
      let expired = 0;
      client.onExpired = () => expired++;
      await assert.rejects(
        () => client.list('domains', {}),
        (error: any) => error.status === 401 && error.message === '登录已过期',
      );
      assert.equal(client.session, null);
      assert.equal(expired, 1);
    },
    (path) =>
      path.endsWith('/auth/me')
        ? { body: { data: session } }
        : { status: 401, body: { detail: '登录已过期' } },
  ));
test('HTTP failure and non JSON response become errors rather than empty successful results', async () =>
  fixture(
    async (client) => {
      await assert.rejects(
        () => client.list('domains', {}),
        (error: any) =>
          error.status === 503 && error.message === '检测服务暂时不可用',
      );
    },
    () => ({ body: { detail: '检测服务暂时不可用' }, status: 503 }),
  ));
test('asset submission drops derived fields and preserves null dates, reminders, and exact decimals', () => {
  const draft = {
    ...blankAsset('servers'),
    name: ' A ',
    expires_on: '',
    renewal_price: '0.10',
    currency: 'usd',
    remaining_days: -1,
    status: 'expired',
    configuration: {
      ...blankAsset('servers').configuration,
      memory_size: '1.50',
    },
  };
  const payload = prepareAsset('servers', draft);
  assert.equal(payload.name, 'A');
  assert.equal(payload.expires_on, null);
  assert.equal(payload.remind_days, null);
  assert.equal(payload.renewal_price, '0.10');
  assert.equal(payload.currency, 'USD');
  assert.equal(payload.configuration.memory_size, '1.50');
  assert.equal('status' in payload, false);
});
test('new automatic assets use separate blank manual dates and a nullable blank disk', () => {
  const domain = blankAsset('domains');
  assert.equal('expiry_mode' in domain, false);
  assert.equal(domain.expires_on, null);
  assert.equal(domain.auto_check, true);
  const server = blankAsset('servers');
  assert.equal(server.configuration.disks.length, 1);
  assert.equal(server.configuration.disks[0].size, null);
  const payload = prepareAsset('ssl-monitors', {
    ...blankAsset('ssl-monitors'),
    host: ' example.com ',
    not_after: '',
    reminder_enabled: false,
  });
  assert.equal(payload.not_after, null);
  assert.equal(payload.reminder_enabled, false);
  assert.equal(payload.host, 'example.com');
});
test('invalid decimal, calendar dates and port are rejected before request', () => {
  assert.throws(
    () =>
      prepareAsset('servers', {
        ...blankAsset('servers'),
        name: 'a',
        renewal_price: '1e3',
      }),
    /金额/,
  );
  assert.throws(
    () =>
      prepareAsset('servers', {
        ...blankAsset('servers'),
        name: 'a',
        expires_on: '2027-02-30T15:59:59.000Z',
      }),
    /日期/,
  );
  assert.throws(
    () =>
      prepareAsset('ssl-monitors', {
        ...blankAsset('ssl-monitors'),
        host: 'a',
        port: 0,
      }),
    /端口/,
  );
});
test('pending, cancelled, unknown and expired have explicit display states independent of reminders', () => {
  assert.equal(jobLabel('pending'), '等待执行');
  assert.equal(jobLabel('cancelled'), '已取消');
  assert.equal(statusLabel('unknown'), '日期未知');
  assert.equal(statusLabel('expired'), '已过期');
});

test('SSL manual dates preserve instants and nanosecond precision instead of calendar dates', () => {
  const payload = prepareAsset('ssl-monitors', {
    ...blankAsset('ssl-monitors'),
    host: 'example.com',
    not_before: '2026-12-09T10:23:45.123456789Z',
    not_after: '2027-12-09T18:23:45+08:00',
  });
  assert.equal(payload.not_before, '2026-12-09T10:23:45.123456789Z');
  assert.equal(payload.not_after, '2027-12-09T10:23:45.000Z');
  assert.throws(
    () =>
      prepareAsset('ssl-monitors', {
        ...blankAsset('ssl-monitors'),
        host: 'example.com',
        not_after: '2027-02-30T10:00:00Z',
      }),
    /日期/,
  );
  assert.throws(
    () =>
      prepareAsset('ssl-monitors', {
        ...blankAsset('ssl-monitors'),
        host: 'example.com',
        not_after: '2027-12-09',
      }),
    /时间/,
  );
});
test('server renewal history consumes the paginated native response', async () =>
  fixture(
    async (client, calls) => {
      const history = await client.renewals('servers', 3, 2, 20);
      assert.equal(history.page, 2);
      assert.equal(history.total, 21);
      assert.equal(history.list[0].price, '0.10');
      assert.equal(calls[0].url, '/api/v1/servers/3/renewals?page=2&size=20');
    },
    () => ({
      body: {
        data: {
          list: [
            { id: 8, price: '0.10', currency: 'USD', expires_on: '2029-01-01T15:59:59.000Z' },
          ],
          total: 21,
          page: 2,
          size: 20,
        },
      },
    }),
  ));
test('Bark form submission preserves an unchanged key and deliberately replaces or clears it', () => {
  const prepare = (forms as any).prepareNotifications;
  assert.deepEqual(
    prepare(
      {
        enabled: true,
        bark_server: ' https://api.day.app ',
        bark_device_key: '',
      },
      'keep',
    ),
    { enabled: true, bark_server: 'https://api.day.app' },
  );
  assert.deepEqual(
    prepare(
      {
        enabled: false,
        bark_server: 'https://api.day.app',
        bark_device_key: ' device-secret ',
      },
      'replace',
    ),
    {
      enabled: false,
      bark_server: 'https://api.day.app',
      bark_device_key: 'device-secret',
    },
  );
  assert.deepEqual(
    prepare(
      {
        enabled: false,
        bark_server: 'https://api.day.app',
        bark_device_key: '',
      },
      'clear',
    ),
    { enabled: false, bark_server: 'https://api.day.app', bark_device_key: '' },
  );
  assert.throws(
    () =>
      prepare(
        {
          enabled: true,
          bark_server: 'javascript:alert(1)',
          bark_device_key: '',
        },
        'keep',
      ),
    /地址/,
  );
});
test('reminder preferences reject fractions and impossible times before saving', () => {
  const prepare = (forms as any).preparePreferences;
  assert.deepEqual(
    prepare({
      default_remind_days: 30,
      check_interval_hours: 24,
      reminder_time: '09:00',
      timezone: 'Asia/Shanghai',
    }),
    {
      default_remind_days: 30,
      check_interval_hours: 24,
      reminder_time: '09:00',
    },
  );
  assert.throws(
    () =>
      prepare({
        default_remind_days: 1.5,
        check_interval_hours: 24,
        reminder_time: '09:00',
      }),
    /整数/,
  );
  assert.throws(
    () =>
      prepare({
        default_remind_days: 30,
        check_interval_hours: 0,
        reminder_time: '09:00',
      }),
    /检测/,
  );
  assert.throws(
    () =>
      prepare({
        default_remind_days: 30,
        check_interval_hours: 24,
        reminder_time: '25:00',
      }),
    /时间/,
  );
});
test('password form rejects mismatched or short passwords and only sends native fields', () => {
  const prepare = (forms as any).preparePassword;
  assert.deepEqual(
    prepare({
      current_password: 'old-secret',
      new_password: 'new-operator-secret',
      confirm_password: 'new-operator-secret',
    }),
    { current_password: 'old-secret', new_password: 'new-operator-secret' },
  );
  assert.throws(
    () =>
      prepare({
        current_password: 'old-secret',
        new_password: 'short',
        confirm_password: 'short',
      }),
    /12/,
  );
  assert.throws(
    () =>
      prepare({
        current_password: 'old-secret',
        new_password: 'new-operator-secret',
        confirm_password: 'another-secret',
      }),
    /一致/,
  );
});

test('a non JSON unauthorized response still clears the session and prompts login', async () => {
  const server = createServer((req, res) => {
    res.writeHead(401, { 'content-type': 'text/plain' });
    res.end('Unauthorized');
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const { port } = server.address() as { port: number };
  const client = createClient(`http://127.0.0.1:${port}/api/v1`);
  client.session = session;
  let expired = 0;
  client.onExpired = () => expired++;
  try {
    await assert.rejects(
      () => client.list('domains'),
      (error: any) => error.status === 401,
    );
    assert.equal(client.session, null);
    assert.equal(expired, 1);
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});
test('request deadline covers reading the response body after headers arrive', async () => {
  const server = createServer((req, res) => {
    res.writeHead(200, { 'content-type': 'application/json' });
    res.flushHeaders();
    setTimeout(
      () =>
        res.end(
          JSON.stringify({ data: { list: [], total: 0, page: 1, size: 20 } }),
        ),
      90,
    );
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const { port } = server.address() as { port: number };
  const client = (createClient as any)(`http://127.0.0.1:${port}/api/v1`, 20);
  try {
    await assert.rejects(
      () => client.list('domains'),
      (error: any) => error.status === 0 && /超时/.test(error.message),
    );
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});
test('successful password change invalidates the session with a distinct reason', async () =>
  fixture(async (client) => {
    await client.restore();
    let reason: any;
    client.onExpired = (value: any) => (reason = value);
    await client.changePassword('old', 'new-operator-password');
    assert.equal(client.session, null);
    assert.equal(reason, 'password');
  }));

test('editing a reactive API asset creates an independent draft without losing decimal strings', async () => {
  const { reactive } = await import('vue');
  const original = reactive({
    ...blankAsset('servers'),
    id: 3,
    name: '东京服务器',
    effective_remind_days: 30,
    remaining_days: 10,
    status: 'normal',
    configuration: {
      ...blankAsset('servers').configuration,
      memory_size: '1.50',
      disks: [{ size: '20.00', unit: 'GB', type: 'ssd' }],
    },
  });
  const draft = forms.editDraft('servers', original as any);
  assert.equal(draft.configuration.memory_size, '1.50');
  assert.equal(draft.configuration.disks[0].size, '20.00');
  draft.configuration.disks[0].size = '50';
  assert.equal(original.configuration.disks[0].size, '20.00');
});

test('notification test and retry consume native jobs while cancellation consumes an acknowledgement', async () =>
  fixture(
    async (client) => {
      const queued = await client.testNotification();
      assert.equal(queued.jobs[0].kind, 'notification.test');
      const retried = await client.retryDelivery(8);
      assert.equal(retried.jobs[0].id, 9);
      const cancelled = await client.cancelJob(9);
      assert.deepEqual(cancelled, { ok: true });
    },
    (path) =>
      path.endsWith('/cancel')
        ? { body: { data: { ok: true } } }
        : {
            body: {
              data: {
                jobs: [{ id: 9, kind: 'notification.test', state: 'pending' }],
              },
            },
          },
  ));

test('initial and reset SSL list queries use the supported effective certificate timestamp', async () => {
  const { initialAssetQuery } = await import('../src/asset-query.ts');
  await fixture(
    async (client, calls) => {
      const initial = await client.list(
        'ssl-monitors',
        initialAssetQuery('ssl-monitors', 'expired'),
      );
      assert.equal(initial.list[0].id, 2);
      const reset = await client.list(
        'ssl-monitors',
        initialAssetQuery('ssl-monitors'),
      );
      assert.equal(reset.list[0].id, 2);
      for (const call of calls) {
        const query = new URL(call.url, 'http://local').searchParams;
        assert.equal(query.get('sort'), 'effective_not_after');
        assert.equal(query.get('order'), 'asc');
      }
      assert.equal(
        new URL(calls[1].url, 'http://local').searchParams.has('status'),
        false,
      );
    },
    (path) => {
      const query = new URL(path, 'http://local').searchParams;
      return query.get('sort') === 'effective_not_after'
        ? {
            body: {
              data: {
                list: [{ id: 2, effective_not_after: '2027-01-01T00:00:00Z' }],
                total: 1,
                page: 1,
                size: 20,
              },
            },
          }
        : { status: 422, body: { detail: 'Invalid sort' } };
    },
  );
});
test('domain and server list ordering follows the displayed effective expiry', async () => {
  const { assetExpirySort, initialAssetQuery } =
    await import('../src/asset-query.ts');
  await fixture(
    async (client, calls) => {
      const domains = await client.list(
        'domains',
        initialAssetQuery('domains'),
      );
      assert.deepEqual(
        domains.list.map((row: any) => row.id),
        [1, 2],
      );
      await client.list('servers', {
        ...initialAssetQuery('servers'),
        sort: assetExpirySort('servers'),
        order: 'desc',
      });
      assert.equal(
        new URL(calls[0].url, 'http://local').searchParams.get('sort'),
        'expires_on',
      );
      assert.equal(
        new URL(calls[1].url, 'http://local').searchParams.get('sort'),
        'expires_on',
      );
    },
    (path) => {
      const query = new URL(path, 'http://local').searchParams;
      const rows = [
        {
          id: 1,
          expires_on: '2025-01-01T15:59:59.000Z',
          detected_expires_on: '2028-01-01T15:59:59.000Z',
          effective_expires_on: '2028-01-01T15:59:59.000Z',
        },
        {
          id: 2,
          expires_on: '2029-01-01T15:59:59.000Z',
          detected_expires_on: '2027-01-01T15:59:59.000Z',
          effective_expires_on: '2027-01-01T15:59:59.000Z',
        },
      ];
      rows.sort((a, b) =>
        String(a[query.get('sort') as keyof typeof a]).localeCompare(
          String(b[query.get('sort') as keyof typeof b]),
        ),
      );
      return { body: { data: { list: rows, total: 2, page: 1, size: 20 } } };
    },
  );
});

test('an incorrect current password keeps a valid session and reports the validation error', async () =>
  fixture(
    async (client, calls) => {
      await client.restore();
      let expired = 0;
      client.onExpired = () => expired++;
      await assert.rejects(
        () => client.changePassword('incorrect', 'new-operator-password'),
        (error: any) =>
          error.status === 401 && error.message === '当前密码不正确',
      );
      assert.deepEqual(client.session, session);
      assert.equal(expired, 0);
      assert.equal(calls.at(-1).url, '/api/v1/auth/me');
    },
    (path) =>
      path.endsWith('/auth/password')
        ? { status: 401, body: { detail: 'Invalid current password' } }
        : { body: { data: session } },
  ));
test('a password request with a truly expired session still requires login once', async () =>
  fixture(
    async (client, calls) => {
      client.session = session;
      let expired = 0;
      client.onExpired = () => expired++;
      await assert.rejects(
        () => client.changePassword('old', 'new-operator-password'),
        (error: any) => error.status === 401,
      );
      assert.equal(client.session, null);
      assert.equal(expired, 1);
      assert.equal(calls.at(-1).url, '/api/v1/auth/me');
    },
    () => ({ status: 401, body: { detail: '登录已过期' } }),
  ));

test('reads system summary through its authenticated read-only endpoint',async()=>fixture(async(client,calls)=>{await client.restore();const status=await client.systemStatus();assert.equal(calls[1].url,'/api/v1/system/status');assert.equal(calls[1].method,'GET');assert.equal(status.state,'healthy');assert.equal(status.components[2].state,'disabled')},path=>({body:{data:path.endsWith('/auth/me')?session:statusFixture()}})));

test('foreground activity renews the current session through a CSRF-protected request', async () =>
  fixture(async (client, calls) => {
    await client.restore();
    const current = client.session;
    await client.recordActivity();
    assert.equal(calls[1].url, '/api/v1/auth/activity');
    assert.equal(calls[1].method, 'POST');
    assert.equal(calls[1].headers['x-csrf-token'], 'csrf-test');
    assert.deepEqual(calls[1].body, {});
    assert.equal(client.session, current, 'renewal must retain the reactive session identity');
    assert.equal(current.expires, '2026-12-13T09:00:00Z');
  }, path => ({ body: { data: path.endsWith('/auth/activity') ? { ...session, expires: '2026-12-13T09:00:00Z' } : session } })));

test('a late activity response cannot restore a logged-out session or overwrite another login', async () => {
  const originalFetch = globalThis.fetch;
  try {
    for (const status of [200, 401]) {
      let finish!: (response: Response) => void;
      globalThis.fetch = async () => new Promise<Response>(resolve => { finish = resolve; });
      const client = createClient();
      client.session = { ...session };
      let expired = 0;
      client.onExpired = () => expired++;
      const pending = client.recordActivity().catch(() => {});
      const newer = { ...session, csrf_token: 'new-login-csrf' };
      client.session = status === 200 ? null : newer;
      finish(new Response(JSON.stringify({ data: { ...session, expires: '2026-12-13T09:00:00Z' } }), { status, headers: { 'content-type': 'application/json' } }));
      await pending;
      assert.equal(client.session, status === 200 ? null : newer);
      assert.equal(expired, 0, 'an old request must not expire a newer login');
    }
  } finally { globalThis.fetch = originalFetch; }
});

test('logout aborts an in-flight renewal before sending the logout request', async () => {
  const originalFetch = globalThis.fetch;
  let activitySignal: AbortSignal | undefined;
  try {
    const client = createClient();
    client.session = { ...session };
    globalThis.fetch = async (input, init) => {
      if (String(input).endsWith('/auth/activity')) {
        activitySignal = init?.signal as AbortSignal;
        return new Promise<Response>((_resolve, reject) => activitySignal!.addEventListener('abort', () => reject(new Error('aborted')), { once: true }));
      }
      assert.equal(activitySignal?.aborted, true, 'logout must cancel renewal before changing the Cookie');
      return new Response(JSON.stringify({ data: {} }), { headers: { 'content-type': 'application/json' } });
    };
    const pending = client.recordActivity().catch(() => {});
    await client.logout();
    await pending;
    assert.equal(client.session, null);
  } finally { globalThis.fetch = originalFetch; }
});
