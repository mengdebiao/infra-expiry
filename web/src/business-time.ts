let businessTimezone = 'Asia/Shanghai';
const timezoneListeners = new Set<(zone: string) => void>();
export function getBusinessTimezone() { return businessTimezone; }
export function setBusinessTimezone(zone: string) {
  if (zone === businessTimezone) return;
  businessTimezone = zone;
  for (const listener of timezoneListeners) listener(zone);
}
export function subscribeBusinessTimezone(listener: (zone: string) => void) {
  timezoneListeners.add(listener);
  return () => timezoneListeners.delete(listener);
}

export function localDateTime(value: string, zone = businessTimezone) {
  const at = new Date(value);
  if (Number.isNaN(at.getTime())) throw new Error('请填写有效日期时间');
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
  }).formatToParts(at);
  const get = (type: string) => parts.find(part => part.type === type)!.value;
  return `${get('year')}-${get('month')}-${get('day')} ${get('hour')}:${get('minute')}:${get('second')}`;
}

// A picker supplies a wall clock in the instance's zone, not the browser's zone.
// Round-tripping rejects nonexistent local times during daylight-saving changes.
export function instantFromLocal(value: string, zone = businessTimezone) {
  if (!/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(value)) throw new Error('请填写完整日期时间');
  const nominal = new Date(value.replace(' ', 'T') + 'Z');
  if (Number.isNaN(nominal.getTime()) || nominal.toISOString().slice(0, 19).replace('T', ' ') !== value)
    throw new Error('请填写有效日期时间');
  let at = nominal.getTime();
  for (let i = 0; i < 4; i++) {
    const local = localDateTime(new Date(at).toISOString(), zone);
    if (local === value) return new Date(at).toISOString();
    const shown = new Date(local.replace(' ', 'T') + 'Z').getTime();
    at += nominal.getTime() - shown;
  }
  throw new Error('该时间在系统时区中不存在，请重新选择');
}
