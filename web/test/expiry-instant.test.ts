import test from 'node:test';
import assert from 'node:assert/strict';
import { blankAsset, prepareAsset, setDisplayTimezone, expiryLabel, remainingLabel } from '../src/forms.ts';
import { instantFromLocal, localDateTime } from '../src/business-time.ts';
import { newRenewalDraft, prepareRenewal } from '../src/renewals.ts';

test('asset creation and renewal keep the selected seconds and compare instants across offsets', () => {
  setDisplayTimezone('Asia/Shanghai');
  for (const kind of ['domains', 'servers'] as const) {
    const payload = prepareAsset(kind, { ...blankAsset(kind), name: 'deadline.example', expires_on: '2030-12-11T13:10:30+08:00' });
    assert.equal(payload.expires_on, '2030-12-11T05:10:30.000Z');
  }
  const asset = { id: 1, expires_on: '2030-12-11T05:10:30.000000000Z', currency: 'CNY' } as any;
  const draft = { ...newRenewalDraft(asset, '2026-01-01'), expires_on: '2030-12-11T06:10:31+01:00' };
  assert.equal(prepareRenewal(asset, draft, 'record', '2026-01-01').expires_on, '2030-12-11T05:10:31.000Z');
  assert.throws(() => prepareRenewal(asset, { ...draft, expires_on: '2030-12-11T06:10:29+01:00' }, 'record', '2026-01-01'), /前期|当前/);
});

test('business wall clocks use IANA offsets and reject nonexistent DST times', () => {
  for (const [zone, wall, utc] of [
    ['Asia/Shanghai', '2030-12-11 13:10:30', '2030-12-11T05:10:30.000Z'],
    ['UTC', '2030-12-11 13:10:30', '2030-12-11T13:10:30.000Z'],
    ['America/New_York', '2030-07-15 23:59:59', '2030-07-16T03:59:59.000Z'],
    ['America/New_York', '2030-12-11 23:59:59', '2030-12-12T04:59:59.000Z'],
    ['Asia/Kathmandu', '2030-12-11 13:10:30', '2030-12-11T07:25:30.000Z'],
  ]) {
    assert.equal(instantFromLocal(wall!, zone), utc);
    assert.equal(localDateTime(utc!, zone), wall);
  }
  for (const wall of ['2026-02-30 23:59:59', '2026-12-11 24:00:00', '2026-12-11 13:60:00'])
    assert.throws(() => instantFromLocal(wall, 'UTC'));
  assert.throws(() => instantFromLocal('2026-03-08 02:30:00', 'America/New_York'), /不存在/);
});

test('expiry labels show seconds and do not call an already expired asset today due', () => {
  setDisplayTimezone('Asia/Shanghai');
  assert.equal(expiryLabel('2030-12-11T05:10:30.123456789Z'), '2030-12-11 13:10:30');
  assert.equal(remainingLabel(0, 'expired'), '已过期');
  assert.equal(remainingLabel(0, 'due_today'), '今天到期');
});
