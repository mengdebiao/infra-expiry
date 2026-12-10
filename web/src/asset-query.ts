import { managementFilter } from './asset-management.ts';
import type { AssetKind, Query } from './types.ts';
export function assetExpirySort(kind: AssetKind) {
  return kind === 'ssl-monitors'
    ? 'effective_not_after'
    : 'expires_on';
}
export function initialAssetQuery(kind: AssetKind, status = '', management: unknown = 'current'): Query {
  return {
    page: 1,
    size: 20,
    keyword: '',
    group_id: null,
    status,
    provider: '',
    ...(kind !== 'ssl-monitors' ? { management_status: managementFilter(management) } : {}),
    region: '',
    sort: assetExpirySort(kind),
    order: 'asc',
  };
}
