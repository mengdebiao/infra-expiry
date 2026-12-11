import { date, instant, money, validateCurrency } from './forms.ts';
import { instantFromLocal, localDateTime } from './business-time.ts';
import type { Asset, RenewalFields, RenewalCreate, RenewalMode } from './types.ts';
export function businessToday(timezone: string, now = new Date()) {
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone: timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(now);
  const get = (type: string) => parts.find((part) => part.type === type)!.value;
  return `${get('year')}-${get('month')}-${get('day')}`;
}
export function addRenewalYears(previous: string, years: number) {
  const valid = instant(previous);
  if (!valid) throw new Error('请填写前期到期日期');
  const local = localDateTime(valid);
  const [year, month, day] = local.slice(0, 10).split('-').map(Number);
  const target = year! + years;
  const last = new Date(Date.UTC(target, month!, 0)).getUTCDate();
  const result = instantFromLocal(`${target}-${String(month).padStart(2, '0')}-${String(Math.min(day!, last)).padStart(2, '0')} ${local.slice(11)}`);
  const fraction = /\.\d+(?=Z|[+-]\d{2}:\d{2}$)/.exec(valid)?.[0];
  return fraction ? result.replace(/\.\d{3}Z$/, fraction + 'Z') : result;
}
export function newRenewalDraft(asset: Asset, today: string): RenewalFields {
  return {
    renewed_on: today,
    previous_expires_on: asset.expires_on ?? null,
    expires_on: '',
    price: null,
    currency: asset.currency || 'CNY',
    notes: '',
  };
}
export function prepareRenewal(
  asset: Asset,
  draft: RenewalFields,
  mode: RenewalMode | 'edit',
  today: string,
): RenewalFields & { mode?: RenewalMode } {
  const renewed = date(draft.renewed_on),
    previous = instant(draft.previous_expires_on),
    expires = instant(draft.expires_on);
  if (!renewed && mode !== 'edit') throw new Error('请填写实际付款日期');
  if (renewed && renewed > today) throw new Error('实际付款日期不能晚于业务今天');
  if (!expires) throw new Error('请填写新到期日期');
  if (previous && compareInstants(expires, previous) <= 0)
    throw new Error('新到期日期必须晚于前期到期日期');
  if (mode === 'record' && asset.expires_on && compareInstants(expires, asset.expires_on) < 0)
    throw new Error('新到期日期不能早于当前日期');
  const start = asset.registered_on ?? asset.purchased_on;
  if (start && (renewed && renewed < start || [previous, expires].some(value => value && localDateTime(value).slice(0, 10) < start)))
    throw new Error('日期不能早于资产注册或购买日期');
  if (draft.notes.length > 4000) throw new Error('备注最多4000字符');
  return {
    renewed_on: renewed,
    previous_expires_on: previous,
    expires_on: expires,
    price: money(draft.price),
    currency: validateCurrency(draft.currency),
    notes: draft.notes,
    ...(mode === 'edit' ? {} : { mode }),
  };
}

// Fixed fractional UTC keys retain the detector's subsecond precision.
function compareInstants(a: string, b: string) {
  const key = (value: string) => {
    const normalized = instant(value)!;
    const match = /^(.*?)(?:\.(\d+))?Z$/.exec(normalized)!;
    return `${match[1]}.${(match[2] || '').padEnd(9, '0')}Z`;
  };
  const x = key(a), y = key(b);
  return x < y ? -1 : x > y ? 1 : 0;
}
export function renewalIntent() {
  let last = '', request: RenewalCreate | undefined;
  return {
    request(payload: RenewalFields & { mode?: RenewalMode }) {
      const serialized = JSON.stringify(payload);
      if (serialized !== last || !request) {
        last = serialized;
        request = {
          ...payload,
          mode: payload.mode!,
          renewed_on: payload.renewed_on!,
          request_key: crypto.randomUUID(),
        };
      }
      return { ...request };
    },
  };
}

export const unresolvedRenewalDiscardMessage =
  '上次登记结果尚未确认，离开或关闭后无法在此重试同一请求。请先重试确认，仍要放弃吗？';
