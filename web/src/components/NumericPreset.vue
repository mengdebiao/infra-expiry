<script setup lang="ts">
import { computed } from 'vue';
import { ElMessage } from 'element-plus';
const props = defineProps<{ modelValue: string | number | null; options: string[]; integer?: boolean }>();
const emit = defineEmits<{ 'update:modelValue': [value: string | null] }>();
function valid(value: string) {
  return value.length <= 40 && (props.integer ? /^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= 4096 : /^\d+(?:\.\d+)?$/.test(value) && /[1-9]/.test(value));
}
const visibleOptions = computed(() => [...new Set([...props.options, ...(props.modelValue === null ? [] : [String(props.modelValue)])])]);
function update(value: string) {
  if (value === '' || value === null || value === undefined) emit('update:modelValue', null);
  else if (valid(value)) emit('update:modelValue', value.replace(/^0+(?=\d)/, ''));
  else ElMessage.warning(props.integer ? 'CPU 核数应为 1 到 4096 之间的整数' : '配置数值请填写正数，未知可留空');
}
</script>
<template>
  <el-select
    :model-value="modelValue === null ? '' : String(modelValue)"
    @update:model-value="update"
    filterable
    allow-create
    default-first-option
    clearable
    placeholder="选择或输入数值"
    class="numeric-preset"
  >
    <el-option v-for="value in visibleOptions" :key="value" :value="value" :label="value" />
    <template #empty><span class="preset-empty">请输入有效{{ integer ? '整数（1–4096）' : '正数' }}</span></template>
  </el-select>
</template>
