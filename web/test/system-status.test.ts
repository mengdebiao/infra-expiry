import test, {after} from 'node:test';
import assert from 'node:assert/strict';
import {createComponentHarness} from './component-harness.ts';
import {statusFixture,diagnosticsFixture} from './status-fixtures.ts';
const harness=await createComponentHarness({resolveEntry:name=>new URL(`../src/pages/${name}.vue`,import.meta.url),externalRouter:true});
const {dom,loadComponent,mountApp,settle,buttonNamed}=harness;
after(harness.cleanup);
async function page(name:string,options:{hold?:boolean,fail?:boolean,stale?:boolean,warning?:boolean}={}){
 const Vue=await import('vue'),{createRouter,createMemoryHistory}=await import('vue-router');
 const Page=await loadComponent(name);const app=Vue.createApp(Page);
 const router=createRouter({history:createMemoryHistory(),routes:[{path:'/',component:Page},{path:'/system-status',component:Page},{path:'/activity',component:{template:'<div>任务记录入口</div>'}}]});await router.push('/');
 const previousFetch=globalThis.fetch,previousInterval=globalThis.setInterval;
 let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve});
 const calls:string[]=[];let tick!:()=>void;
 globalThis.setInterval=((callback:()=>void,delay?:number)=>{if(delay===30000)tick=callback;return previousInterval(callback,delay)}) as typeof setInterval;
 globalThis.fetch=async(input)=>{const path=String(input);calls.push(path);
  if(path.endsWith('/dashboard')){const counts={total:2,unknown:0,normal:1,expiring:1,due_today:0,expired:0};return new Response(JSON.stringify({data:{domains:counts,servers:counts,ssl_monitors:counts,attention:[],checks_failed:0,notifications_failed:0}}))}
  if(options.hold)await gate;if(options.fail)return new Response(JSON.stringify({detail:'unavailable'}),{status:503});
  const data=path.endsWith('/system/status')?statusFixture(options.warning?'warning':'healthy'):diagnosticsFixture(options.warning?'warning':'healthy');
  if(options.stale){if('status' in data)data.status.timestamp=new Date(Date.now()-120000).toISOString();else data.timestamp=new Date(Date.now()-120000).toISOString()}
  return new Response(JSON.stringify({data}));
 };
 await mountApp(app,{router});await settle();
 return {calls,options,router,tick:()=>tick(),release,async close(){release();await settle();app.unmount();await settle();globalThis.fetch=previousFetch;globalThis.setInterval=previousInterval}};
}
test('a slow status request does not block dashboard assets',async()=>{const p=await page('DashboardPage',{hold:true});try{assert.ok(dom.window.document.querySelector('.metrics-grid'));assert.match(dom.window.document.querySelector('.system-status-summary')!.textContent!,/状态确认中/);p.tick();await settle();assert.equal(p.calls.filter(x=>x.endsWith('/system/status')).length,1);p.release();await settle();assert.match(dom.window.document.querySelector('.system-status-summary')!.textContent!,/未发现运行异常/)}finally{await p.close()}});
test('dashboard status failures show unknown while assets remain readable and retry recovers',async()=>{const p=await page('DashboardPage',{fail:true});try{assert.ok(dom.window.document.querySelector('.metrics-grid'));assert.match(dom.window.document.querySelector('.system-status-summary')!.textContent!,/状态未知/);p.options.fail=false;dom.window.document.querySelector<HTMLButtonElement>('[aria-label="刷新系统状态"]')!.click();await settle();assert.match(dom.window.document.querySelector('.system-status-summary')!.textContent!,/未发现运行异常/)}finally{await p.close()}});
test('current warnings disappear after recovery and hidden pages pause status requests',async()=>{const p=await page('DashboardPage',{warning:true});try{assert.match(dom.window.document.querySelector('.system-status-summary')!.textContent!,/自动检测未按计划推进/);Object.defineProperty(dom.window.document,'visibilityState',{configurable:true,value:'hidden'});p.tick();await settle();assert.equal(p.calls.filter(x=>x.endsWith('/system/status')).length,1);p.options.warning=false;Object.defineProperty(dom.window.document,'visibilityState',{configurable:true,value:'visible'});dom.window.document.dispatchEvent(new dom.window.Event('visibilitychange'));await settle();assert.doesNotMatch(dom.window.document.querySelector('.system-status-summary')!.textContent!,/自动检测未按计划推进/);assert.match(dom.window.document.querySelector('.system-status-summary')!.textContent!,/未发现运行异常/)}finally{Object.defineProperty(dom.window.document,'visibilityState',{configurable:true,value:'visible'});await p.close()}});
test('expired successful snapshots are shown as unknown',async()=>{const p=await page('DashboardPage',{stale:true});try{assert.match(dom.window.document.querySelector('.system-status-summary')!.textContent!,/状态未知/);assert.doesNotMatch(dom.window.document.querySelector('.system-status-summary')!.textContent!,/未发现运行异常/)}finally{await p.close()}});
test('details expose queue evidence and technical statistics with retry after unavailable response',async()=>{const p=await page('SystemStatusPage',{fail:true});try{assert.match(dom.window.document.body.textContent!,/状态未知/);p.options.fail=false;buttonNamed('重新加载').click();await settle();assert.match(dom.window.document.querySelector('.system-status-page')!.textContent!,/Bark 通知/);assert.match(dom.window.document.querySelector('.runtime-queue')!.textContent!,/4 项/);assert.ok(dom.window.document.querySelector('details'));assert.match(dom.window.document.querySelector('.system-status-page')!.textContent!,/4xx/);assert.match(dom.window.document.querySelector('.system-status-page')!.textContent!,/堆内存/)}finally{await p.close()}});
