import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';
import type { App } from 'vue';
import type { Router } from 'vue-router';

export async function createComponentHarness(options: {
  resolveEntry: (name: string) => URL;
  externalRouter?: boolean;
}) {
  // Each test file creates its own DOM, globals snapshot and compiled modules.
  // Vue and Element Plus must be loaded only after browser globals are installed.
  const dom = new JSDOM('<!doctype html><html><body></body></html>', {
    url: 'http://127.0.0.1/',
    pretendToBeVisual: true,
    runScripts: 'outside-only',
  });
  dom.window.eval(await readFile(new URL('../public/theme.js', import.meta.url), 'utf8'));
  const previous = new Map<string, PropertyDescriptor | undefined>();
  const instance = randomUUID();
  let moduleInstance = 0;
  // jsdom has no layout engine; preserve real focus while providing scrolling.
  dom.window.HTMLElement.prototype.scrollIntoView = function () {};
  for (const key of [
    'window', 'document', 'location', 'history', 'localStorage', 'Node',
    'Element', 'HTMLElement', 'HTMLInputElement', 'HTMLButtonElement',
    'HTMLTextAreaElement', 'HTMLSelectElement', 'NodeFilter', 'SVGElement',
    'MutationObserver', 'getComputedStyle', 'navigator', 'Event', 'CustomEvent',
    'CompositionEvent', 'MouseEvent', 'KeyboardEvent', 'FocusEvent',
    'requestAnimationFrame', 'cancelAnimationFrame',
  ]) {
    previous.set(key, Object.getOwnPropertyDescriptor(globalThis, key));
    const value = (dom.window as any)[key];
    Object.defineProperty(globalThis, key, {
      configurable: true,
      writable: true,
      value: ['getComputedStyle', 'requestAnimationFrame', 'cancelAnimationFrame'].includes(key)
        ? value.bind(dom.window) : value,
    });
  }

  async function settle() {
    const { nextTick } = await import('vue');
    await new Promise<void>(resolve => setTimeout(resolve, 0));
    await nextTick();
    await new Promise<void>(resolve => dom.window.requestAnimationFrame(() =>
      dom.window.requestAnimationFrame(() => resolve())));
    await nextTick();
  }

  async function cleanup() {
    const { ElMessage, ElMessageBox } = await import('element-plus');
    ElMessageBox.close();
    ElMessage.closeAll();
    await settle();
    dom.window.close();
    for (const [key, descriptor] of previous) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else Reflect.deleteProperty(globalThis, key);
    }
  }

  async function loadComponent(name: string, wholeModule = false) {
    // Real SFCs and Element Plus components; only external HTTP is replaced by tests.
    const { build } = await import('vite'), { default: vuePlugin } = await import('@vitejs/plugin-vue');
    const bundled = await build({
      configFile: false,
      root: fileURLToPath(new URL('..', import.meta.url)),
      logLevel: 'silent',
      plugins: [vuePlugin()],
      build: {
        write: false,
        minify: false,
        lib: { entry: fileURLToPath(options.resolveEntry(name)), formats: ['es'] },
        rolldownOptions: {
          external: ['vue', 'element-plus', ...(options.externalRouter ? ['vue-router'] : [])],
          output: { codeSplitting: false },
        },
      },
    });
    const outputs = Array.isArray(bundled) ? bundled.flatMap(value => value.output) : bundled.output;
    const chunk = outputs.find(item => item.type === 'chunk');
    assert.ok(chunk && chunk.type === 'chunk');
    let code = chunk.code;
    for (const [name, url] of [
      ['vue', new URL('../node_modules/vue/index.mjs', import.meta.url).href],
      ['element-plus', new URL('../node_modules/element-plus/es/index.mjs', import.meta.url).href],
      ['vue-router', import.meta.resolve('vue-router')],
    ]) {
      code = code.replace(new RegExp(`(from|import) ["']${name}["']`, 'g'),
        (_match, keyword) => `${keyword} ${JSON.stringify(url)}`);
    }
    const module = await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64') + `#${instance}-${++moduleInstance}`);
    return wholeModule ? module : module.default;
  }

  function mountTarget() {
    dom.window.document.body.innerHTML = '<div id="mount"></div>';
    return dom.window.document.querySelector('#mount')!;
  }

  async function mountApp(app: App, options: { router?: Router } = {}) {
    const { default: ElementPlus } = await import('element-plus');
    app.use(ElementPlus);
    if (options.router) app.use(options.router);
    app.mount(mountTarget());
  }

  function formItem(label: string) {
    const item = Array.from(dom.window.document.querySelectorAll<HTMLElement>('.el-form-item'))
      .find(item => item.querySelector('.el-form-item__label')?.textContent?.trim() === label);
    assert.ok(item, `missing field ${label}`);
    return item;
  }

  function buttonNamed(name: string, selector = 'button') {
    const button = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>(selector))
      .find(button => button.textContent?.trim() === name);
    assert.ok(button, `missing button ${name}`);
    return button;
  }

  async function enter(input: HTMLInputElement | HTMLTextAreaElement, text: string) {
    input.value = text;
    input.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
    await settle();
  }

  return { dom, loadComponent, mountApp, formItem, buttonNamed, enter, settle, cleanup };
}
