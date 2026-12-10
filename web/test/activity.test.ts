import test, { after } from 'node:test';
import assert from 'node:assert/strict';
import { createComponentHarness } from './component-harness.ts';

const harness = await createComponentHarness({ resolveEntry: name => new URL(`../src/pages/${name}.vue`, import.meta.url), externalRouter: true });
const { dom, loadComponent, mountApp, settle } = harness;
after(harness.cleanup);

test('operation events show source IP and result badges on desktop and mobile', async () => {
  const Vue = await import('vue');
  const { createRouter, createMemoryHistory } = await import('vue-router');
  const Page = await loadComponent('ActivityPage');
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/activity', component: Page }] });
  await router.push('/activity');
  const app = Vue.createApp(Page, { initialTab: 'events' });
  const originalFetch = globalThis.fetch;
  const rows = [
    { source: 'request', client_ip: '198.51.100.9', outcome: 'succeeded' },
    { source: 'request', client_ip: '2001:db8::9', outcome: 'failed' },
    { source: 'system', client_ip: null, outcome: 'cancelled' },
    { source: null, client_ip: null, outcome: 'succeeded' },
  ].map((row, index) => ({ id: index + 1, category: 'asset', action: 'update', resource_type: 'domain', resource_id: 1, message: '测试操作事件', created_at: '2026-12-10T00:00:00Z', ...row }));
  globalThis.fetch = async input => {
    const url = String(input);
    const data = url.includes('/events?') ? { list: rows, total: rows.length, page: 1, size: 20 } : { bark_key_configured: false };
    return new Response(JSON.stringify({ data }), { headers: { 'content-type': 'application/json' } });
  };
  try {
    await mountApp(app, { router }); await settle();
    for (const selector of ['.desktop-table', '.mobile-assets']) {
      const container = dom.window.document.querySelector(selector)!;
      assert.ok(container, selector);
      assert.match(container.textContent!, /198\.51\.100\.9/);
      assert.match(container.textContent!, /2001:db8::9/);
      assert.match(container.textContent!, /系统任务/);
      assert.match(container.textContent!, /未记录/);
      assert.match(container.querySelector('.status-succeeded')!.textContent!, /成功/);
      assert.match(container.querySelector('.status-failed')!.textContent!, /失败/);
      assert.match(container.querySelector('.status-cancelled')!.textContent!, /已取消/);
    }
  } finally { app.unmount(); await settle(); globalThis.fetch = originalFetch; }
});
