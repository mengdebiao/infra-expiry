import test, { after } from 'node:test';
import assert from 'node:assert/strict';
import { createComponentHarness } from './component-harness.ts';
import { prepareAsset, blankAsset } from '../src/forms.ts';
import { initialAssetQuery } from '../src/asset-query.ts';
const harness = await createComponentHarness({
  resolveEntry: name => new URL(`../src/${name}.vue`, import.meta.url),
  externalRouter: true,
});
const { dom, loadComponent, mountApp, formItem, buttonNamed: button, enter, settle } = harness;
after(harness.cleanup);
// Catch missing provider payloads, unsafe navigation, unconfirmed management
// writes, incorrect renewal gates, and lost URL filters using actual SFCs.
const presets = { domains: [{ name: '后端域名平台', url: 'https://domains.example.test/manage' }], servers: [{ name: '后端服务器平台', url: 'https://servers.example.test/manage' }] };
function asset(overrides: Record<string, unknown> = {}) { return { id: 1, name: 'asset.example', group_id: null, registered_on: null, expires_on: '2028-02-29T15:59:59.000Z', effective_expires_on: '2028-02-29T15:59:59.000Z', effective_registered_on: null, detected_expires_on: null, detected_registered_on: null, expiry_source: 'manual', expiry_verification: 'pending', tags: [], notes: '', auto_check: true, reminder_enabled: true, remind_days: null, effective_remind_days: 30, remaining_days: 20, status: 'expiring', provider: '后端域名平台', management_url: '', effective_management_url: 'https://domains.example.test/manage', management_status: 'active', renewal_price: null, currency: 'CNY', last_checked_at: null, last_check_status: null, last_check_error: null, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z', ...overrides }; }
function assetFixture(kind: unknown, overrides: Record<string, unknown>) {
  const value: any = asset(overrides);
  if (kind === 'servers') {
    for (const key of ['registered_on', 'effective_registered_on', 'detected_registered_on', 'detected_expires_on', 'expiry_source', 'expiry_verification', 'tags', 'auto_check', 'last_checked_at', 'last_check_status', 'last_check_error']) delete value[key];
    return {purchased_on: null, provider_resource_id: '', ip: '', region: '', configuration_summary: '', configuration: {cpu_count: null, cpu_kind: 'unknown', memory_size: null, memory_unit: 'GiB', disks: [], bandwidth_size: null, bandwidth_unit: 'Mbps', bandwidth_kind: 'unknown', traffic_mode: 'unknown', traffic_size: null, traffic_unit: 'GiB', notes: ''}, ...value};
  }
  if (kind === 'ssl-monitors') return {id: 1, host: 'ssl.example', port: 443, protocol: 'tls', alias: '', group_id: null, not_before: null, not_after: null, expiry_mode: 'automatic', auto_check: true, reminder_enabled: true, remind_days: null, effective_remind_days: 30, detected_not_before: null, detected_not_after: null, effective_not_after: null, remaining_days: null, status: 'unknown', last_checked_at: null, last_check_status: null, last_check_error: null, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z'};
  return value;
}
const historyRecord = { id: 9, domain_id: 1, renewed_on: '2025-12-01', previous_expires_on: null, expires_on: '2028-02-29T15:59:59.000Z', price: null, currency: 'CNY', notes: '过去付款', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' };
async function mount(path: string, props: Record<string, unknown>, options: {
  failManagement?: boolean;
  route?: string;
  failPresetsOnce?: boolean;
  uncertainRenewal?: boolean;
} = {}) {
  const Vue = await import('vue');
  const C = await loadComponent(path), open = Vue.ref(false), calls: {
    url: string;
    method: string;
    body: any;
  }[] = [];
  const kind = props.kind || props.resource;
  const responseRecord: any = { ...historyRecord };
  if (kind === 'servers') { delete responseRecord.domain_id; responseRecord.server_id = 1; }
  const current = Vue.reactive(assetFixture(kind, props.asset as any || {})), saved = Vue.ref(0), changed = Vue.ref(0);
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (input, init) => {
    const url = String(input), method = init?.method || 'GET', body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ url, method, body });
    let data: any;
    if (url.endsWith('/provider-presets')) {
      if (options.failPresetsOnce && calls.filter(c => c.url.endsWith('/provider-presets')).length === 1)
        return new Response(JSON.stringify({ detail: '预设暂不可用' }), { status: 503 });
      data = presets;
    }
    else if (url.endsWith('/settings/preferences'))
      data = { default_remind_days: 30, check_interval_hours: 24, reminder_time: '09:00', timezone: 'Asia/Shanghai' };
    else if (url.includes('/groups?'))
      data = { list: [], total: 0, page: 1, size: 100 };
    else if (url.endsWith('/management')) {
      if (options.failManagement)
        return new Response(JSON.stringify({ detail: '状态操作失败' }), { status: 409 });
      current.management_status = body.action === 'restore' ? 'active' : body.action === 'archive' ? 'archived' : 'retiring';
      data = { ...current };
    }
    else if (url.includes('/renewals?'))
      data = { list: [responseRecord], total: 1, page: 1, size: 10 };
    else if (url.includes('/renewals')) {
      if (options.uncertainRenewal && calls.filter(c => c.url.includes('/renewals') && c.method === 'POST').length === 1) {
        current.management_status = 'archived';
        return new Response('{"data":', { status: 201 });
      }
      data = { ...responseRecord, ...body };
    }
    else if (/^\/api\/v1\/(domains|servers|ssl-monitors)\?/.test(url))
      data = { list: [{ ...current }], total: 1, page: 1, size: 20 };
    else if (method === 'GET')
      data = { ...current };
    else
      data = { ...current, ...body };
    return new Response(JSON.stringify({ data }), { status: 200, headers: { 'content-type': 'application/json' } });
  };
  const app = Vue.createApp({ render: () => Vue.h(C, { ...props, ...(props.asset ? { asset: current } : {}), ...(path.startsWith('pages/') ? {} : { modelValue: open.value, 'onUpdate:modelValue': (v: boolean) => open.value = v, onSaved: () => saved.value++, onChanged: () => changed.value++ }) }) });
  let router: any;
  if (path.startsWith('pages/')) {
    const { createRouter, createMemoryHistory } = await import('vue-router');
    router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }] });
    await router.push(options.route || '/domains');
  }
  await mountApp(app, { router });
  open.value = true;
  await settle();
  await settle();
  return { calls, open, saved, changed, current, router, async close() { const { ElMessageBox, ElMessage } = await import('element-plus'); ElMessageBox.close(); ElMessage.closeAll(); app.unmount(); await settle(); globalThis.fetch = originalFetch; } };
}
async function more(name: string) { button('更多操作').click(); await settle(); const item = Array.from(dom.window.document.querySelectorAll<HTMLElement>('[role="menuitem"]')).find(e => (e.querySelector('.management-menu-title')?.textContent || e.textContent)?.trim() === name); assert.ok(item, `missing action ${name}`); item.click(); await settle(); }
test('domain and server forms consume backend presets and submit custom provider and URL only', async () => {
  for (const kind of ['domains', 'servers']) {
    const editor = await mount('components/AssetForm', { kind, groups: [], defaultDays: 30, optionsReady: true });
    try {
      const provider = formItem('服务商').querySelector<HTMLInputElement>('input[role="combobox"]')!;
      assert.ok(provider);
      provider.click();
      await settle();
      const option = Array.from(dom.window.document.querySelectorAll<HTMLElement>('[role="option"]')).find(e => e.textContent?.trim() === (kind === 'domains' ? '后端域名平台' : '后端服务器平台'));
      assert.ok(option, 'backend provider must appear');
      option.click();
      await settle();
      await enter(provider, '自定义购买平台');
      provider.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true }));
      await settle();
      await enter(formItem(kind === 'domains' ? '域名或网址' : '服务器名称').querySelector('input')!, 'asset.example');
      const url = formItem('自定义管理地址').querySelector<HTMLInputElement>('input')!;
      for (const invalid of ['javascript:alert(1)', '/relative', 'https://user:secret@example.test', 'https://example.test/' + 'a'.repeat(2048)]) {
        await enter(url, invalid);
        button('保存资产').click();
        await settle();
        assert.equal(editor.calls.filter(c => c.method !== 'GET').length, 0, 'invalid URL cannot save');
        assert.equal(editor.open.value, true);
      }
      await enter(url, 'https://custom.example.test/manage');
      button('保存资产').click();
      await settle();
      const payload = editor.calls.find(c => c.method === 'POST')!.body;
      assert.equal(payload.provider, '自定义购买平台');
      assert.equal(payload.management_url, 'https://custom.example.test/manage');
      assert.equal('management_status' in payload, false);
      assert.equal('effective_management_url' in payload, false);
    }
    finally {
      await editor.close();
    }
  }
});
test('backend effective URLs open safely without submitting or losing renewal drafts', async () => {
  for (const url of ['https://domains.example.test/manage', 'https://custom.example.test/manage']) {
    const editor = await mount('components/RenewalDialog', { resource: 'domains', asset: asset({ effective_management_url: url, management_url: url.includes('custom') ? url : '' }) });
    try {
      const notes = formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!;
      await enter(notes, '保留草稿');
      const link = dom.window.document.querySelector<HTMLAnchorElement>('a');
      assert.ok(link);
      assert.equal(link.href, url);
      assert.equal(link.target, '_blank');
      assert.equal(link.rel, 'noopener noreferrer');
      assert.match(link.textContent!, /前往服务商续费/);
      link.addEventListener('click', e => e.preventDefault(), { once: true });
      link.click();
      await settle();
      assert.equal(notes.value, '保留草稿');
      assert.equal(editor.open.value, true);
      assert.equal(editor.calls.filter(c => c.method !== 'GET').length, 0);
    }
    finally {
      await editor.close();
    }
  }
  const editor = await mount('components/RenewalDialog', { resource: 'servers', asset: asset({ effective_management_url: '' }), mode: 'history' });
  try {
    assert.equal(dom.window.document.querySelector('a'), null);
  }
  finally {
    await editor.close();
  }
});
test('management actions confirm, cancel without mutation, refresh status and restore renewal', async () => {
  const editor = await mount('components/AssetDetail', { kind: 'domains', id: 1, groups: [] });
  try {
    assert.equal(dom.window.document.querySelector<HTMLAnchorElement>('a')?.textContent?.trim(), '打开管理平台');
    button('不再续费', '.el-drawer__footer button').click(); await settle();
    assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!, /自动续费/);
    assert.equal(editor.calls.filter(c => c.method === 'POST').length, 0);
    button('取消', '.el-message-box button').click();
    await settle();
    assert.equal(editor.calls.filter(c => c.method === 'POST').length, 0);
    button('不再续费', '.el-drawer__footer button').click(); await settle();
    button('不再续费', '.el-message-box button').click();
    await settle();
    assert.deepEqual(editor.calls.find(c => c.method === 'POST'), { url: '/api/v1/domains/1/management', method: 'POST', body: { action: 'retire' } });
    assert.match(dom.window.document.querySelector('.detail-title')!.textContent!, /不再续费/);
    assert.ok(editor.changed.value > 0);
    await more('立即归档');
    button('立即归档', '.el-message-box button').click();
    await settle();
    assert.equal(editor.calls.filter(c => c.method === 'POST').at(-1)!.body.action, 'archive');
    assert.match(dom.window.document.querySelector('.detail-title')!.textContent!, /已归档/);
    await more('恢复管理');
    assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!, /过期.*提醒/);
    button('恢复管理', '.el-message-box button').click();
    await settle();
    assert.equal(editor.calls.filter(c => c.method === 'POST').at(-1)!.body.action, 'restore');
    assert.ok(button('记录续费'));
  }
  finally {
    await editor.close();
  }
});
test('management choices use concise confirmations and distinct warning colors', async () => {
  for (const kind of ['domains', 'servers']) {
    const editor = await mount('components/AssetDetail', { kind, id: 1, groups: [] });
    try {
      const note = dom.window.document.querySelector('.management-action-note');
      assert.equal(note, null, 'avoid repeating the confirmation in the drawer footer');
      const retire = button('不再续费', '.el-drawer__footer button');
      assert.ok(retire.classList.contains('el-button--warning'));
      retire.click(); await settle();
      let dialog = dom.window.document.querySelector('.el-message-box')!;
      assert.match(dialog.textContent!, /停止提醒.*当前列表.*到期后自动归档/);
      assert.match(dialog.textContent!, /资料.*续费记录.*保留/);
      assert.ok(dialog.querySelector('.management-confirmation')!.textContent!.length < 110, 'keep the explanation short');
      assert.doesNotMatch(dialog.textContent!, /如果已经|请前往|如果只是/);
      assert.ok(button('不再续费', '.el-message-box button').classList.contains('management-confirm-retire'));
      assert.ok(button('不再续费', '.el-message-box button').classList.contains('el-button--warning'));
      button('取消', '.el-message-box button').click(); await settle();
      button('更多操作').click(); await settle();
      const archive = dom.window.document.querySelector<HTMLElement>('.management-menu-item[data-action="archive"]');
      assert.ok(archive);
      assert.equal(archive.textContent!.trim(), '立即归档');
      archive.click(); await settle();
      dialog = dom.window.document.querySelector('.el-message-box')!;
      assert.match(dialog.textContent!, /立即退出当前列表.*停止提醒与检测/);
      assert.ok(dialog.querySelector('.management-confirmation')!.textContent!.length < 110, 'keep the explanation short');
      assert.doesNotMatch(dialog.textContent!, /如果已经|请前往|如果只是/);
      assert.ok(button('立即归档', '.el-message-box button').classList.contains('management-confirm-archive'));
      assert.ok(button('立即归档', '.el-message-box button').classList.contains('el-button--danger'));
      button('取消', '.el-message-box button').click(); await settle();
      assert.equal(editor.calls.filter(call => call.method === 'POST').length, 0);
    } finally { await editor.close(); }
  }
});
test('retire confirmation explains unknown, elapsed and current expiry concisely', async () => {
  for (const kind of ['domains', 'servers']) {
    for (const scenario of [
      { expires_on: null, remaining_days: null, expected: /到期日未知.*手动归档/ },
      { expires_on: '2000-01-01T15:59:59.000Z', remaining_days: -1, expected: /到期日已过.*立即归档/ },
      { expires_on: '2026-12-10T15:59:59.000Z', remaining_days: 0, expected: /保留在当前列表.*到期后自动归档/ },
    ]) {
      const editor = await mount('components/AssetDetail', { kind, id: 1, groups: [], asset: asset({ expires_on: scenario.expires_on, remaining_days: scenario.remaining_days, status: scenario.remaining_days === null ? "unknown" : scenario.remaining_days < 0 ? "expired" : "due_today" }) });
      try {
        button('不再续费', '.el-drawer__footer button').click(); await settle();
        const dialog = dom.window.document.querySelector('.el-message-box')!;
        assert.match(dialog.textContent!, scenario.expected);
        assert.ok(dialog.querySelector('.management-confirmation')!.textContent!.length < 110);
        button('取消', '.el-message-box button').click(); await settle();
        assert.equal(editor.calls.filter(call => call.method === 'POST').length, 0);
      } finally { await editor.close(); }
    }
  }
});
test('failed management action keeps detail and allows another attempt', async () => { const editor = await mount('components/AssetDetail', { kind: 'servers', id: 1, groups: [] }, { failManagement: true }); try {
  await more('立即归档');
  button('立即归档', '.el-message-box button').click();
  await settle();
  assert.ok(dom.window.document.querySelector('.detail-expiry'));
  assert.match(dom.window.document.body.textContent!, /状态操作失败/);
  assert.equal(editor.open.value, true);
  assert.equal(editor.changed.value, 0);
  assert.ok(button('记录续费'));
}
finally {
  await editor.close();
} });
test('archived detail retains history and metadata while blocking current renewal and date checks', async () => { const editor = await mount('components/AssetDetail', { kind: 'domains', id: 1, groups: [], asset: asset({ management_status: 'archived' }) }); try {
  assert.equal(Array.from(dom.window.document.querySelectorAll('button')).some(e => e.textContent?.trim() === '记录续费'), false);
  assert.ok(button('编辑资产'));
  button('补录历史').click();
  await settle();
  assert.equal(dom.window.document.querySelector<HTMLAnchorElement>('.renewal-dialog a')?.textContent?.trim(), '打开管理平台');
  button('原期限 +1 年').click();
  button('保存续费').click();
  await settle();
  assert.equal(editor.calls.find(c => c.method === 'POST')!.body.mode, 'history');
  await more('恢复管理');
  button('取消', '.el-message-box button').click();
  await settle();
  assert.equal(Array.from(dom.window.document.querySelectorAll('[role="menuitem"]')).some(e => e.textContent?.trim() === '核对日期'), false);
}
finally {
  await editor.close();
} });
test('management query initializes from URL, changes, resets to current and excludes SSL', async () => {
  assert.equal(initialAssetQuery('domains').management_status, 'current');
  assert.equal(initialAssetQuery('servers').management_status, 'current');
  assert.equal('management_status' in initialAssetQuery('ssl-monitors'), false);
  for (const kind of ['domains', 'servers', 'ssl-monitors']) {
    const editor = await mount('pages/AssetsPage', { kind, initialStatus: '' }, { route: `/${kind}?management_status=archived` });
    try {
      const lists = () => editor.calls.filter(c => c.url.startsWith(`/api/v1/${kind}?`));
      assert.equal(new URL(lists()[0].url, 'http://test').searchParams.get('management_status'), kind === 'ssl-monitors' ? null : 'archived');
      if (kind !== 'ssl-monitors') {
        const select = dom.window.document.querySelector<HTMLInputElement>('.filter-bar input[aria-label="管理状态"]')!;
        assert.ok(select);
        select.click();
        await settle();
        const item = Array.from(dom.window.document.querySelectorAll<HTMLElement>('[role="option"]')).find(e => e.textContent?.trim() === '不再续费');
        assert.ok(item);
        item.click();
        await settle();
        assert.equal(editor.router.currentRoute.value.query.management_status, 'retiring');
        assert.equal(new URL(lists().at(-1)!.url, 'http://test').searchParams.get('management_status'), 'retiring');
        button('重置').click();
        await settle();
        assert.equal(editor.router.currentRoute.value.query.management_status, 'current');
        assert.equal(new URL(lists().at(-1)!.url, 'http://test').searchParams.get('management_status'), 'current');
      }
    }
    finally {
      await editor.close();
    }
  }
});
test('archived forms protect expiry and domain target while saving editable metadata', async () => {
  for (const kind of ['domains', 'servers']) {
    const editor = await mount('components/AssetForm', { kind, asset: asset({ management_status: 'archived' }), groups: [], defaultDays: 30, optionsReady: true });
    try {
      assert.equal(formItem('当前到期日期').querySelector<HTMLInputElement>('input')!.disabled, true);
      assert.equal(formItem(kind === 'domains' ? '域名或网址' : '服务器名称').querySelector<HTMLInputElement>('input')!.disabled, kind === 'domains');
      await enter(formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!, '归档用途');
      button('保存资产').click();
      await settle();
      const payload = editor.calls.find(c => c.method === 'PATCH')!.body;
      assert.equal(payload.notes, '归档用途');
      assert.equal(payload.expires_on, '2028-02-29T15:59:59.000Z');
      assert.equal(payload.name, 'asset.example');
      assert.equal('management_status' in payload, false);
    }
    finally {
      await editor.close();
    }
  }
});
test('retiring and archived current renewal is blocked but uncertain original intent still replays', async () => {
  for (const status of ['retiring', 'archived']) {
    const editor = await mount('components/RenewalDialog', { resource: 'domains', asset: asset({ management_status: status }) });
    try {
      assert.equal(button('保存续费').disabled, true);
      button('保存续费').click();
      await settle();
      assert.equal(editor.calls.filter(c => c.method === 'POST').length, 0);
    }
    finally {
      await editor.close();
    }
  }
  const editor = await mount('components/RenewalDialog', { resource: 'servers', asset: asset() }, { uncertainRenewal: true });
  try {
    button('原期限 +1 年').click();
    button('保存续费').click();
    await settle();
    assert.equal(editor.current.management_status, 'archived');
    assert.equal(button('重试确认').disabled, false);
    button('重试确认').click();
    await settle();
    const posts = editor.calls.filter(c => c.method === 'POST');
    assert.equal(posts.length, 2);
    assert.deepEqual(posts[1].body, posts[0].body);
    assert.equal(editor.open.value, false);
  }
  finally {
    await editor.close();
  }
});
test('failed preset request can retry with backend choices without losing custom draft', async () => { const editor = await mount('components/AssetForm', { kind: 'domains', groups: [], defaultDays: 30, optionsReady: true }, { failPresetsOnce: true }); try {
  await enter(formItem('域名或网址').querySelector<HTMLInputElement>('input')!, 'kept.example');
  button('重试加载预设').click();
  await settle();
  assert.equal(formItem('域名或网址').querySelector<HTMLInputElement>('input')!.value, 'kept.example');
  const provider = formItem('服务商').querySelector<HTMLInputElement>('input')!;
  provider.click();
  await settle();
  assert.ok(Array.from(dom.window.document.querySelectorAll('[role="option"]')).some(e => e.textContent?.trim() === '后端域名平台'));
  assert.equal(editor.calls.filter(c => c.url.endsWith('/provider-presets')).length, 2);
}
finally {
  await editor.close();
} });
test('management address rejects controls and excess UTF-8 bytes before HTTP submission', () => {
  for (const kind of ['domains', 'servers'] as const)
    for (const url of ['https://example.test/\npath', 'https://example.test/\u007f', 'https://@example.test', 'https://example.test/\u0085', 'https://example.test/' + '中'.repeat(700)])
      assert.throws(() => prepareAsset(kind, { ...blankAsset(kind), name: 'valid.example', management_url: url }), /管理地址/);
});
test('active domain and server rows show management state in desktop and mobile views', async () => {
  for (const kind of ['domains', 'servers']) {
    const editor = await mount('pages/AssetsPage', { kind, initialStatus: '' });
    try {
      const desktop = dom.window.document.querySelector<HTMLElement>('.desktop-table .management-badge[data-status="active"]');
      const mobile = dom.window.document.querySelector<HTMLElement>('.mobile-asset-card .management-badge[data-status="active"]');
      assert.equal(desktop?.textContent?.trim(), '正常管理', `${kind} desktop row must show its management state`);
      assert.equal(mobile?.textContent?.trim(), '正常管理', `${kind} mobile card must show its management state`);
      assert.ok(dom.window.document.querySelector('.desktop-table .status-badge'), 'expiry state remains independent');
    } finally {
      await editor.close();
    }
  }
});
