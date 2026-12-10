<script setup lang="ts">
import Icon from './Icon.vue';
defineProps<{
  loading?: boolean;
  error?: string;
  empty?: boolean;
  title?: string;
  description?: string;
}>();
defineEmits<{ retry: [] }>();
</script>
<template>
  <div v-if="loading" class="page-state">
    <el-skeleton :rows="5" animated />
  </div>
  <div v-else-if="error" class="page-state error-state" role="alert">
    <div class="empty-icon"><Icon name="alert" :size="28" /></div>
    <h3>暂时无法加载</h3>
    <p>{{ error }}</p>
    <el-button @click="$emit('retry')">重新加载</el-button>
  </div>
  <div v-else-if="empty" class="page-state">
    <div class="empty-icon"><Icon name="calendar" :size="28" /></div>
    <h3>{{ title || '这里还没有记录' }}</h3>
    <p>{{ description || '添加第一条记录，开始管理资产到期时间。' }}</p>
    <slot />
  </div>
</template>
