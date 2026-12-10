import test, { after } from 'node:test';
import assert from 'node:assert/strict';
import { createComponentHarness } from './component-harness.ts';

const harness = await createComponentHarness({
  resolveEntry: name => new URL(`../src/pages/${name}.vue`, import.meta.url),
  externalRouter: true,
});
const { dom, loadComponent, mountApp, formItem, buttonNamed, enter, settle } = harness;
after(harness.cleanup);

async function settingsPage(options: { failAutomationOnce?: boolean; holdAutomation?: boolean } = {}) {
  const Vue = await import('vue');
  const { createRouter, createMemoryHistory } = await import('vue-router');
  const Page = await loadComponent('SettingsPage');
  const app = Vue.createApp(Page);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/settings', component: Page }] });
  await router.push('/settings');
  const originalFetch = globalThis.fetch, originalSetInterval = globalThis.setInterval;
  const requests: string[] = [];
  let automationCalls = 0, intervalCallback: (() => void) | undefined;
  let releaseAutomation!: () => void;
  const automationGate = new Promise<void>(resolve => { releaseAutomation = resolve; });
  globalThis.setInterval = ((callback: () => void, delay?: number, ...args: unknown[]) => {
    if (delay === 7000) intervalCallback = callback;
    return originalSetInterval(callback, delay, ...args);
  }) as typeof setInterval;
  globalThis.fetch = async (input, init) => {
    const path = String(input), method = init?.method || 'GET';
    requests.push(`${method} ${path}`);
    let data: unknown;
    if (path.endsWith('/settings/preferences')) data = method === 'PATCH'
      ? { ...JSON.parse(String(init?.body)), timezone: 'Asia/Shanghai' }
      : { default_remind_days: 30, check_interval_hours: 24, reminder_time: '09:00', timezone: 'Asia/Shanghai' };
    else if (path.endsWith('/settings/notifications')) data = { enabled: true, bark_key_configured: true, bark_server: 'https://api.day.app' };
    else if (path.endsWith('/settings/automation')) {
      automationCalls++;
      if (options.holdAutomation) await automationGate;
      if (options.failAutomationOnce && automationCalls===1) return new Response(JSON.stringify({detail:'运行计划暂时无法读取'}),{status:503});
      data={running:true,next_check_at:'2026-12-10T12:00:00Z',next_reminder_at:'2026-12-11T01:00:00Z'};
    } else if (path.endsWith('/notifications/test')) data = { jobs: [{ id: 42, state: 'pending' }] };
    else if (path.endsWith('/jobs/42')) data = { id: 42, state: 'succeeded' };
    else throw new Error(`Unexpected settings request: ${method} ${path}`);
    return new Response(JSON.stringify({ data }), { headers: { 'content-type': 'application/json' } });
  };
  await mountApp(app, { router });
  for (let attempt = 0; attempt < 10; attempt++) {
    await settle();
    if (dom.window.document.querySelector('.settings-layout')) break;
  }
  return {
    requests,
    releaseAutomation,
    tick() { assert.ok(intervalCallback); intervalCallback(); },
    async close() {
      releaseAutomation();
      await settle();
      app.unmount();
      await settle();
      globalThis.fetch = originalFetch;
      globalThis.setInterval = originalSetInterval;
    },
  };
}

function runtimeValue(label: string) {
  const term = Array.from(dom.window.document.querySelectorAll('.automation-panel dt'))
    .find(item => item.textContent?.trim() === label);
  assert.ok(term, `missing runtime statistic ${label}`);
  return term.nextElementSibling?.textContent?.trim();
}

test('settings show a plan and link to details while refreshing preserves unsaved preferences',async()=>{
 const page=await settingsPage();try{
  assert.equal(runtimeValue('自动任务'),'已启动');
  assert.equal(dom.window.document.querySelector('.runtime-settings-link')?.getAttribute('href'),'/system-status');
  const days=formItem('默认提前提醒').querySelector<HTMLInputElement>('input')!;await enter(days,'45');days.dispatchEvent(new dom.window.Event('change',{bubbles:true}));await settle();
  dom.window.document.querySelector<HTMLButtonElement>('[aria-label="刷新运行安排"]')!.click();await settle();assert.equal(days.value,'45');assert.equal(page.requests.filter(x=>x.endsWith('/system/diagnostics')).length,0);
 }finally{await page.close()}
});
test('plan failure stays local while preferences still save and retry',async()=>{
 const page=await settingsPage({failAutomationOnce:true});try{
  assert.match(dom.window.document.querySelector('.automation-panel')!.textContent!,/运行计划暂时无法读取/);assert.equal(dom.window.document.querySelector('.page-state'),null);
  const days=formItem('默认提前提醒').querySelector<HTMLInputElement>('input')!;await enter(days,'45');days.dispatchEvent(new dom.window.Event('change',{bubbles:true}));await settle();buttonNamed('保存偏好').click();await settle();assert.ok(page.requests.includes('PATCH /api/v1/settings/preferences'));assert.doesNotMatch(dom.window.document.querySelector('.automation-panel')!.textContent!,/运行计划暂时无法读取/);
 }finally{await page.close()}
});
test('slow plan requests leave configuration and notification polling usable',async()=>{
 const page=await settingsPage({holdAutomation:true});try{
  assert.ok(formItem('默认提前提醒').querySelector('input'));buttonNamed('发送测试通知').click();await settle();page.tick();await settle();assert.ok(page.requests.includes('GET /api/v1/jobs/42'));assert.match(dom.window.document.querySelector('.test-notification-result')!.textContent!,/确认发送成功/);assert.equal(page.requests.filter(x=>x.endsWith('/system/diagnostics')).length,0);
 }finally{await page.close()}
});
