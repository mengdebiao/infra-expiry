<script setup lang="ts">
import { computed } from 'vue';
import { api } from '../api.ts';
import { timestamp } from '../forms.ts';
import { useSystemSnapshot } from '../system-status.ts';
import Icon from './Icon.vue';
const { value, status, loading, refresh } = useSystemSnapshot(api.systemStatus, value => value);
const warnings = computed(() => status.value?.components.filter(c => c.state === 'warning') || []);
const title = computed(() => !value.value && loading.value ? '状态确认中' : !status.value ? '状态未知' : status.value.state === 'warning' ? '系统运行需要处理' : status.value.state === 'unknown' ? '部分运行状态待确认' : '未发现运行异常');
</script>
<template>
  <section class="system-status-summary" :class="{ 'has-warning': warnings.length }" aria-label="系统运行摘要" aria-live="polite">
    <div class="system-summary-content">
      <Icon :name="warnings.length ? 'alert' : status?.state === 'healthy' ? 'check' : 'clock'" :size="18" />
      <div>
        <strong>{{ title }}</strong>
        <template v-if="warnings.length"><p v-for="item in warnings" :key="item.code">{{ item.title }}：{{ item.message }}</p></template>
        <p v-else-if="status?.state === 'unknown'">{{ status.components.filter(c => c.state === 'unknown').map(c => c.title).join('、') }}尚待成功确认。</p>
        <p v-else-if="!status && !loading">无法确认当前状态；资产信息仍可查看。</p>
        <span v-else-if="status" class="system-summary-time">{{ timestamp(status.timestamp) }} 更新<span v-if="status.components.some(c => c.state === 'disabled')"> · Bark 未启用</span></span>
      </div>
    </div>
    <div class="system-summary-actions">
      <el-button link @click="refresh" :disabled="loading" aria-label="刷新系统状态"><Icon name="refresh" :size="16" /></el-button>
      <router-link to="/system-status">查看系统状态<Icon name="arrow" :size="14" /></router-link>
    </div>
  </section>
</template>
