<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { api } from '../api.ts';

const version = ref(''), loading = ref(true);
const releaseUrl = computed(() => /^\d+\.\d+\.\d+$/.test(version.value)
  ? `https://github.com/mengdebiao/infra-expiry/releases/tag/v${version.value}` : '');
const label = computed(() => loading.value ? '读取版本中' : !version.value ? '版本未知'
  : releaseUrl.value ? `v${version.value}` : '开发版');
onMounted(async () => {
  try { version.value = (await api.version()).version; }
  catch { /* Version availability does not block the ledger. */ }
  finally { loading.value = false; }
});
</script>
<template>
  <div class="sidebar-version">
    <a v-if="releaseUrl" :href="releaseUrl" target="_blank" rel="noopener noreferrer"
      :aria-label="`查看 ${label} 发布说明（新标签页）`" title="查看此版本发布说明">{{ label }}</a>
    <span v-else :title="version || undefined">{{ label }}</span>
  </div>
</template>
