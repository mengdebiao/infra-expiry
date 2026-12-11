import { statusFixture, diagnosticsFixture } from './status-fixtures.ts';
import test, { after } from 'node:test';
import assert from 'node:assert/strict';
import { createComponentHarness } from './component-harness.ts';

const harness = await createComponentHarness({
  resolveEntry: name => new URL(name === '../App' ? './shell-entry.ts' : `../src/components/${name}.vue`, import.meta.url),
});
const { dom, loadComponent, mountApp, formItem, buttonNamed, enter, settle } = harness;
after(harness.cleanup);
async function assetEditor() {
  const Vue = await import('vue');
  const Form = await loadComponent('AssetForm'), open = Vue.ref(false);
  const app = Vue.createApp({ render: () => Vue.h(Form, { modelValue: open.value, 'onUpdate:modelValue': (value: boolean) => open.value = value, kind: 'servers', groups: [], defaultDays: 30, optionsReady: true }) });
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    assert.ok(String(url).endsWith('/provider-presets'));
    return new Response(JSON.stringify({data:{domains:[],servers:[{name:'后端服务器平台',url:''}]}}));
  };
  await mountApp(app);
  open.value = true;
  await settle();
  return { async close() { app.unmount(); await settle(); globalThis.fetch = originalFetch; } };
}
test('the server editor prevents invalid amount edits and preserves exact decimal text', async () => {
  const editor = await assetEditor();
  try {
    const amount = formItem('参考续费金额').querySelector<HTMLInputElement>('input')!;
    await enter(amount, '29.90');
    for (const invalid of ['发烧的方法', '29.901', '-2', '1e3', '12中文34', '1'.repeat(129)]) {
      await enter(amount, invalid);
      assert.equal(amount.value, '29.90', 'invalid edits must preserve the previous amount');
    }
    amount.dispatchEvent(new dom.window.CompositionEvent('compositionstart', { bubbles: true }));
    amount.value = '中文';
    amount.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
    amount.dispatchEvent(new dom.window.CompositionEvent('compositionend', { data: '中文', bubbles: true }));
    await settle();
    assert.equal(amount.value, '29.90', 'ending Chinese composition must restore the previous amount');
    await enter(amount, '12345678901234567890.01');
    assert.equal(amount.value, '12345678901234567890.01');
    await enter(amount, '');
    assert.equal(amount.value, '');
  } finally { await editor.close(); }
});
test('the server editor uses searchable currency and editable provider choices', async () => {
  const editor = await assetEditor();
  try {
    const currency = formItem('币种').querySelector<HTMLInputElement>('input[role="combobox"]');
    assert.ok(currency, 'currency must use a dropdown');
    currency.click(); await settle();
    const usd = Array.from(dom.window.document.querySelectorAll<HTMLElement>('[role="option"]')).find(option => option.textContent?.includes('USD'));
    assert.ok(usd); usd.click(); await settle();
    assert.match(formItem('币种').textContent!, /USD/);
    await enter(currency, 'EUR');
    currency.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
    assert.match(formItem('币种').textContent!, /EUR/, 'search followed by Enter chooses the matching currency');
    const provider = formItem('服务商').querySelector<HTMLInputElement>('input[role="combobox"]');
    assert.ok(provider, 'provider must offer built-in and custom choices');
    await enter(provider, '私人机房');
    provider.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
    assert.match(formItem('服务商').textContent!, /私人机房/);
  } finally { await editor.close(); }
});
test('selecting an expiry day defaults to the business day at 23:59:59', async () => {
  const editor = await assetEditor();
  try {
    const input = formItem('当前到期日期').querySelector<HTMLInputElement>('input')!;
    input.click(); await settle();
    const header = dom.window.document.querySelector('.el-date-picker__time-header');
    assert.ok(header, 'expiry must offer time editing as well as the calendar');
    const day = dom.window.document.querySelector<HTMLElement>('.el-date-table td.available:not(.prev-month):not(.next-month)');
    assert.ok(day); day.click(); await settle();
    const confirm = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.el-picker-panel__footer button')).find(button => /^(确定|OK|Confirm)$/.test(button.textContent?.trim() || ''));
    assert.ok(confirm); confirm.click(); await settle();
    assert.match(input.value, /23:59:59$/);
  } finally { await editor.close(); }
});
test('configuration offers preset CPU counts while allowing valid custom counts', async () => {
  const editor = await assetEditor();
  try {
    const cpu = formItem('CPU 核数').querySelector<HTMLInputElement>('input[role="combobox"]');
    assert.ok(cpu, 'CPU count must offer common choices');
    cpu.click(); await settle();
    const four = Array.from(dom.window.document.querySelectorAll<HTMLElement>('[role="option"]')).find(option => option.textContent?.trim() === '4');
    assert.ok(four); four.click(); await settle();
    assert.match(formItem('CPU 核数').textContent!, /4/);
    await enter(cpu, '3');
    cpu.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
    assert.match(formItem('CPU 核数').textContent!, /3/);
    await enter(cpu, '三核');
    cpu.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
    assert.match(formItem('CPU 核数').textContent!, /3/, 'an invalid custom count cannot replace the previous value');
    const memory = formItem('内存').querySelector<HTMLInputElement>('input[role="combobox"]')!;
    await enter(memory, '6.5');
    memory.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
    assert.match(formItem('内存').textContent!, /6\.5/);
  } finally { await editor.close(); }
});
async function mountShell(url = '/tools', options: { authenticated?: boolean; holdRestore?: boolean; failRestoreOnce?: boolean; assets?: any[]; unreadableCreate?: boolean; version?: string; failVersion?: boolean } = {}) {
  const Vue = await import('vue');
  const { default: App, createAppRouter } = await loadComponent('../App', true);
  const originalFetch = globalThis.fetch;
  const requests: string[] = [];
  let authenticated = options.authenticated !== false;
  let failedRestore = false;
  let releaseRestore!: () => void;
  const restoreGate = new Promise<void>(resolve => { releaseRestore = resolve; });
  const session = {
    user: { username: 'operator' },
    expires: '2099-01-01T00:00:00Z',
    absolute_expires: '2099-01-05T00:00:00Z',
    csrf_token: 'shell-test-csrf',
  };
  globalThis.fetch = async (input, init) => {
    const path = String(input);
    requests.push(`${init?.method || 'GET'} ${path}`);
    if (path.endsWith('/auth/me')) {
      if (options.holdRestore) await restoreGate;
      if (options.failRestoreOnce && !failedRestore) {
        failedRestore = true;
        return new Response(JSON.stringify({ detail: '服务暂时不可用，请重试' }), { status: 503, headers: { 'content-type': 'application/json' } });
      }
    }
    if (!authenticated && !path.endsWith('/auth/login'))
      return new Response(JSON.stringify({ detail: '登录已过期' }), { status: 401, headers: { 'content-type': 'application/json' } });
    let data: unknown;
    if (path.endsWith('/auth/me') || path.endsWith('/auth/activity')) data = session;
    else if (path.endsWith('/auth/login')) { authenticated = true; data = session; }
    else if (path.endsWith('/provider-presets')) data={domains:[],servers:[]};
    else if (path.endsWith('/settings/preferences'))
      data = { default_remind_days: 30, check_interval_hours: 24, reminder_time: '09:00', timezone: 'Asia/Shanghai' };
    else if (path.endsWith('/auth/logout')) { authenticated = false; data = {}; }
    else if (options.assets && /^\/api\/v1\/(domains|servers)\?/.test(path)) data={list:options.assets,total:options.assets.length,page:1,size:20};
    else if (options.assets && /^\/api\/v1\/(domains|servers)\/\d+\/renewals\?/.test(path)) data={list:[],total:0,page:1,size:10};
    else if (options.assets && /^\/api\/v1\/(domains|servers)\/\d+\/renewals$/.test(path)) {const body=JSON.parse(String(init?.body));options.assets[0].expires_on=body.expires_on;if(options.unreadableCreate)return new Response('{"data":',{status:201});data={id:1,...body};}
    else if (options.assets && /^\/api\/v1\/(domains|servers)\/\d+$/.test(path)) data=options.assets[0];
    else if (['domains', 'servers', 'groups', 'jobs', 'events', 'notifications/deliveries'].some(resource => path.startsWith(`/api/v1/${resource}?`)))
      data = { list: [], total: 0, page: 1, size: 20 };
    else if (path.endsWith('/settings/notifications')) data = { enabled: false, bark_key_configured: false, bark_server: 'https://api.day.app' };
    else if (path.endsWith('/system/status')) data = statusFixture();
    else if (path.endsWith('/system/version')) {
      if (options.failVersion) return new Response(JSON.stringify({ detail: 'unavailable' }), { status: 503 });
      data = { version: options.version || '0.2.1' };
    }
    else if (path.endsWith('/system/diagnostics')) data = diagnosticsFixture();
    else if (path.endsWith('/settings/automation')) data = { running: false, next_check_at: null, next_reminder_at: null };
    else if (path.endsWith('/dashboard'))
      data = {
        domains: { total: 0, unknown: 0, normal: 0, expiring: 0, due_today: 0, expired: 0 },
        servers: { total: 0, unknown: 0, normal: 0, expiring: 0, due_today: 0, expired: 0 },
        ssl_monitors: { total: 0, unknown: 0, normal: 0, expiring: 0, due_today: 0, expired: 0 },
        attention: [], checks_failed: 0, notifications_failed: 0,
      };
    else throw new Error(`Unexpected shell request: ${path}`);
    return new Response(JSON.stringify({ data }), {
      status: 200,
      headers: { 'content-type': 'application/json' },
    });
  };
  dom.window.history.replaceState(null, '', url);
  const router = createAppRouter();
  const app = Vue.createApp(App);
  await mountApp(app, { router });
  if (!options.holdRestore && !options.failRestoreOnce) await router.isReady();
  for (let attempt = 0; attempt < (options.holdRestore ? 1 : 10); attempt++) {
    await settle();
    if (dom.window.document.querySelector('.app-shell .page-content h1, .login-screen, [role="alert"]')) break;
  }
  if (!options.holdRestore && !options.failRestoreOnce)
    assert.ok(dom.window.document.querySelector('.app-shell, .login-screen'));
  return {
    requests,
    router,
    releaseRestore,
    expireSession() { authenticated = false; },
    async close() {
      const { ElMessageBox } = await import('element-plus');
      ElMessageBox.close();
      app.unmount();
      router.options.history.destroy();
      await settle();
      globalThis.fetch = originalFetch;
    },
  };
}

test('the sidebar opens its running version release and the topbar opens the project', async () => {
  const shell = await mountShell('/tools', { version: '0.2.1' });
  try {
    const release = dom.window.document.querySelector<HTMLAnchorElement>('.sidebar-version a');
    assert.ok(release);
    assert.equal(release.textContent?.trim(), 'v0.2.1');
    assert.equal(release.href, 'https://github.com/mengdebiao/infra-expiry/releases/tag/v0.2.1');
    const project = dom.window.document.querySelector<HTMLAnchorElement>('.topbar .github-link');
    assert.ok(project);
    assert.equal(project.href, 'https://github.com/mengdebiao/infra-expiry');
    for (const link of [release, project]) {
      assert.equal(link.target, '_blank');
      assert.match(link.rel, /noopener/);
      assert.ok(link.getAttribute('aria-label'));
    }
    assert.equal(shell.requests.filter(request => request.endsWith('/system/version')).length, 1);
  } finally { await shell.close(); }
});

test('development and unavailable versions do not link to invented releases', async () => {
  for (const options of [{ version: 'dev' }, { failVersion: true }]) {
    const shell = await mountShell('/tools', options);
    try {
      const version = dom.window.document.querySelector('.sidebar-version');
      assert.ok(version);
      assert.match(version.textContent || '', options.failVersion ? /版本未知/ : /开发版/);
      assert.equal(version.querySelector('a'), null);
      assert.ok(dom.window.document.querySelector('.app-shell'));
    } finally { await shell.close(); }
  }
});
test('logout waits for a decision, cancellation preserves the session, and confirmation sends one request', async () => {
  const shell = await mountShell();
  try {
    const { trigger, item } = await accountAction('退出登录');
    item.click();
    item.click();
    await settle();
    const dialog = dom.window.document.querySelector('.el-message-box');
    assert.ok(dialog, 'logout must ask before ending the session');
    assert.equal(dom.window.document.querySelectorAll('.el-message-box').length, 1);
    assert.equal(shell.requests.filter(path => path.endsWith('/auth/logout')).length, 0);
    const cancel = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.trim() === '取消');
    assert.ok(cancel);
    cancel.click();
    await settle();
    assert.ok(dom.window.document.querySelector('.app-shell'), 'cancellation keeps the current page and session');
    assert.equal(shell.requests.filter(path => path.endsWith('/auth/logout')).length, 0);
    assert.equal(trigger.disabled, false);
    (await accountAction('退出登录')).item.click();
    await settle();
    const confirm = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.el-message-box button')).find(button => button.textContent?.trim() === '退出登录');
    assert.ok(confirm);
    confirm.click();
    await settle();
    assert.equal(shell.requests.filter(path => path === 'POST /api/v1/auth/logout').length, 1);
    assert.ok(dom.window.document.querySelector('.login-screen'), 'confirmation returns to login');
  } finally {
    await shell.close();
  }
});
async function accountAction(label: string) {
  const trigger = dom.window.document.querySelector<HTMLButtonElement>('.topbar button[aria-label^="账号菜单"]');
  assert.ok(trigger, 'the fixed topbar must provide the account menu');
  trigger.click(); await settle();
  const item = Array.from(dom.window.document.querySelectorAll<HTMLElement>('.account-options [role="menuitem"]')).find(element => element.textContent?.trim() === label);
  assert.ok(item, `missing account action ${label}`);
  return { trigger, item };
}
async function confirmLogout() {
  (await accountAction('退出登录')).item.click(); await settle();
  const confirm = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.el-message-box button')).find(button => button.textContent?.trim() === '退出登录');
  assert.ok(confirm); confirm.click(); await settle(); await settle();
}
test('cancelling the logout confirmation restores keyboard focus to the account menu', async () => {
  const shell = await mountShell('/servers');
  try {
    for (const action of ['cancel', 'escape']) {
      const { trigger, item } = await accountAction('退出登录');
      item.click();
      await settle();
      const dialog = dom.window.document.querySelector<HTMLElement>('.el-message-box')!;
      assert.ok(dialog);
      const cancel = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.trim() === '取消')!;
      if (action === 'cancel') cancel.click();
      else cancel.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }));
      await settle(); await settle();
      assert.equal(trigger.disabled, false);
      assert.equal(dom.window.document.activeElement, trigger, `${action} must restore focus to the account trigger`);
      assert.equal(shell.requests.filter(path => path === 'POST /api/v1/auth/logout').length, 0);
    }
  } finally { await shell.close(); }
});
test('the account menu remains available with a collapsed sidebar and Escape keeps the session', async () => {
  const shell = await mountShell('/servers');
  try {
    dom.window.document.querySelector<HTMLButtonElement>('button[aria-label="折叠菜单"]')!.click(); await settle();
    const { trigger, item } = await accountAction('账号设置');
    assert.equal(trigger.getAttribute('aria-label'), '账号菜单：operator');
    assert.equal(dom.window.document.querySelector('.sidebar button[aria-label="退出登录"]'), null);
    item.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true })); await settle();
    assert.equal(trigger.getAttribute('aria-expanded'), 'false');
    assert.equal(dom.window.location.pathname, '/servers');
    assert.equal(shell.requests.filter(request => request === 'POST /api/v1/auth/logout').length, 0);
    assert.equal(dom.window.document.querySelector('.el-message-box'), null);
  } finally { await shell.close(); dom.window.localStorage.removeItem('infra-expiry.sidebarCollapsed'); }
});
test('account settings opens and focuses the account controls without ending the session', async () => {
  const shell = await mountShell('/tools');
  try {
    (await accountAction('账号设置')).item.click(); await settle();
    for (let attempt = 0; attempt < 10; attempt++) { await settle(); if (dom.window.document.getElementById('account-settings')) break; }
    assert.equal(dom.window.location.pathname, '/settings');
    assert.equal(dom.window.location.search, '?section=account');
    const section = dom.window.document.getElementById('account-settings');
    assert.ok(section); assert.equal(dom.window.document.activeElement, section, 'keyboard users should land at the account controls');
    assert.match(section.textContent!, /修改密码/);
    (await accountAction('账号设置')).item.click(); await settle();
    assert.equal(dom.window.document.activeElement, section, 'opening the same account destination restores focus');
    assert.equal(shell.requests.filter(request => (request.startsWith('POST') || request.startsWith('PATCH')) && request !== 'POST /api/v1/auth/activity').length, 0);
  } finally { await shell.close(); }
});
test('opening account settings on the settings page preserves a current preferences draft', async () => {
  const shell = await mountShell('/settings');
  try {
    const days = formItem('默认提前提醒').querySelector<HTMLInputElement>('input')!;
    await enter(days, '45'); days.dispatchEvent(new dom.window.Event('change', { bubbles: true })); await settle();
    (await accountAction('账号设置')).item.click(); await settle();
    assert.equal(dom.window.location.pathname, '/settings');
    assert.equal(dom.window.location.search, '');
    assert.equal(days.value, '45');
    assert.equal(dom.window.document.activeElement, dom.window.document.getElementById('account-settings'));
    assert.equal(dom.window.document.querySelector('.el-message-box'), null, 'moving within settings should not discard the draft');
    assert.equal(shell.requests.filter(request => (request.startsWith('POST') || request.startsWith('PATCH')) && request !== 'POST /api/v1/auth/activity').length, 0);
  } finally { await shell.close(); }
});
async function loginThroughForm() {
  const account = formItem('账号').querySelector<HTMLInputElement>('input')!;
  const password = formItem('密码').querySelector<HTMLInputElement>('input')!;
  await enter(account, 'operator'); await enter(password, 'fixture-password');
  dom.window.document.querySelector<HTMLButtonElement>('.login-submit')!.click();
  await settle(); await settle();
}
async function selectTheme(label: string) {
  const button = dom.window.document.querySelector<HTMLButtonElement>('.theme-select button[aria-label^="外观模式"]');
  assert.ok(button, 'the current page must provide an appearance icon button');
  button.click(); await settle();
  const option = Array.from(dom.window.document.querySelectorAll<HTMLElement>('[role="menuitem"]')).find(item => item.textContent?.trim() === label);
  assert.ok(option, `missing theme choice ${label}`); option.click(); await settle();
}
test('the login page and workspace let the operator choose and retain the appearance mode', async () => {
  let shell = await mountShell('/login', { authenticated: false });
  try {
    await selectTheme('暗黑模式');
    assert.equal(dom.window.document.documentElement.classList.contains('dark'), true);
    assert.equal(dom.window.localStorage.getItem('infra-expiry.themeMode'), 'dark');
    await loginThroughForm();
    assert.ok(dom.window.document.querySelector('.topbar .theme-select'));
    assert.equal(dom.window.document.documentElement.classList.contains('dark'), true, 'logging in must retain the chosen mode');
    await shell.close();
    shell = await mountShell('/tools');
    assert.match(dom.window.document.querySelector('.theme-select button')?.getAttribute('aria-label') || '', /暗黑模式/);
    await selectTheme('明亮模式');
    assert.equal(dom.window.document.documentElement.classList.contains('dark'), false);
    assert.equal(dom.window.localStorage.getItem('infra-expiry.themeMode'), 'light');
    await selectTheme('自动模式');
    assert.equal(dom.window.localStorage.getItem('infra-expiry.themeMode'), 'auto');
    assert.equal(shell.requests.filter(request => (request.startsWith('PATCH') || request.startsWith('POST')) && request !== 'POST /api/v1/auth/activity').length, 0, 'appearance preferences stay on this browser');
  } finally { await shell.close(); }
});
test('logout replaces the URL with login and successful login restores the full original page', async () => {
  const shell = await mountShell('/domains?status=expired');
  try {
    const historyLength = dom.window.history.length;
    await confirmLogout();
    assert.equal(dom.window.location.pathname, '/login');
    assert.equal(new URLSearchParams(dom.window.location.search).get('redirect'), '/domains?status=expired');
    await loginThroughForm();
    assert.equal(dom.window.location.pathname, '/domains');
    assert.equal(dom.window.location.search, '?status=expired');
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '域名');
    assert.equal(dom.window.history.length, historyLength, 'login transitions replace the history entry');
  } finally { await shell.close(); }
});
test('an unauthenticated direct asset URL redirects to login before loading assets', async () => {
  const shell = await mountShell('/servers?status=unknown', { authenticated: false });
  try {
    assert.equal(dom.window.location.pathname, '/login');
    assert.equal(new URLSearchParams(dom.window.location.search).get('redirect'), '/servers?status=unknown');
    assert.ok(dom.window.document.querySelector('.login-screen'));
    assert.equal(shell.requests.filter(request => request.startsWith('GET /api/v1/servers')).length, 0);
    await loginThroughForm();
    assert.equal(dom.window.location.pathname, '/servers');
    assert.equal(dom.window.location.search, '?status=unknown');
  } finally { await shell.close(); }
});
test('login restores accepted business paths with a trailing slash or different case', async () => {
  for (const path of ['/servers/?status=unknown', '/Servers?status=unknown']) {
    const shell = await mountShell(path, { authenticated: false });
    try {
      assert.equal(dom.window.location.pathname, '/login');
      assert.equal(new URLSearchParams(dom.window.location.search).get('redirect'), path);
      await loginThroughForm();
      assert.equal(dom.window.location.pathname + dom.window.location.search, path);
      assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '服务器');
      await confirmLogout();
      assert.equal(new URLSearchParams(dom.window.location.search).get('redirect'), path);
    } finally { await shell.close(); }
  }
});
test('the initial session check stays visually silent instead of flashing a startup card', async () => {
  const shell = await mountShell('/tools', { holdRestore: true });
  try {
    assert.equal(dom.window.document.querySelector('#mount')!.textContent?.trim(), '', 'a quick session check must not flash a centered loading card');
    assert.equal(shell.requests.filter(request => !request.endsWith('/auth/me')).length, 0);
    shell.releaseRestore(); await settle(); await settle();
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '工具箱');
  } finally { shell.releaseRestore(); await shell.close(); }
});
test('a slow session check shows a lightweight status and does not start asset requests', async () => {
  const shell = await mountShell('/servers', { holdRestore: true });
  try {
    await new Promise(resolve => setTimeout(resolve, 550)); await settle();
    assert.ok(dom.window.document.querySelector('[role="status"][aria-label="正在检查登录状态"]'));
    assert.equal(dom.window.document.querySelector('.app-shell, .login-screen, .el-dialog, .el-message-box'), null);
    assert.equal(shell.requests.filter(request => !request.endsWith('/auth/me')).length, 0);
    shell.releaseRestore(); await settle(); await settle();
    assert.equal(dom.window.document.querySelector('[role="status"]'), null);
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '服务器');
    assert.equal(shell.requests.filter(request => request.endsWith('/auth/me')).length, 1);
  } finally { shell.releaseRestore(); await shell.close(); }
});
test('a failed initial session check shows an error and retry returns to the requested page', async () => {
  const shell = await mountShell('/tools', { failRestoreOnce: true });
  try {
    assert.match(dom.window.document.querySelector('[role="alert"]')?.textContent || '', /服务暂时不可用/);
    assert.equal(dom.window.document.querySelector('.app-shell, .login-screen'), null);
    const retry = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('[role="alert"] button')).find(button => button.textContent?.trim() === '重新加载');
    assert.ok(retry); retry.click(); await settle(); await settle();
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '工具箱');
    assert.equal(dom.window.document.querySelector('[role="alert"]'), null);
  } finally { await shell.close(); }
});
test('a session that expires on an API request returns to login with the current page', async () => {
  const shell = await mountShell('/servers?status=unknown');
  try {
    shell.expireSession();
    const refresh = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.page-content button')).find(button => button.getAttribute('aria-label') === '刷新列表' || button.getAttribute('title') === '刷新列表');
    assert.ok(refresh); refresh.click(); await settle(); await settle();
    assert.equal(dom.window.location.pathname, '/login');
    assert.equal(new URLSearchParams(dom.window.location.search).get('redirect'), '/servers?status=unknown');
    await loginThroughForm();
    assert.equal(dom.window.location.pathname, '/servers');
    assert.equal(dom.window.location.search, '?status=unknown');
  } finally { await shell.close(); }
});
test('a direct login URL defaults to overview and cannot redirect to an external or unknown route', async () => {
  for (const value of [undefined, '//example.com', 'https://example.com', '/login', '/api/v1/domains', '/missing', '/constructor', '/__proto__', '/servers//', '/servers\\evil', '/tools#fragment', ['/servers', '/tools']]) {
    const query = new URLSearchParams();
    if (Array.isArray(value)) value.forEach(item => query.append('redirect', item));
    else if (value !== undefined) query.set('redirect', value);
    const shell = await mountShell('/login' + (query.size ? '?' + query : ''));
    try {
      assert.equal(dom.window.location.pathname, '/dashboard');
      assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '概览');
    } finally { await shell.close(); }
  }
});
test('an authenticated visit to login returns to a valid internal page without showing the form', async () => {
  const shell = await mountShell('/login?redirect=%2Fservers%3Fstatus%3Dunknown');
  try {
    assert.equal(dom.window.location.pathname, '/servers');
    assert.equal(dom.window.location.search, '?status=unknown');
    assert.equal(dom.window.document.querySelector('.login-screen'), null);
  } finally { await shell.close(); }
});
test('logging out with an unsaved draft needs one confirmation and preserves the return address', async () => {
  const shell = await mountShell('/groups');
  try {
    const add = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.page-content button')).find(button => button.textContent?.trim() === '新增分组');
    assert.ok(add); add.click(); await settle();
    await enter(formItem('分组名称').querySelector<HTMLInputElement>('input')!, '未保存的草稿');
    await confirmLogout();
    assert.equal(dom.window.location.pathname, '/login');
    assert.equal(new URLSearchParams(dom.window.location.search).get('redirect'), '/groups');
    assert.equal(dom.window.document.querySelectorAll('.el-message-box').length, 0, 'logout must not trigger a second discard confirmation');
  } finally { await shell.close(); }
});
test('desktop navigation can collapse without changing the page and remembers the choice after remount', async () => {
  dom.window.localStorage.clear();
  let shell = await mountShell();
  try {
    const collapse = dom.window.document.querySelector<HTMLButtonElement>('button[aria-label="折叠菜单"]');
    assert.ok(collapse);
    collapse.click();
    await settle();
    assert.ok(dom.window.document.querySelector('.app-shell.sidebar-collapsed'));
    assert.equal(dom.window.location.pathname, '/tools');
    assert.equal(dom.window.location.hash, '');
    assert.deepEqual(
      Array.from(dom.window.document.querySelectorAll('nav button[aria-label]'), button => button.getAttribute('aria-label')),
      ['概览', '域名', '服务器', 'SSL 证书', '资产分组', '工具箱', '系统日志', '系统状态', '系统设置'],
      'collapsed entries retain their names and system status follows logs',
    );
    assert.equal(dom.window.document.querySelector('nav [aria-current="page"]')?.getAttribute('aria-label'), '工具箱');
    assert.equal(dom.window.document.querySelector('nav .nav-arrow'), null, 'selected entries do not imply an expandable submenu');
    await shell.close();
    shell = await mountShell();
    assert.ok(dom.window.document.querySelector('.app-shell.sidebar-collapsed'), 'the saved choice survives a reload');
    const expand = dom.window.document.querySelector<HTMLButtonElement>('button[aria-label="展开菜单"]');
    assert.ok(expand);
    expand.click();
    await settle();
    assert.equal(dom.window.document.querySelector('.app-shell.sidebar-collapsed'), null);
    assert.equal(dom.window.location.pathname, '/tools');
    assert.equal(dom.window.location.hash, '');
  } finally {
    await shell.close();
    dom.window.localStorage.clear();
  }
});
test('a direct page path selects the page and menu navigation uses clean URLs', async () => {
  const shell = await mountShell('/tools');
  try {
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '工具箱');
    dom.window.document.querySelector<HTMLButtonElement>('nav button[aria-label="服务器"]')!.click();
    await settle();
    assert.equal(dom.window.location.pathname, '/servers');
    assert.equal(dom.window.location.hash, '');
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '服务器');
  } finally { await shell.close(); }
});
test('selecting the current page closes the mobile navigation without adding history', async () => {
  const shell = await mountShell('/tools');
  try {
    const initialHistory = dom.window.history.length;
    dom.window.document.querySelector<HTMLButtonElement>('button[aria-label="打开导航"]')!.click(); await settle();
    assert.ok(dom.window.document.querySelector('.sidebar.open'));
    dom.window.document.querySelector<HTMLButtonElement>('nav button[aria-label="工具箱"]')!.click(); await settle();
    assert.equal(dom.window.document.querySelector('.sidebar.open'), null);
    assert.equal(dom.window.history.length, initialHistory);
    assert.equal(dom.window.location.pathname, '/tools');
  } finally { await shell.close(); }
});
test('browser back and forward keep the visible page aligned with the clean URL', async () => {
  const shell = await mountShell('/tools');
  try {
    await shell.router.push('/servers'); await settle();
    await shell.router.push('/domains'); await settle();
    dom.window.history.back(); await settle();
    assert.equal(dom.window.location.pathname, '/servers');
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '服务器');
    dom.window.history.forward(); await settle();
    assert.equal(dom.window.location.pathname, '/domains');
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '域名');
    assert.equal(dom.window.location.hash, '');
  } finally { await shell.close(); }
});
test('direct query parameters reach asset filters and activity tabs', async () => {
  const shell = await mountShell('/domains?status=expired');
  try {
    assert.ok(shell.requests.some(request => request.startsWith('GET /api/v1/domains?') && new URL(request.slice(4), 'http://127.0.0.1').searchParams.get('status') === 'expired'));
    await shell.router.push('/domains?status=unknown'); await settle();
    assert.ok(shell.requests.some(request => request.startsWith('GET /api/v1/domains?') && new URL(request.slice(4), 'http://127.0.0.1').searchParams.get('status') === 'unknown'));
    await shell.router.push('/activity?tab=deliveries');
    await settle(); await settle();
    assert.equal(dom.window.document.querySelector('[role="tab"][aria-selected="true"]')?.textContent?.trim(), '通知记录');
    assert.ok(shell.requests.some(request => request.startsWith('GET /api/v1/notifications/deliveries?')));
    assert.equal(dom.window.location.search, '?tab=deliveries');
    assert.equal(dom.window.location.hash, '');
    await shell.router.push('/activity?tab=jobs'); await settle();
    assert.equal(dom.window.document.querySelector('[role="tab"][aria-selected="true"]')?.textContent?.trim(), '检测与任务');
    assert.ok(shell.requests.some(request => request.startsWith('GET /api/v1/jobs?')));
  } finally { await shell.close(); }
});
test('cancelling a back navigation preserves unsaved form values and the current history entry', async () => {
  const shell = await mountShell('/tools');
  try {
    await shell.router.push('/groups'); await settle(); await settle();
    const add = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.page-content button')).find(button => button.textContent?.trim() === '新增分组');
    assert.ok(add); add.click(); await settle();
    const input = formItem('分组名称').querySelector<HTMLInputElement>('input')!;
    await enter(input, '保留未保存输入');
    dom.window.history.back(); await settle();
    const cancel = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.el-message-box button')).find(button => button.textContent?.trim() === '继续编辑');
    assert.ok(cancel); cancel.click(); await settle(); await settle();
    assert.equal(dom.window.location.pathname, '/groups');
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '资产分组');
    assert.equal(input.value, '保留未保存输入');
    dom.window.history.back(); await settle();
    const discard = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.el-message-box button')).find(button => button.textContent?.trim() === '放弃修改');
    assert.ok(discard); discard.click(); await settle(); await settle();
    assert.equal(dom.window.location.pathname, '/tools');
    assert.equal(dom.window.document.querySelector('.breadcrumb strong')?.textContent, '工具箱');
  } finally { await shell.close(); }
});
test('removing a disk updates the actual editor without submitting its containing form', async () => {
  const Vue = await import('vue'),
    { ElForm } = await import('element-plus');
  const ConfigurationEditor = await loadComponent('ConfigurationEditor');
  const model = Vue.ref({
    cpu_count: null,
    cpu_kind: 'unknown',
    memory_size: null,
    memory_unit: 'GB',
    disks: [
      { size: '20.00', unit: 'GB', type: 'ssd' },
      { size: '40.00', unit: 'GB', type: 'nvme' },
    ],
    bandwidth_size: null,
    bandwidth_unit: 'Mbps',
    bandwidth_kind: 'unknown',
    traffic_mode: 'unknown',
    traffic_size: null,
    traffic_unit: 'GB',
    notes: '',
  });
  let submissions = 0;
  const app = Vue.createApp({
    render: () =>
      Vue.h(
        ElForm,
        {
          onSubmit: (event: SubmitEvent) => {
            event.preventDefault();
            submissions++;
          },
        },
        () => [
          Vue.h(ConfigurationEditor, {
            modelValue: model.value,
            'onUpdate:modelValue': (value: any) => (model.value = value),
          }),
          Vue.h('button', { type: 'submit', 'data-test': 'submit' }, '保存'),
        ],
      ),
  });
  try {
    await mountApp(app);
    await Vue.nextTick();
    assert.equal(dom.window.document.querySelectorAll('.disk-row').length, 2);
    const remove = dom.window.document.querySelector<HTMLButtonElement>(
      'button[aria-label="移除磁盘 1"]',
    );
    assert.ok(remove);
    remove.click();
    await Vue.nextTick();
    assert.equal(submissions, 0, 'disk removal must not submit the asset form');
    assert.equal(model.value.disks.length, 1);
    assert.equal(model.value.disks[0].size, '40.00');
    assert.equal(dom.window.document.querySelectorAll('.disk-row').length, 1);
    dom.window.document
      .querySelector<HTMLButtonElement>('button[data-test="submit"]')!
      .click();
    assert.equal(submissions, 1, 'an intentional submit still saves normally');
  } finally {
    app.unmount();
  }
});
test('the actual asset form disables editing and configuration actions while its save is pending', async () => {
  const Vue = await import('vue');
  const AssetForm = await loadComponent('AssetForm');
  const open = Vue.ref(false);
  let saved = 0,
    request: any;
  let release!: () => void;
  const pending = new Promise<void>((resolve) => (release = resolve)),
    originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, init) => {
    if (String(url).endsWith('/provider-presets')) return new Response(JSON.stringify({data:{domains:[],servers:[]}}));
    request = { url, payload: JSON.parse(String(init?.body)) };
    await pending;
    return new Response(
      JSON.stringify({ data: { id: 1, ...request.payload } }),
      { status: 200, headers: { 'content-type': 'application/json' } },
    );
  };
  const app = Vue.createApp({
    render: () =>
      Vue.h(AssetForm, {
        modelValue: open.value,
        'onUpdate:modelValue': (value: boolean) => (open.value = value),
        kind: 'servers',
        groups: [],
        defaultDays: 30,
        optionsReady: true,
        onSaved: () => saved++,
      }),
  });
  try {
    await mountApp(app);
    open.value = true;
    await Vue.nextTick();
    await Vue.nextTick();
    const name = dom.window.document.querySelector<HTMLInputElement>(
      'input[placeholder="例如：东京主服务器"]',
    );
    assert.ok(name);
    name.value = '保存中的服务器';
    name.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
    await Vue.nextTick();
    const save = Array.from(
      dom.window.document.querySelectorAll<HTMLButtonElement>('button'),
    ).find((button) => button.textContent?.trim() === '保存资产');
    assert.ok(save);
    save.click();
    await Vue.nextTick();
    assert.equal(request.url, '/api/v1/servers');
    assert.equal(request.payload.name, '保存中的服务器');
    assert.equal(
      name.disabled,
      true,
      'the submitted name cannot change while waiting for the response',
    );
    const remove = dom.window.document.querySelector<HTMLButtonElement>(
      'button[aria-label="移除磁盘 1"]',
    );
    assert.ok(remove);
    assert.equal(
      remove.disabled,
      true,
      'native configuration actions also respect saving',
    );
    assert.equal(open.value, true);
    assert.equal(saved, 0);
    release();
    await new Promise((resolve) => setTimeout(resolve, 0));
    await Vue.nextTick();
    assert.equal(open.value, false);
    assert.equal(saved, 1);
  } finally {
    release();
    await new Promise((resolve) => setTimeout(resolve, 0));
    app.unmount();
    globalThis.fetch = originalFetch;
  }
});
test('domain form presents independent detection and reference price without old mode radio', async()=>{
 const Vue = await import('vue'); const Form=await loadComponent('AssetForm');const open=Vue.ref(false);
 const app=Vue.createApp({render:()=>Vue.h(Form,{modelValue:open.value,'onUpdate:modelValue':(v:boolean)=>open.value=v,kind:'domains',groups:[],defaultDays:30,optionsReady:true})});
 try{await mountApp(app);open.value=true;await settle();assert.equal(dom.window.document.querySelector('.source-selector'),null);assert.ok(formItem('参考续费金额'));}finally{app.unmount();await settle();}
});
async function renewalEditor(
  resource: 'domains' | 'servers',
  options: {
    record?: any;
    failure?: 'network' | 'validation' | 'malformed200' | 'malformed201';
    retryFailures?: Array<number | 'network'>;
    timezone?: string;
    holdPreferences?: boolean;
  } = {},
) {
  const Vue = await import('vue');
  const Dialog = await loadComponent('RenewalDialog');
  const open = Vue.ref(false), requests: any[] = [];
  let saved = 0, hold = false, release!: () => void;
  let releasePreferences: (() => void) | undefined;
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, init) => {
    if (String(url).endsWith('/settings/preferences')) {
      if (options.holdPreferences) await new Promise<void>(resolve => releasePreferences = resolve);
      return new Response(JSON.stringify({ data: { timezone: options.timezone || 'Asia/Shanghai' } }));
    }
    const body = JSON.parse(String(init?.body));
    requests.push({ url, method: init?.method, body });
    if (hold) await new Promise<void>(resolve => release = resolve);
    if (requests.length === 1 && options.failure === 'network') throw new Error('network');
    if (requests.length === 1 && options.failure?.startsWith('malformed'))
      return new Response('{"data":', { status: options.failure === 'malformed200' ? 200 : 201 });
    if (requests.length === 1 && options.failure === 'validation')
      return new Response(JSON.stringify({ detail: 'validation rejected' }), { status: 422 });
    const retryFailure = requests.length > 1 ? options.retryFailures?.[requests.length - 2] : undefined;
    if (retryFailure === 'network') throw new Error('network');
    if (retryFailure)
      return new Response(JSON.stringify({
        detail: retryFailure === 403 ? 'CSRF token is invalid' : 'retry rejected',
      }), { status: retryFailure });
    return new Response(JSON.stringify({ data: { id: 9, ...body } }));
  };
  const asset = { id: 1, provider:'',management_url:'',effective_management_url:'',management_status:'active', name: '续费资产', expires_on: '2028-02-29T15:59:59.000Z', renewal_price: '89.90', currency: 'CNY' };
  const app = Vue.createApp({ render: () => Vue.h(Dialog, {
    modelValue: open.value,
    'onUpdate:modelValue': (value: boolean) => open.value = value,
    resource, asset, record: options.record, onSaved: () => saved++,
  }) });
  await mountApp(app);
  open.value = true;
  await settle();
  await settle();
  return {
    requests, open,
    releasePreferences() { releasePreferences?.(); },
    get saved() { return saved; },
    hold() { hold = true; },
    release() { hold = false; release?.(); },
    async close() {
      hold = false;
      releasePreferences?.();
      release?.();
      await settle();
      app.unmount();
      globalThis.fetch = originalFetch;
      await settle();
    },
  };
}
test('late business timezone preferences refresh an already mounted expiry input', async () => {
  const editor = await renewalEditor('servers', { timezone: 'UTC', holdPreferences: true });
  try {
    assert.equal(buttonNamed('保存续费').disabled, true);
    editor.releasePreferences(); await settle();
    const input = formItem('前期到期日期').querySelector<HTMLInputElement>('input')!;
    assert.equal(input.value, '2028-02-29 15:59:59');
    buttonNamed('原期限 +1 年').click(); await settle();
    buttonNamed('保存续费').click(); await settle();
    assert.equal(editor.requests[0].body.previous_expires_on, '2028-02-29T15:59:59.000Z');
    assert.equal(editor.requests[0].body.expires_on, '2029-02-28T15:59:59.000Z');
  } finally { await editor.close(); }
});
test('a nonexistent business time prevents renewal submission until corrected', async () => {
  const record = { id: 8, renewed_on: null, previous_expires_on: null,
    expires_on: '2026-03-08T06:59:59.000000000Z', price: null, currency: 'CNY', notes: '' };
  const editor = await renewalEditor('servers', { timezone: 'America/New_York', record });
  try {
    const input = formItem('新到期日期').querySelector<HTMLInputElement>('input')!;
    await enter(input, '2026-03-08 02:30:00');
    input.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
    assert.match(formItem('新到期日期').textContent!, /不存在/);
    assert.equal(buttonNamed('保存续费').disabled, true);
    buttonNamed('保存续费').click(); await settle();
    assert.equal(editor.requests.length, 0);
    await enter(input, '2026-03-08 03:30:00');
    input.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
    assert.equal(buttonNamed('保存续费').disabled, false);
    buttonNamed('保存续费').click(); await settle();
    assert.equal(editor.requests[0].body.expires_on, '2026-03-08T07:30:00.000Z');
  } finally { await editor.close(); }
});
test('both actual renewal dialogs preserve unknown payment and clamp old leap-day expiry',async()=>{
 for(const resource of ['domains','servers'] as const){const editor=await renewalEditor(resource);try{
  assert.equal(formItem('本次实付金额').querySelector<HTMLInputElement>('input')!.value,'');assert.match(formItem('本次实付金额').textContent!,/89.90 CNY/);
  buttonNamed('原期限 +1 年').click();await settle();assert.equal(formItem('新到期日期').querySelector<HTMLInputElement>('input')!.value,'2029-02-28 23:59:59');
  buttonNamed('保存续费').click();await settle();assert.equal(editor.requests[0].url,`/api/v1/${resource}/1/renewals`);assert.equal(editor.requests[0].body.price,null);assert.equal(editor.requests[0].body.mode,'record');assert.equal(editor.requests[0].body.previous_expires_on,'2028-02-29T15:59:59.000Z');assert.equal(editor.saved,1);
 }finally{await editor.close();}}
});
test('uncertain create locks submitted draft and retries exact UUID and body',async()=>{
 const editor=await renewalEditor('domains',{failure:'network'});try{
  buttonNamed('原期限 +1 年').click();await settle();editor.hold();buttonNamed('保存续费').click();await settle();
  assert.equal(formItem('本次实付金额').querySelector<HTMLInputElement>('input')!.disabled,true);assert.equal(buttonNamed('取消').disabled,true);
  editor.release();await settle();assert.equal(editor.open.value,true);assert.ok(buttonNamed('重试确认'));assert.equal(formItem('前期到期日期').querySelector<HTMLInputElement>('input')!.disabled,true);
  const original=structuredClone(editor.requests[0].body);buttonNamed('重试确认').click();await settle();assert.deepEqual(editor.requests[1].body,original);assert.equal(editor.saved,1);
 }finally{await editor.close();}
});
test('history edit failure retains draft and excludes mode and key from PATCH',async()=>{
 const record={id:8,renewed_on:null,previous_expires_on:null,expires_on:'2027-01-01T15:59:59.000Z',price:null,currency:'CNY',notes:'old'};
 const editor=await renewalEditor('servers',{record,failure:'validation'});try{
  const notes=formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!;notes.value='保留编辑草稿';notes.dispatchEvent(new dom.window.Event('input',{bubbles:true}));await settle();buttonNamed('保存续费').click();await settle();
  assert.equal(editor.open.value,true);assert.equal(notes.value,'保留编辑草稿');assert.equal(notes.disabled,false);assert.equal(editor.requests[0].method,'PATCH');assert.equal(editor.requests[0].body.renewed_on,null);assert.equal('mode' in editor.requests[0].body,false);assert.equal('request_key' in editor.requests[0].body,false);
  buttonNamed('取消').click();await settle();buttonNamed('继续编辑').click();await settle();assert.equal(editor.open.value,true);assert.equal(notes.value,'保留编辑草稿');
 }finally{await editor.close();}
});
test('actual renewal history paginates and reloads after edit and deletion',async()=>{
 const Vue = await import('vue');const History=await loadComponent('RenewalHistory');const originalFetch=globalThis.fetch;const requests:string[]=[];let count=11,changed=0;
 globalThis.fetch=async(url,init)=>{const path=String(url),method=init?.method || 'GET';requests.push(`${method} ${path}`);if(path.endsWith('/settings/preferences'))return new Response(JSON.stringify({data:{timezone:'Asia/Shanghai'}}));if(method==='DELETE'){count--;return new Response(JSON.stringify({data:{ok:true}}));}if(method==='PATCH')return new Response(JSON.stringify({data:{}}));const page=new URL(path,'http://local').searchParams.get('page');return new Response(JSON.stringify({data:{list:[{id:page==='2'?11:1,renewed_on:'2026-01-01',previous_expires_on:null,expires_on:'2027-01-01T15:59:59.000Z',price:null,currency:'CNY',notes:'历史备注',created_at:'2026-01-01T00:00:00Z',updated_at:'2026-01-01T00:00:00Z'}],total:count,page:Number(page),size:10}}));};
 const app=Vue.createApp({render:()=>Vue.h(History,{resource:'domains',asset:{id:1,expires_on:'2030-01-01T15:59:59.000Z'},onChanged:()=>changed++})});
 try{await mountApp(app);await settle();assert.match(dom.window.document.querySelector('.renewal-record')!.textContent!,/实付：未知/);dom.window.document.querySelector<HTMLButtonElement>('.btn-next')!.click();await settle();assert.ok(requests.at(-1)?.includes('page=2'));
 buttonNamed('更正历史').click();await settle();await settle();buttonNamed('保存续费').click();await settle();assert.ok(requests.some(r=>r==='PATCH /api/v1/domains/1/renewals/11'));assert.equal(changed,1);assert.ok(requests.at(-1)?.includes('page=2'));
 buttonNamed('删除').click();await settle();assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!,/不改变当前到期日期/);const confirm=dom.window.document.querySelector<HTMLButtonElement>('.el-message-box__btns .el-button--primary')!;confirm.click();await settle();assert.ok(requests.includes('DELETE /api/v1/domains/1/renewals/11'));assert.equal(changed,2);
 }finally{app.unmount();globalThis.fetch=originalFetch;await settle();}
});
test('expiry correction waits for business timezone and blocks nonexistent local times', async () => {
 const Vue = await import('vue'); const Dialog = await loadComponent('ExpiryCorrectionDialog');
 const open = Vue.ref(false), originalFetch = globalThis.fetch, requests: any[] = [];
 let release!: () => void;
 globalThis.fetch = async (url, init) => {
   if (String(url).endsWith('/settings/preferences')) {
     await new Promise<void>(resolve => release = resolve);
     return new Response(JSON.stringify({ data: { timezone: 'America/New_York' } }));
   }
   requests.push({ url, body: JSON.parse(String(init?.body)) });
   return new Response(JSON.stringify({ data: {} }));
 };
 const asset = { id: 1, name: 'example.com', expires_on: '2026-03-08T06:59:59.000000000Z',
   detected_expires_on: '2026-03-08T07:30:00.123456789Z', last_check_status: 'succeeded' };
 const app = Vue.createApp({ render: () => Vue.h(Dialog, { modelValue: open.value,
   'onUpdate:modelValue': (v: boolean) => open.value = v, resource: 'domains', asset }) });
 try {
   await mountApp(app); open.value = true; await settle();
   assert.equal(buttonNamed('确认日期更正').disabled, true);
   release(); await settle();
   const input = formItem('更正后的到期日期').querySelector<HTMLInputElement>('input')!;
   assert.equal(input.value, '2026-03-08 01:59:59');
   await enter(input, '2026-03-08 02:30:00');
   input.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
   assert.match(formItem('更正后的到期日期').textContent!, /不存在/);
   assert.equal(buttonNamed('确认日期更正').disabled, true);
   buttonNamed('确认日期更正').click(); await settle();
   assert.equal(dom.window.document.querySelector('.el-message-box'), null);
   assert.equal(requests.length, 0);
   buttonNamed('采用最近检测日期').click(); await settle();
   assert.equal(buttonNamed('确认日期更正').disabled, false);
   buttonNamed('确认日期更正').click(); await settle();
   buttonNamed('确认更正').click(); await settle();
   assert.equal(requests[0].body.expires_on, '2026-03-08T07:30:00.123456789Z');
 } finally { release?.(); app.unmount(); globalThis.fetch = originalFetch; await settle(); }
});
test('adopting the same deadline or reopening clears a rejected expiry edit', async () => {
 const Vue = await import('vue'); const Dialog = await loadComponent('ExpiryCorrectionDialog');
 const open = Vue.ref(false), originalFetch = globalThis.fetch;
 globalThis.fetch = async (url) => {
   assert.ok(String(url).endsWith('/settings/preferences'));
   return new Response(JSON.stringify({ data: { timezone: 'America/New_York' } }));
 };
 const asset = { id: 1, name: 'example.com', expires_on: '2026-03-08T06:59:59.000000000Z',
   detected_expires_on: '2026-03-08T06:59:59.000000000Z', last_check_status: 'succeeded' };
 const app = Vue.createApp({ render: () => Vue.h(Dialog, { modelValue: open.value,
   'onUpdate:modelValue': (v: boolean) => open.value = v, resource: 'domains', asset }) });
 try {
   await mountApp(app); open.value = true; await settle();
   for (const action of ['adopt', 'reopen']) {
     const input = formItem('更正后的到期日期').querySelector<HTMLInputElement>('input')!;
     await enter(input, '2026-03-08 02:30:00');
     input.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true })); await settle();
     assert.equal(buttonNamed('确认日期更正').disabled, true);
     if (action === 'adopt') { buttonNamed('采用最近检测日期').click(); await settle(); }
     else {
       buttonNamed('取消').click(); await settle();
       if (dom.window.document.querySelector('.el-message-box')) { buttonNamed('放弃修改').click(); await settle(); }
       assert.equal(open.value, false);
       open.value = true; await settle();
     }
     assert.equal(formItem('更正后的到期日期').querySelector('[role="alert"]'), null, action);
     assert.equal(formItem('更正后的到期日期').querySelector<HTMLInputElement>('input')!.value, '2026-03-08 01:59:59');
     assert.equal(buttonNamed('确认日期更正').disabled, false);
   }
 } finally { app.unmount(); globalThis.fetch = originalFetch; await settle(); }
});
test('expiry correction adopts detected date only after explicit confirmation',async()=>{
 const Vue = await import('vue');const Dialog=await loadComponent('ExpiryCorrectionDialog');const open=Vue.ref(false);const originalFetch=globalThis.fetch;const requests:any[]=[];let saved=0;
 globalThis.fetch=async(url,init)=>{if(String(url).endsWith('/settings/preferences'))return new Response(JSON.stringify({data:{timezone:'Asia/Shanghai'}}));requests.push({url,body:JSON.parse(String(init?.body))});return new Response(JSON.stringify({data:{}}));};
 const asset={id:1,name:'example.com',expires_on:'2030-01-01T15:59:59.000Z',detected_expires_on:'2029-01-01T15:59:59.000Z',last_check_status:'succeeded'};
 const app=Vue.createApp({render:()=>Vue.h(Dialog,{modelValue:open.value,'onUpdate:modelValue':(v:boolean)=>open.value=v,resource:'domains',asset,onSaved:()=>saved++})});
 try{await mountApp(app);open.value=true;await settle();buttonNamed('采用最近检测日期').click();await settle();buttonNamed('确认日期更正').click();await settle();assert.equal(requests.length,0);assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!,/2030-01-01.*2029-01-01/);assert.equal(formItem('更正后的到期日期').querySelector<HTMLInputElement>('input')!.disabled,true);buttonNamed('确认更正').click();await settle();assert.deepEqual(requests[0],{url:'/api/v1/domains/1/expiry-correction',body:{expires_on:'2029-01-01T15:59:59.000Z',expected_expires_on:'2030-01-01T15:59:59.000Z',source:'detected',notes:''}});assert.equal(saved,1);
 }finally{app.unmount();globalThis.fetch=originalFetch;await settle();}
});
test('renewal notes clear and unknown previous expiry disables year shortcuts',async()=>{
 const editor=await renewalEditor('domains');try{
  const notes=formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!;notes.value='待清空备注';notes.dispatchEvent(new dom.window.Event('input',{bubbles:true}));await settle();buttonNamed('清空').click();await settle();assert.equal(notes.value,'');
  const date=formItem('前期到期日期').querySelector<HTMLInputElement>('input')!;await enter(date,'');date.dispatchEvent(new dom.window.Event('change',{bubbles:true}));date.dispatchEvent(new dom.window.FocusEvent('blur',{bubbles:true}));await settle();assert.equal(buttonNamed('原期限 +1 年').disabled,true);
 }finally{await editor.close();}
});
test('domain and server desktop/mobile list and detail entries refresh current expiry and history',async()=>{
 for(const resource of ['domains','servers']){
  const assets=[{id:1,provider:'',management_url:'',effective_management_url:'',management_status:'active',name:'统一续费入口',group_id:null,expires_on:'2028-02-29T15:59:59.000Z',renewal_price:null,currency:'CNY',status:'normal',remaining_days:30,reminder_enabled:true,remind_days:null,effective_remind_days:30,expiry_source:'manual',expiry_verification:'pending'}];
  const shell=await mountShell(`/${resource}`,{assets});
  try{await settle();const renew=Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.row-actions button')).find(b=>b.textContent?.trim()==='续费');assert.ok(renew);assert.ok(Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.mobile-card-actions button')).some(b=>b.textContent?.trim()==='续费'));
   dom.window.document.querySelector<HTMLButtonElement>('.el-table .table-name')!.click();await settle();assert.ok(buttonNamed('记录续费'));const before=shell.requests.filter(r=>r.includes('/renewals?page=')).length;
   buttonNamed('记录续费').click();await settle();await settle();buttonNamed('原期限 +1 年').click();await settle();buttonNamed('保存续费').click();await settle();await settle();
   assert.equal(assets[0].expires_on,'2029-02-28T15:59:59.000Z');assert.match(dom.window.document.querySelector('.detail-expiry')!.textContent!,/2029-02-28/);assert.ok(shell.requests.filter(r=>r.includes('/renewals?page=')).length>before);assert.ok(shell.requests.filter(r=>r.startsWith(`GET /api/v1/${resource}?`)).length>1);
  }finally{await shell.close();}
 }
});
test('leaving the actual renewal draft can be cancelled without losing notes', async () => {
  const assets = [{ id: 1, provider:'',management_url:'',effective_management_url:'',management_status:'active', name: '草稿资产', group_id: null, expires_on: '2028-01-01T15:59:59.000Z', status: 'normal', remaining_days: 30, reminder_enabled: true, remind_days: null, effective_remind_days: 30 }];
  const shell = await mountShell('/domains', { assets });
  try {
    await settle();
    const renew = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.row-actions button')).find(button => button.textContent?.trim() === '续费');
    assert.ok(renew);
    renew.click();
    await settle();
    await settle();
    const notes = formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!;
    notes.value = '离开时保留草稿';
    notes.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
    await settle();
    dom.window.document.querySelector<HTMLButtonElement>('nav button[aria-label="工具箱"]')!.click();
    await settle();
    assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!, /尚有未保存的修改，确定离开吗？/);
    assert.doesNotMatch(dom.window.document.querySelector('.el-message-box')!.textContent!, /上次登记结果尚未确认/);
    buttonNamed('继续编辑').click();
    await settle();
    assert.equal(dom.window.location.pathname, '/domains');
    assert.equal(notes.value, '离开时保留草稿');
    assert.equal(shell.requests.filter(request => request.startsWith('POST') && request !== 'POST /api/v1/auth/activity').length, 0);
  } finally {
    await shell.close();
  }
});
test('unreadable successful renewal responses lock the draft and replay original intent', async () => {
  for (const failure of ['malformed200', 'malformed201'] as const) {
    const editor = await renewalEditor('domains', { failure });
    try {
      buttonNamed('原期限 +1 年').click();
      await settle();
      buttonNamed('保存续费').click();
      await settle();
      assert.equal(editor.open.value, true);
      assert.equal(formItem('本次实付金额').querySelector<HTMLInputElement>('input')!.disabled, true);
      assert.equal(formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!.disabled, true);
      const original = structuredClone(editor.requests[0].body);
      buttonNamed('重试确认').click();
      await settle();
      assert.deepEqual(editor.requests[1].body, original);
      assert.equal(editor.saved, 1);
    } finally {
      await editor.close();
    }
  }
});
for (const resource of ['domains', 'servers'] as const) {
  test(`${resource} unresolved create survives rejected retries and confirms the original intent`, async () => {
    const failures = [403, 422, 409, 503, 'network'] as const;
    const editor = await renewalEditor(resource, {
      failure: 'malformed201',
      retryFailures: [...failures],
    });
    try {
      const amount = formItem('本次实付金额').querySelector<HTMLInputElement>('input')!;
      const notes = formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!;
      await enter(amount, '12.34');
      await enter(notes, '原付款备注');
      buttonNamed('原期限 +1 年').click();
      await settle();
      buttonNamed('保存续费').click();
      await settle();
      const original = structuredClone(editor.requests[0].body);
      assert.equal(original.price, '12.34');
      assert.equal(original.notes, '原付款备注');
      for (const failure of failures) {
        buttonNamed('重试确认').click();
        await settle();
        assert.equal(editor.open.value, true);
        assert.equal(editor.saved, 0);
        assert.equal(amount.disabled, true, `retry ${failure} cannot establish the original outcome`);
        assert.equal(notes.disabled, true);
        assert.equal(amount.value, '12.34');
        assert.equal(notes.value, '原付款备注');
        for (const label of ['实际付款日期', '前期到期日期', '新到期日期']) {
          assert.equal(formItem(label).querySelector<HTMLInputElement>('input')!.disabled, true);
        }
        assert.equal(buttonNamed('原期限 +1 年').disabled, true);
        assert.match(dom.window.document.querySelector('[role="alert"]')!.textContent!, /登记结果尚未确认/);
      }
      buttonNamed('重试确认').click();
      await settle();
      assert.equal(editor.requests.length, 7);
      for (const request of editor.requests) {
        assert.equal(request.url, `/api/v1/${resource}/1/renewals`);
        assert.equal(request.method, 'POST');
        assert.deepEqual(request.body, original, 'every attempt must replay the frozen body and UUID');
      }
      assert.equal(editor.saved, 1);
      assert.equal(editor.open.value, false);
    } finally {
      await editor.close();
    }
  });
  test(`${resource} unresolved create after retry rejection needs informed abandonment`, async () => {
    const editor = await renewalEditor(resource, { failure: 'malformed201', retryFailures: [403] });
    try {
      buttonNamed('原期限 +1 年').click();
      await settle();
      buttonNamed('保存续费').click();
      await settle();
      buttonNamed('重试确认').click();
      await settle();
      buttonNamed('取消').click();
      await settle();
      assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!, /上次登记结果尚未确认.*无法.*重试/);
      buttonNamed('继续编辑').click();
      await settle();
      assert.equal(editor.open.value, true);
      assert.equal(formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!.disabled, true);
      assert.ok(buttonNamed('重试确认'));
      buttonNamed('取消').click();
      await settle();
      buttonNamed('放弃修改').click();
      await settle();
      assert.equal(editor.open.value, false);
      assert.equal(editor.saved, 0);
      assert.equal(editor.requests.length, 2);
    } finally {
      await editor.close();
    }
  });
}
test('definitive create validation failure keeps the draft editable', async () => {
  for (const resource of ['domains', 'servers'] as const) {
    const editor = await renewalEditor(resource, { failure: 'validation' });
    try {
      buttonNamed('原期限 +1 年').click();
      await settle();
      buttonNamed('保存续费').click();
      await settle();
      assert.equal(editor.open.value, true);
      const amount = formItem('本次实付金额').querySelector<HTMLInputElement>('input')!;
      const notes = formItem('备注').querySelector<HTMLTextAreaElement>('textarea')!;
      assert.equal(amount.disabled, false);
      assert.equal(notes.disabled, false);
      const rejectedKey = editor.requests[0].body.request_key;
      await enter(amount, '0');
      await enter(notes, '修正后提交');
      buttonNamed('保存续费').click();
      await settle();
      assert.equal(editor.requests[1].body.price, '0');
      assert.equal(editor.requests[1].body.notes, '修正后提交');
      assert.notEqual(editor.requests[1].body.request_key, rejectedKey);
      assert.equal(editor.saved, 1);
      assert.equal(editor.open.value, false);
    } finally {
      await editor.close();
    }
  }
});
test('unresolved renewal route and drawer discard explain losing the original retry', async () => {
  for (const boundary of ['route', 'drawer']) {
    const assets = [{ id: 1, provider:'',management_url:'',effective_management_url:'',management_status:'active', name: '未确认登记', group_id: null, expires_on: '2028-01-01T15:59:59.000Z', status: 'normal', remaining_days: 30, reminder_enabled: true, remind_days: null, effective_remind_days: 30 }];
    const shell = await mountShell('/domains', { assets, unreadableCreate: true });
    try {
      await settle();
      if (boundary === 'drawer') {
        dom.window.document.querySelector<HTMLButtonElement>('.el-table .table-name')!.click();
        await settle();
        buttonNamed('补录历史').click();
      } else {
        const renew = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('.row-actions button')).find(button => button.textContent?.trim() === '续费');
        assert.ok(renew);
        renew.click();
      }
      await settle();
      await settle();
      buttonNamed('原期限 +1 年').click();
      await settle();
      buttonNamed('保存续费').click();
      await settle();
      const leave = () => {
        const selector = boundary === 'route' ? 'nav button[aria-label="工具箱"]' : '.el-drawer__close-btn';
        dom.window.document.querySelector<HTMLButtonElement>(selector)!.click();
      };
      leave();
      await settle();
      assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!, /上次登记结果尚未确认.*无法.*重试/);
      buttonNamed('继续编辑').click();
      await settle();
      assert.equal(dom.window.location.pathname, '/domains');
      assert.ok(buttonNamed('重试确认'));
      leave();
      await settle();
      assert.match(dom.window.document.querySelector('.el-message-box')!.textContent!, /上次登记结果尚未确认.*无法.*重试/);
      buttonNamed('放弃修改').click();
      await settle();
      if (boundary === 'route') assert.equal(dom.window.location.pathname, '/tools');
      else assert.equal(dom.window.document.querySelector('.renewal-history'), null);
    } finally {
      await shell.close();
    }
  }
});

test('direct system status URL survives login return path',async()=>{
 const shell=await mountShell('/system-status',{authenticated:false});
 try{assert.equal(dom.window.location.pathname,'/login');assert.equal(new URLSearchParams(dom.window.location.search).get('redirect'),'/system-status');await loginThroughForm();assert.equal(dom.window.location.pathname,'/system-status');assert.match(dom.window.document.querySelector('.system-status-page')!.textContent!,/任务与运行计划/);assert.ok(![...dom.window.document.querySelectorAll('nav a')].some(a=>a.getAttribute('href')==='/system-status'))}finally{await shell.close()}
});
