<script setup lang="ts">
const model = defineModel<string | null>({ required: true });
withDefaults(defineProps<{ placeholder?: string }>(), { placeholder: '例如 29.90' });
function update(value: string) {
  // Reject the whole invalid edit. Removing letters or extra decimal places
  // could silently turn a pasted amount into a different amount.
  if (value.length > 128 || !/^\d*(?:\.\d{0,2})?$/.test(value)) return;
  model.value = value === '' ? null : value.startsWith('.') ? '0' + value : value;
}
function normalize() {
  if (model.value === null) return;
  model.value = model.value.replace(/^0+(?=\d)/, '').replace(/\.$/, '');
}
</script>
<template>
  <el-input
    :model-value="model ?? ''"
    @update:model-value="update"
    @blur="normalize"
    :placeholder="placeholder"
    inputmode="decimal"
    clearable
  />
</template>
