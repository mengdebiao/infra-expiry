<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { getBusinessTimezone, instantFromLocal, localDateTime, subscribeBusinessTimezone } from '../business-time.ts';
defineOptions({ inheritAttrs: false });
withDefaults(defineProps<{ disabled?: boolean; placeholder?: string }>(), {
  disabled: undefined, placeholder: '未知可留空',
});
const value = defineModel<string | null | undefined>();
const invalid = defineModel<boolean>('invalid', { default: false });
const error = ref('');
const zone = ref(getBusinessTimezone());
const unsubscribe = subscribeBusinessTimezone(value => zone.value = value);
onBeforeUnmount(unsubscribe);
watch(value, () => { error.value = ''; invalid.value = false; });
watch(invalid, value => { if (!value) error.value = ''; });
const endOfDay = new Date(2000, 0, 1, 23, 59, 59);
const local = computed({
  get: () => value.value ? localDateTime(value.value, zone.value) : '',
  set: (text: string | null) => {
    error.value = '';
    invalid.value = false;
    if (!text) { value.value = null; return; }
    // Preserve the original instant, including fractional seconds and DST offset,
    // when opening and confirming an unchanged value.
    if (value.value && text === localDateTime(value.value, zone.value)) return;
    try { value.value = instantFromLocal(text, zone.value); }
    catch (e) { error.value = (e as Error).message; invalid.value = true; }
  },
});
</script>
<template>
  <div class="expiry-time-input">
    <el-date-picker
      v-model="local"
      v-bind="$attrs"
      type="datetime"
      format="YYYY-MM-DD HH:mm:ss"
      value-format="YYYY-MM-DD HH:mm:ss"
      :default-time="endOfDay"
      :disabled="disabled"
      :placeholder="placeholder"
      :title="`系统时区：${zone}`"
      clearable
    />
    <p v-if="error" class="field-note" role="alert">{{ error }}</p>
  </div>
</template>
<style scoped>
.expiry-time-input { width: 100%; }
.expiry-time-input :deep(.el-date-editor) { width: 100%; }
</style>
