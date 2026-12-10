import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue';
import type { SystemHealthState, SystemStatus } from './types.ts';

export const systemStateLabels: Record<SystemHealthState, string> = {
  healthy: '正常', warning: '需要处理', unknown: '待确认', disabled: '未启用',
};

export function useSystemSnapshot<T>(loader: () => Promise<T>, statusOf: (value: T) => SystemStatus) {
  const value = shallowRef<T | null>(null), error = ref(''), loading = ref(false);
  const now = ref(Date.now());
  let alive = true, timer: ReturnType<typeof setInterval> | undefined;
  const fresh = computed(() => {
    if (!value.value || error.value) return false;
    const status = statusOf(value.value), at = Date.parse(status.timestamp);
    return Number.isFinite(at) && now.value - at <= status.valid_for_seconds * 1000;
  });
  const status = computed(() => fresh.value && value.value ? statusOf(value.value) : null);
  async function refresh() {
    if (loading.value || !alive) return;
    loading.value = true;
    try {
      const snapshot = await loader();
      if (alive) { value.value = snapshot; error.value = ''; }
    } catch {
      if (alive) error.value = '状态暂时无法读取，请重试。';
    } finally {
      if (alive) { now.value = Date.now(); loading.value = false; }
    }
  }
  function visible() {
    now.value = Date.now();
    if (document.visibilityState === 'visible') void refresh();
  }
  onMounted(() => {
    void refresh();
    document.addEventListener('visibilitychange', visible);
    timer = setInterval(visible, 30000);
  });
  onBeforeUnmount(() => {
    alive = false;
    if (timer) clearInterval(timer);
    document.removeEventListener('visibilitychange', visible);
  });
  return { value, status, fresh, error, loading, refresh };
}
