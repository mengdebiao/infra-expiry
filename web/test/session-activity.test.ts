import test from 'node:test';
import assert from 'node:assert/strict';
import { JSDOM } from 'jsdom';
import { startSessionActivity } from '../src/session-activity.ts';

function activityBrowser() {
  const dom = new JSDOM('<input id="a"><input id="b">', { pretendToBeVisual: true });
  const doc = dom.window.document;
  const listeners = new Map<string, EventListenerOrEventListenerObject>();
  const originalAdd = doc.addEventListener.bind(doc);
  doc.addEventListener = ((type: string, listener: EventListenerOrEventListenerObject, options?: boolean | AddEventListenerOptions) => {
    listeners.set(type, listener);
    originalAdd(type, listener, options);
  }) as Document['addEventListener'];
  return {
    dom,
    focus(id: string) { dom.window.document.querySelector<HTMLInputElement>(id)!.focus(); },
    // JSDOM cannot generate trusted device input. Deliver that browser-owned
    // input at the listener boundary; script focus below uses the real DOM.
    interact(type = 'pointerdown') {
      const listener = listeners.get(type);
      assert.ok(listener, `missing input listener ${type}`);
      const event = { type, isTrusted: true } as Event;
      if (typeof listener === 'function') listener.call(doc, event);
      else listener.handleEvent(event);
    },
    visibility(state: 'hidden' | 'visible') {
      Object.defineProperty(dom.window.document, 'visibilityState', { configurable: true, value: state });
      dom.window.document.dispatchEvent(new dom.window.Event('visibilitychange'));
    },
  };
}
async function flush() { for (let i = 0; i < 8; i++) await Promise.resolve(); }

test('opening a foreground page renews once while idle time never generates a heartbeat', async t => {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'] });
  const browser = activityBrowser();
  let requests = 0;
  const stop = startSessionActivity(browser.dom.window.document, async () => { requests++; });
  try {
    await flush();
    assert.equal(requests, 1);
    t.mock.timers.tick(180000);
    await flush();
    assert.equal(requests, 1, 'leaving the page open must not keep the session alive');
    browser.dom.window.document.dispatchEvent(new browser.dom.window.KeyboardEvent('keydown', { bubbles: true }));
    await flush();
    assert.equal(requests, 1, 'script-generated activity must not renew the session');
    browser.focus('#a'); browser.focus('#b');
    await flush();
    assert.equal(requests, 1, 'script-generated focus can be trusted but must not renew');
    browser.interact();
    await flush();
    assert.equal(requests, 2, 'trusted device interaction should renew the session');
  } finally { stop(); browser.dom.window.close(); }
});

test('frequent interactions are merged and the final interaction is sent without continued heartbeats', async t => {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'] });
  const browser = activityBrowser();
  let requests = 0;
  const stop = startSessionActivity(browser.dom.window.document, async () => { requests++; });
  try {
    await flush();
    t.mock.timers.tick(30000);
    browser.interact('pointerdown'); browser.interact('keydown'); browser.interact('input');
    await flush();
    assert.equal(requests, 1);
    t.mock.timers.tick(30000);
    await flush();
    assert.equal(requests, 2, 'the trailing activity must be recorded');
    t.mock.timers.tick(180000);
    await flush();
    assert.equal(requests, 2, 'a trailing renewal must not start a heartbeat');
  } finally { stop(); browser.dom.window.close(); }
});

test('hidden pages neither start renewal nor flush pending activity on becoming visible', async t => {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'] });
  const browser = activityBrowser();
  browser.visibility('hidden');
  let requests = 0;
  const stop = startSessionActivity(browser.dom.window.document, async () => { requests++; });
  try {
    await flush(); assert.equal(requests, 0);
    browser.interact('wheel');
    t.mock.timers.tick(60000);
    await flush(); assert.equal(requests, 0);
    browser.visibility('visible');
    await flush(); assert.equal(requests, 0, 'visibility refresh alone is not user activity');
    browser.interact('touchstart');
    await flush(); assert.equal(requests, 1);
    browser.interact('input');
    browser.visibility('hidden');
    t.mock.timers.tick(60000);
    await flush(); assert.equal(requests, 1, 'pending activity must be dropped when the page is hidden');
    browser.visibility('visible');
    await flush(); assert.equal(requests, 1);
  } finally { stop(); browser.dom.window.close(); }
});

test('renewal does not overlap and stopping discards queued activity and listeners', async t => {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'] });
  const browser = activityBrowser();
  let requests = 0;
  let finish!: () => void;
  const stop = startSessionActivity(browser.dom.window.document, async () => {
    requests++;
    await new Promise<void>(resolve => { finish = resolve; });
  });
  try {
    await flush();
    t.mock.timers.tick(60000);
    browser.interact('keydown'); browser.interact('pointerdown');
    await flush(); assert.equal(requests, 1, 'an in-flight renewal must not overlap');
    stop(); finish();
    await flush();
    t.mock.timers.tick(180000);
    browser.interact();
    await flush(); assert.equal(requests, 1, 'logout/unmount must prevent pending renewal');
  } finally { stop(); browser.dom.window.close(); }
});

test('failed activity can retry after another real interaction without an automatic retry loop', async t => {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'] });
  const browser = activityBrowser();
  let requests = 0;
  const stop = startSessionActivity(browser.dom.window.document, async () => {
    requests++;
    if (requests === 1) throw new Error('offline');
  });
  try {
    await flush();
    t.mock.timers.tick(120000);
    await flush(); assert.equal(requests, 1);
    browser.interact();
    await flush(); assert.equal(requests, 2);
  } finally { stop(); browser.dom.window.close(); }
});
