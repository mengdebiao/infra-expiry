import test from 'node:test';
import assert from 'node:assert/strict';
import { createClient } from '../src/api.ts';
import { blankAsset, prepareAsset } from '../src/forms.ts';
test('both resource renewal APIs send nullable price and native correction paths', async () => {
 const client=createClient(); const calls:any[]=[];
 client.request=async (path:string, method='GET', body?:unknown):Promise<any> => {calls.push({path,method,body}); return {};};
 for(const resource of ['domains','servers'] as const){
 await client.renew(resource,3,{request_key:'11111111-1111-4111-8111-111111111111',mode:'history',renewed_on:'2026-01-01',previous_expires_on:null,expires_on:'2028-01-01T15:59:59.000Z',price:null,currency:'CNY',notes:''});
 await client.renewals(resource,3,2,10);
 assert.equal(calls.at(-2).path,`/${resource}/3/renewals`);assert.equal(calls.at(-2).body.price,null);assert.equal(calls.at(-1).path,`/${resource}/3/renewals?page=2&size=10`);
 }
});
test('domain payload uses current expiry and reference price with no old mode',()=>{
 const d={...blankAsset('domains'),name:'example.com',renewal_price:'0'};
 const p=prepareAsset('domains',d);assert.equal('expiry_mode' in p,false);assert.equal(p.renewal_price,'0');
 assert.equal(prepareAsset('ssl-monitors',{...blankAsset('ssl-monitors'),host:'example.com'}).expiry_mode,'automatic');
});
test('renewal date rules, year clamp, business timezone and stable intent retries',async()=>{
 const r=await import('../src/renewals.ts');
 assert.equal(r.addRenewalYears('2028-02-29T15:59:59.000Z',1),'2029-02-28T15:59:59.000Z');assert.equal(r.addRenewalYears('2026-12-31T15:59:59.000Z',2),'2028-12-31T15:59:59.000Z');
 assert.equal(r.businessToday('Asia/Shanghai',new Date('2026-12-09T18:00:00Z')),'2026-12-10');
 const asset={id:1,expires_on:'2030-01-01T15:59:59.000Z',registered_on:'2020-01-01',currency:'CNY'} as any;
 const draft=r.newRenewalDraft(asset,'2026-12-10');assert.equal(draft.price,null);assert.equal(draft.renewed_on,'2026-12-10');
 const h={...draft,previous_expires_on:null,expires_on:'2029-01-01T15:59:59.000Z'};
 assert.equal(r.prepareRenewal(asset,h,'history','2026-12-10').price,null);
 assert.throws(()=>r.prepareRenewal(asset,h,'record','2026-12-10'),/当前/);
 for(const price of ['-1','中文','1.234'])assert.throws(()=>r.prepareRenewal(asset,{...h,price},'history','2026-12-10'));
 assert.equal(r.prepareRenewal(asset,{...h,price:'0'},'history','2026-12-10').price,'0');
 assert.throws(()=>r.prepareRenewal(asset,{...h,renewed_on:'2026-12-11'},'history','2026-12-10'),/付款/);
 assert.throws(()=>r.prepareRenewal(asset,{...h,expires_on:'2019-01-01T15:59:59.000Z'},'history','2026-12-10'),/注册|购买/);
 const intent=r.renewalIntent(); const payload=r.prepareRenewal(asset,h,'history','2026-12-10');
 const first=intent.request(payload),retry=intent.request({...payload});assert.deepEqual(first,retry);assert.match(first.request_key,/^[0-9a-f-]{36}$/);
 assert.notEqual(intent.request({...payload,price:'0'}).request_key,first.request_key);
});
test('record permits equal current only when prior expiry is unknown',async()=>{
 const r=await import('../src/renewals.ts');const asset={id:1,expires_on:'2028-01-01T15:59:59.000Z'} as any;const d={...r.newRenewalDraft(asset,'2026-12-10'),expires_on:'2028-01-01T15:59:59.000Z',previous_expires_on:null};assert.equal(r.prepareRenewal(asset,d,'record','2026-12-10').expires_on,'2028-01-01T15:59:59.000Z');assert.throws(()=>r.prepareRenewal(asset,{...d,previous_expires_on:'2028-01-01T15:59:59.000Z'},'record','2026-12-10'),/前期/);
});
test('domain sorting follows current expiry field and SSL keeps effective certificate expiry',async()=>{const {assetExpirySort}=await import('../src/asset-query.ts');assert.equal(assetExpirySort('domains'),'expires_on');assert.equal(assetExpirySort('servers'),'expires_on');assert.equal(assetExpirySort('ssl-monitors'),'effective_not_after');});
test('typed history update, delete and correction paths exclude create-only intent',async()=>{
 const client=createClient();const calls:any[]=[];client.request=async(path:string,method='GET',body?:unknown):Promise<any>=>{calls.push({path,method,body});return {};};
 for(const resource of ['domains','servers'] as const){await client.updateRenewal(resource,2,9,{renewed_on:null,price:'0',notes:'更正'});assert.deepEqual(calls.at(-1),{path:`/${resource}/2/renewals/9`,method:'PATCH',body:{renewed_on:null,price:'0',notes:'更正'}});await client.deleteRenewal(resource,2,9);assert.equal(calls.at(-1).method,'DELETE');await client.correctExpiry(resource,2,{expires_on:'2028-01-01T15:59:59.000Z',expected_expires_on:null,source:'manual',notes:'核对'});assert.equal(calls.at(-1).path,`/${resource}/2/expiry-correction`);}
});
test('client marks unreadable successful responses as outcome uncertain and definitive 422 as certain', async () => {
  const client = createClient();
  const originalFetch = globalThis.fetch;
  try {
    for (const status of [200, 201, 422]) {
      globalThis.fetch = async () => new Response('{"data":', { status });
      await assert.rejects(client.request('/domains/1/renewals', 'POST', {}), (error: any) => {
        assert.equal(error.status, status);
        assert.equal(error.outcomeUncertain, status < 300);
        return true;
      });
    }
  } finally {
    globalThis.fetch = originalFetch;
  }
});
