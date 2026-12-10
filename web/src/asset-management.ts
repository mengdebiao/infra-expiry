import type { Asset, AssetKind, ManagementAction, ManagementFilter, ManagementStatus } from './types.ts';
export const managementFilters: {
  value: ManagementFilter;
  label: string;
}[] = [
  { value: 'current', label: '当前资产' },
  { value: 'active', label: '正常管理' },
  { value: 'retiring', label: '不再续费' },
  { value: 'archived', label: '已归档' },
  { value: 'all', label: '全部资产' },
];
export function managementFilter(value: unknown): ManagementFilter {
  return managementFilters.find(item => item.value === value)?.value || 'current';
}
export function managementLabel(status: ManagementStatus | undefined) {
  return managementFilters.find(item => item.value === status)?.label;
}
export function managementActions(status: ManagementStatus | undefined): ManagementAction[] {
  if (status === 'active')
    return ['retire', 'archive'];
  if (status === 'retiring')
    return ['archive', 'restore'];
  if (status === 'archived')
    return ['restore'];
  return [];
}
export const managementActionLabels: Record<ManagementAction, string> = { retire: '不再续费', archive: '立即归档', restore: '恢复管理' };
export const managementConfirmations: Record<ManagementAction, string> = {
  retire: '停止提醒，保留在当前列表；到期后自动归档。',
  archive: '立即退出当前列表，停止提醒与检测。',
  restore: '恢复管理会保留原到期日期、续费历史和提醒/检测偏好。如果日期已过期且原提醒开关开启，将按现有每日规则再次发送过期提醒。',
};
export function canRecordRenewal(asset: Asset) { return asset.management_status === 'active'; }
export function canCheckAsset(kind: AssetKind, asset: Asset) {
  return kind === 'ssl-monitors' || (kind === 'domains' && (asset.management_status === 'active' || asset.management_status === 'retiring'));
}
