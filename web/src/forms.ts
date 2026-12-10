import type {
  Asset,
  AssetDraft,
  AssetKind,
  Configuration,
  Disk,
} from './types.ts';
export const statuses = [
  { value: 'expired', label: '已过期' },
  { value: 'due_today', label: '今天到期' },
  { value: 'expiring', label: '即将到期' },
  { value: 'unknown', label: '日期未知' },
  { value: 'normal', label: '正常' },
];
export function statusLabel(value: string) {
  return statuses.find((s) => s.value === value)?.label ?? '日期未知';
}
export function jobLabel(value: string) {
  return (
    (
      {
        pending: '等待执行',
        running: '执行中',
        succeeded: '已完成',
        failed: '失败',
        cancelled: '已取消',
      } as Record<string, string>
    )[value] ?? value
  );
}
export function blankDisk(): Disk {
  return { size: null, unit: 'GB', type: 'unknown' };
}
export function blankConfiguration(): Configuration {
  return {
    cpu_count: null,
    cpu_kind: 'unknown',
    memory_size: null,
    memory_unit: 'GB',
    disks: [blankDisk()],
    bandwidth_size: null,
    bandwidth_unit: 'Mbps',
    bandwidth_kind: 'unknown',
    traffic_mode: 'unknown',
    traffic_size: null,
    traffic_unit: 'GB',
    notes: '',
  };
}
export function blankAsset(kind: AssetKind): AssetDraft {
  return {
    name: '',
    host: '',
    port: 443,
    protocol: 'tls',
    alias: '',
    group_id: null,
    registered_on: null,
    expires_on: null,
    not_before: null,
    not_after: null,
    purchased_on: null,
    ...(kind === 'ssl-monitors' ? {expiry_mode: 'automatic' as const} : {}),
    tags: [],
    notes: '',
    auto_check: true,
    reminder_enabled: true,
    remind_days: null,
    provider: '',
    management_url: '',
    provider_resource_id: '',
    ip: '',
    region: '',
    configuration: blankConfiguration(),
    renewal_price: null,
    currency: 'CNY',
  };
}
export function editDraft(kind: AssetKind, asset: Asset): AssetDraft {
  const copy = JSON.parse(JSON.stringify(asset)) as Asset;
  const draft = {
    ...blankAsset(kind),
    ...copy,
  } as AssetDraft;
  if (kind === 'servers') {
    draft.configuration = {
      ...blankConfiguration(),
      ...copy.configuration,
      disks: copy.configuration?.disks?.length
        ? copy.configuration.disks
        : [blankDisk()],
    };
  }
  return draft;
}
export function decimal(value: unknown, label = '金额'): string | null {
  if (value === null || value === undefined || String(value).trim() === '')
    return null;
  const text = String(value).trim();
  if (!/^\d+(\.\d+)?$/.test(text))
    throw new Error(`${label}请填写非负十进制数`);
  return text;
}
export function money(value: unknown): string | null {
  const text = decimal(value);
  if (text === null) return null;
  if (text.length > 128 || !/^\d+(?:\.\d{1,2})?$/.test(text))
    throw new Error('金额只能填写非负数字，最多两位小数');
  return text.replace(/^0+(?=\d)/, '');
}
export function date(value: unknown): string | null {
  if (value === null || value === undefined || value === '') return null;
  const text = String(value);
  if (
    !/^\d{4}-\d{2}-\d{2}$/.test(text) ||
    Number.isNaN(new Date(`${text}T00:00:00Z`).getTime()) ||
    new Date(`${text}T00:00:00Z`).toISOString().slice(0, 10) !== text
  )
    throw new Error('请填写有效日期');
  return text;
}
const trim = (value: unknown) => String(value ?? '').trim();
export function prepareAsset(kind: AssetKind, draft: AssetDraft) {
  const common = {
    group_id: draft.group_id ?? null,
    reminder_enabled: draft.reminder_enabled,
    remind_days: draft.remind_days ?? null,
  };
  if (
    common.remind_days !== null &&
    (!Number.isInteger(common.remind_days) ||
      common.remind_days < 0 ||
      common.remind_days > 3650)
  )
    throw new Error('提前提醒天数应在 0 到 3650 之间');
  if (kind === 'domains') {
    if (!trim(draft.name)) throw new Error('请填写域名');
    return {
      ...common,
      name: trim(draft.name),
      provider: trim(draft.provider),
      management_url: managementURL(draft.management_url),
      registered_on: date(draft.registered_on),
      expires_on: date(draft.expires_on),
      renewal_price: money(draft.renewal_price),
      currency: validateCurrency(draft.currency),
      tags: draft.tags.map(trim).filter(Boolean),
      notes: trim(draft.notes),
      auto_check: draft.auto_check,
    };
  }
  if (kind === 'ssl-monitors') {
    if (!trim(draft.host)) throw new Error('请填写证书主机');
    const port = Number(draft.port);
    if (!Number.isInteger(port) || port < 1 || port > 65535)
      throw new Error('端口应在 1 到 65535 之间');
    return {
      ...common,
      host: trim(draft.host),
      port,
      protocol: draft.protocol,
      alias: trim(draft.alias),
      not_before: instant(draft.not_before),
      not_after: instant(draft.not_after),
      expiry_mode: draft.expiry_mode,
      auto_check: draft.auto_check,
    };
  }
  if (!trim(draft.name)) throw new Error('请填写服务器名称');
  const c = draft.configuration;
  const cpu =
    c.cpu_count === null || String(c.cpu_count) === ''
      ? null
      : Number(c.cpu_count);
  if (cpu !== null && (!Number.isInteger(cpu) || cpu < 1 || cpu > 4096))
    throw new Error('CPU 核数请填写 1 到 4096 之间的整数');
  if (c.disks.length > 16) throw new Error('最多可记录 16 个磁盘');
  const capacity = (value: unknown, label: string) => {
    const text = decimal(value, label);
    if (text !== null && !/[1-9]/.test(text))
      throw new Error(`${label}应大于 0，未知可留空`);
    return text;
  };
  const configuration = {
    cpu_count: cpu,
    cpu_kind: c.cpu_kind,
    memory_size: capacity(c.memory_size, '内存'),
    memory_unit: c.memory_unit,
    disks: c.disks.map((d) => ({
      size: capacity(d.size, '磁盘容量'),
      unit: d.unit,
      type: d.type,
    })),
    bandwidth_size: capacity(c.bandwidth_size, '带宽'),
    bandwidth_unit: c.bandwidth_unit,
    bandwidth_kind: c.bandwidth_kind,
    traffic_mode: c.traffic_mode,
    traffic_size:
      c.traffic_mode === 'limited' ? capacity(c.traffic_size, '流量') : null,
    traffic_unit: c.traffic_unit,
    notes: trim(c.notes),
  };
  const currency = trim(draft.currency).toUpperCase();
  if (!/^[A-Z]{3}$/.test(currency)) throw new Error('币种请填写三位大写字母');
  return {
    ...common,
    name: trim(draft.name),
    provider: trim(draft.provider),
    management_url: managementURL(draft.management_url),
    provider_resource_id: trim(draft.provider_resource_id),
    ip: trim(draft.ip),
    region: trim(draft.region),
    configuration,
    purchased_on: date(draft.purchased_on),
    expires_on: date(draft.expires_on),
    renewal_price: money(draft.renewal_price),
    currency,
    notes: trim(draft.notes),
  };
}
export function assetName(asset: Asset) {
  return asset.name || asset.alias || asset.host || '未命名';
}
export function effectiveDate(asset: Asset) {
  return asset.effective_not_after ?? asset.expires_on ?? null;
}
export function remainingLabel(days: number | null | undefined) {
  if (days === null || days === undefined) return '日期未知';
  return days < 0
    ? `已过期 ${Math.abs(days)} 天`
    : days === 0
      ? '今天到期'
      : `剩余 ${days} 天`;
}
export function timestamp(value: string | null | undefined) {
  if (!value) return '尚无记录';
  const d = new Date(value);
  return Number.isNaN(d.getTime())
    ? value
    : new Intl.DateTimeFormat('zh-CN', {
        dateStyle: 'medium',
        timeStyle: 'short',
        timeZone: displayTimezone,
      }).format(d);
}
export function configurationSummary(c?: Configuration) {
  if (!c) return '配置待补充';
  const parts: string[] = [];
  if (c.cpu_count !== null) parts.push(`${c.cpu_count} 核`);
  if (c.memory_size !== null)
    parts.push(`${c.memory_size} ${c.memory_unit} 内存`);
  c.disks?.forEach((d) => {
    if (d.size !== null)
      parts.push(
        `${d.size} ${d.unit}${d.type === 'unknown' ? ' 磁盘' : ' ' + d.type.toUpperCase()}`,
      );
  });
  if (c.bandwidth_size !== null)
    parts.push(`${c.bandwidth_size} ${c.bandwidth_unit}`);
  return parts.join(' · ') || '配置待补充';
}

let displayTimezone = 'Asia/Shanghai';
export function setDisplayTimezone(value: string) {
  try {
    new Intl.DateTimeFormat('zh-CN', { timeZone: value });
    displayTimezone = value;
  } catch {
    /* Keep the valid instance default. */
  }
}
export function instant(value: unknown): string | null {
  if (value === null || value === undefined || value === '') return null;
  const text = String(value);
  const match =
    /^(\d{4}-\d{2}-\d{2})T(\d{2}):(\d{2}):(\d{2})(\.\d{1,9})?(Z|[+-]\d{2}:\d{2})$/.exec(
      text,
    );
  if (!match) throw new Error('请填写完整日期时间');
  date(match[1]);
  if (Number(match[2]) > 23 || Number(match[3]) > 59 || Number(match[4]) > 59)
    throw new Error('请填写有效日期时间');
  const offset = match[6]!;
  if (
    offset !== 'Z' &&
    (Number(offset.slice(1, 3)) > 23 || Number(offset.slice(4, 6)) > 59)
  )
    throw new Error('请填写有效日期时间');
  if (offset === 'Z') return text;
  const result = new Date(text);
  if (Number.isNaN(result.getTime())) throw new Error('请填写有效日期时间');
  const iso = result.toISOString();
  return match[5] ? iso.replace(/\.\d{3}Z$/, match[5] + 'Z') : iso;
}
export type BarkKeyAction = 'keep' | 'replace' | 'clear';
export function prepareNotifications(
  draft: { enabled: boolean; bark_server: string; bark_device_key: string },
  action: BarkKeyAction,
) {
  const server = draft.bark_server.trim();
  try {
    const url = new URL(server);
    if (
      !['https:', 'http:'].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash
    )
      throw new Error();
  } catch {
    throw new Error('请填写有效的 Bark 服务地址');
  }
  const result: {
    enabled: boolean;
    bark_server: string;
    bark_device_key?: string;
  } = { enabled: draft.enabled, bark_server: server };
  if (action === 'replace') {
    const key = draft.bark_device_key.trim();
    if (!key) throw new Error('请填写新的设备 Key');
    result.bark_device_key = key;
  }
  if (action === 'clear') result.bark_device_key = '';
  return result;
}
export function preparePreferences(draft: {
  default_remind_days: number;
  check_interval_hours: number;
  reminder_time: string;
}) {
  if (
    !Number.isInteger(draft.default_remind_days) ||
    draft.default_remind_days < 0 ||
    draft.default_remind_days > 3650
  )
    throw new Error('提醒天数应为 0 到 3650 之间的整数');
  if (
    !Number.isInteger(draft.check_interval_hours) ||
    draft.check_interval_hours < 1 ||
    draft.check_interval_hours > 720
  )
    throw new Error('检测间隔应为 1 到 720 小时之间的整数');
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(draft.reminder_time))
    throw new Error('请填写有效的提醒时间');
  return {
    default_remind_days: draft.default_remind_days,
    check_interval_hours: draft.check_interval_hours,
    reminder_time: draft.reminder_time,
  };
}
export function preparePassword(draft: {
  current_password: string;
  new_password: string;
  confirm_password: string;
}) {
  if (!draft.current_password) throw new Error('请填写当前密码');
  if (draft.new_password.length < 12)
    throw new Error('新密码至少需要 12 个字符');
  if (draft.new_password !== draft.confirm_password)
    throw new Error('两次填写的新密码应保持一致');
  return {
    current_password: draft.current_password,
    new_password: draft.new_password,
  };
}

export function expiryLabel(
  value: string | null | undefined,
  unknown = '日期未知',
) {
  if (!value) return unknown;
  if (/^\d{4}-\d{2}-\d{2}$/.test(value)) return value;
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return new Intl.DateTimeFormat('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
    timeZone: displayTimezone,
  }).format(date);
}

export function validateCurrency(value: string) {
  const text = value.trim().toUpperCase();
  if (!/^[A-Z]{3}$/.test(text)) throw new Error('请选择三位币种');
  return text;
}
export function expirySourceLabel(asset: Asset) {
  return ({manual:'手工日期',renewal:'续费登记',detected:'检测日期'} as Record<string,string>)[asset.expiry_source ?? ''] || '来源未知';
}
export function verificationLabel(value?: string) {
  return ({unknown:'当前日期未知',pending:'等待核对',matched:'日期已核对',conflict:'日期不一致'} as Record<string,string>)[value ?? 'unknown'] || '当前日期未知';
}

// Validate navigation input before submitting; preset URL resolution belongs to the API.
export function managementURL(value: string): string {
  if (/[\u0000-\u001f\u007f-\u009f]/.test(value)) throw new Error('管理地址不能包含控制字符');
  const text = value.trim();
  if (!text) return '';
  if (new TextEncoder().encode(text).length > 2048) throw new Error('管理地址不能超过 2048 字节');
  let url: URL;
  try { url = new URL(text); } catch { throw new Error('管理地址请填写完整的 http 或 https 网址'); }
  if (!/^https?:\/\//i.test(text) || !['http:', 'https:'].includes(url.protocol) || !url.hostname || url.username || url.password || /^https?:\/\/[^/?#]*@/i.test(text) || text.includes('\\'))
    throw new Error('管理地址请填写完整的 http 或 https 网址，不能带账号密码');
  return text;
}
