import { date, money, validateCurrency } from './forms.ts';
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
  const valid = date(previous);
  if (!valid) throw new Error('请填写前期到期日期');
  const [year, month, day] = valid.split('-').map(Number);
  const target = year! + years;
  const last = new Date(Date.UTC(target, month!, 0)).getUTCDate();
  return `${target}-${String(month).padStart(2, '0')}-${String(Math.min(day!, last)).padStart(2, '0')}`;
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
    previous = date(draft.previous_expires_on),
    expires = date(draft.expires_on);
  if (!renewed && mode !== 'edit') throw new Error('请填写实际付款日期');
  if (renewed && renewed > today) throw new Error('实际付款日期不能晚于业务今天');
  if (!expires) throw new Error('请填写新到期日期');
  if (previous && expires <= previous)
    throw new Error('新到期日期必须晚于前期到期日期');
  if (mode === 'record' && asset.expires_on && expires < asset.expires_on)
    throw new Error('新到期日期不能早于当前日期');
  const start = asset.registered_on ?? asset.purchased_on;
  if (start && [renewed, previous, expires].some((value) => value && value < start))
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
