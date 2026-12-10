import { computed, ref, watch, onBeforeUnmount } from 'vue';
import { ElMessageBox } from 'element-plus';
import { useRouter } from 'vue-router';
const dirtyOwners = new Map<symbol, string | undefined>();
export const dirty = ref(false);
export async function confirmDiscard() {
  if (!dirty.value) return true;
  try {
    const explanations = [...new Set(dirtyOwners.values())].filter(
      (message): message is string => !!message,
    );
    await ElMessageBox.confirm(
      explanations.length ? explanations.join('\n') : '尚有未保存的修改，确定离开吗？',
      '放弃修改',
      {
        confirmButtonText: '放弃修改',
        cancelButtonText: '继续编辑',
        type: 'warning',
      },
    );
    return true;
  } catch {
    return false;
  }
}
export function useDirty(
  value: () => unknown,
  active: () => boolean = () => true,
  discardMessage: () => string | undefined = () => undefined,
) {
  const owner = Symbol();
  const baseline = ref(JSON.stringify(value()));
  const changed = computed(
    () => active() && JSON.stringify(value()) !== baseline.value,
  );
  watch(
    () => ({ changed: changed.value, message: discardMessage() }),
    ({ changed: value, message }) => {
      if (value) dirtyOwners.set(owner, message);
      else dirtyOwners.delete(owner);
      dirty.value = dirtyOwners.size > 0;
    },
    { immediate: true },
  );
  onBeforeUnmount(() => {
    dirtyOwners.delete(owner);
    dirty.value = dirtyOwners.size > 0;
  });
  return {
    changed,
    markClean: () => {
      baseline.value = JSON.stringify(value());
    },
  };
}
export function readableError(error: unknown) {
  return error instanceof Error ? error.message : '操作未完成，请稍后重试';
}
export const routeNames: Record<string, string> = {
  dashboard: '概览',
  domains: '域名',
  servers: '服务器',
  'ssl-monitors': 'SSL 证书',
  groups: '资产分组',
  tools: '工具箱',
  activity: '系统日志',
  settings: '系统设置',
  'system-status': '系统状态',
};
export function useNavigation() {
  const router = useRouter();
  return (path: string) => router.push('/' + path);
}
