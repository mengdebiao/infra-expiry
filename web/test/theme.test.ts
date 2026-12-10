import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { JSDOM } from 'jsdom';

async function browserTheme(options: { saved?: string; dark?: boolean; blocked?: boolean } = {}) {
  const dom = new JSDOM('<!doctype html><html><head><meta name="theme-color" content="#f4f6fa"></head><body></body></html>', {
    url: 'http://localhost:8081/login', runScripts: 'outside-only',
  });
  const listeners = new Set<(event: { matches: boolean }) => void>();
  const media = { matches: !!options.dark, addEventListener(_name: string, listener: (event: { matches: boolean }) => void) { listeners.add(listener); } };
  Object.defineProperty(dom.window, 'matchMedia', { value: (query: string) => {
    assert.equal(query, '(prefers-color-scheme: dark)'); return media;
  } });
  if (options.saved !== undefined) dom.window.localStorage.setItem('infra-expiry.themeMode', options.saved);
  if (options.blocked) Object.defineProperty(dom.window, 'localStorage', { get() { throw new dom.window.DOMException('Blocked', 'SecurityError'); } });
  dom.window.eval(await readFile(new URL('../public/theme.js', import.meta.url), 'utf8'));
  return {
    dom, controller: (dom.window as any).infraExpiryTheme,
    system(dark: boolean) { media.matches = dark; listeners.forEach(listener => listener({ matches: dark })); },
    otherTab(mode: string | null) {
      if (mode === null) dom.window.localStorage.removeItem('infra-expiry.themeMode');
      else dom.window.localStorage.setItem('infra-expiry.themeMode', mode);
      dom.window.dispatchEvent(new dom.window.StorageEvent('storage', { key: 'infra-expiry.themeMode', newValue: mode, storageArea: dom.window.localStorage }));
    },
    close() { dom.window.close(); },
  };
}
test('saved dark appearance is applied before the application mounts', async () => {
  const browser = await browserTheme({ saved: 'dark' });
  try {
    const root = browser.dom.window.document.documentElement;
    assert.ok(root.classList.contains('dark'));
    assert.equal(root.style.colorScheme, 'dark');
    assert.equal(root.dataset.themeMode, 'dark');
    assert.equal(browser.dom.window.document.querySelector('meta[name="theme-color"]')?.getAttribute('content'), '#101827');
    assert.equal(browser.dom.window.document.body.childElementCount, 0);
  } finally { browser.close(); }
});
test('automatic appearance follows system changes while explicit choices keep their mode', async () => {
  const browser = await browserTheme({ dark: true });
  try {
    const root = browser.dom.window.document.documentElement;
    assert.equal(browser.controller.getState().mode, 'auto');
    assert.equal(browser.controller.getState().resolved, 'dark');
    browser.system(false); assert.equal(root.classList.contains('dark'), false);
    browser.controller.setMode('dark'); browser.system(false);
    assert.ok(root.classList.contains('dark'));
    browser.controller.setMode('light'); browser.system(true);
    assert.equal(root.classList.contains('dark'), false);
    browser.controller.setMode('auto'); assert.ok(root.classList.contains('dark'));
    assert.equal(browser.dom.window.localStorage.getItem('infra-expiry.themeMode'), 'auto');
  } finally { browser.close(); }
});
test('invalid saved appearance falls back to the current system preference', async () => {
  const browser = await browserTheme({ saved: 'unexpected', dark: true });
  try { assert.equal(browser.controller.getState().mode, 'auto'); assert.equal(browser.controller.getState().resolved, 'dark'); }
  finally { browser.close(); }
});
test('blocked storage still allows appearance changes for the current page', async () => {
  const browser = await browserTheme({ blocked: true });
  try {
    browser.controller.setMode('dark'); assert.ok(browser.dom.window.document.documentElement.classList.contains('dark'));
    browser.controller.setMode('light'); assert.equal(browser.dom.window.document.documentElement.classList.contains('dark'), false);
  } finally { browser.close(); }
});
test('appearance changes in another tab update this page and cleared preferences return to automatic', async () => {
  const browser = await browserTheme({ dark: true, saved: 'light' });
  try {
    browser.otherTab('dark'); assert.ok(browser.dom.window.document.documentElement.classList.contains('dark'));
    browser.otherTab('light'); assert.equal(browser.dom.window.document.documentElement.classList.contains('dark'), false);
    browser.otherTab(null); assert.equal(browser.controller.getState().mode, 'auto'); assert.equal(browser.controller.getState().resolved, 'dark');
  } finally { browser.close(); }
});
test('unmounted appearance controls unsubscribe from subsequent changes', async () => {
  const browser = await browserTheme();
  try {
    const observed: string[] = [];
    const stop = browser.controller.subscribe((state: { mode: string }) => observed.push(state.mode));
    browser.controller.setMode('dark'); assert.deepEqual(observed, ['dark']);
    stop(); browser.controller.setMode('light'); assert.deepEqual(observed, ['dark']);
  } finally { browser.close(); }
});
test('renewal layouts inherit theme tokens and mobile form spacing',async()=>{
 const css=await readFile(new URL('../src/style.css',import.meta.url),'utf8');const theme=await readFile(new URL('../src/theme.css',import.meta.url),'utf8');
 assert.match(css,/\.renewal-record small\s*\{\s*color:var\(--text-muted\)/);assert.match(theme,/--text-muted:/);assert.match(css,/\.renewal-shortcuts[^}]*gap:8px/);assert.match(css,/@media \(max-width: 640px\)[^\n]*\.renewal-heading/);assert.match(css,/\.renewal-shortcuts \.el-button \+ \.el-button[^}]*margin-left:0/);
});
