<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ElMessageBox } from 'element-plus';
import { api } from '../api.ts';
import { instant, assetName, expiryLabel, setDisplayTimezone } from '../forms.ts';
import ExpiryTimeInput from './ExpiryTimeInput.vue';
import { readableError, useDirty } from '../state.ts';
import type { Asset, RenewalResource, ExpiryCorrection } from '../types.ts';
const props = defineProps<{ resource: RenewalResource; asset: Asset }>();
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ saved: []; busy: [value: boolean] }>();
const draft = ref<ExpiryCorrection>({
  expires_on: '', expected_expires_on: null, source: 'manual', notes: '',
});
const saving = ref(false), error = ref('');
const ready = ref(false), expiryInvalid = ref(false);
let generation = 0;
const canAdopt = computed(() =>
  props.resource === 'domains' &&
  !!props.asset.detected_expires_on &&
  props.asset.last_check_status === 'succeeded',
);
const { changed, markClean } = useDirty(() => draft.value, () => open.value);
watch(open, (value) => {
  if (value) {
    draft.value = {
      expires_on: props.asset.expires_on || '',
      expected_expires_on: props.asset.expires_on ?? null,
      source: 'manual',
      notes: '',
    };
    error.value = '';
    expiryInvalid.value = false;
    markClean();
    loadPreferences();
  } else generation++;
}, { immediate: true });
async function loadPreferences() {
  const token = ++generation;
  ready.value = false;
  error.value = '';
  try {
    const prefs = await api.preferences();
    if (token !== generation || !open.value) return;
    setDisplayTimezone(prefs.timezone);
    ready.value = true;
  } catch (e) {
    if (token === generation && open.value) error.value = readableError(e);
  }
}
async function close() {
  if (saving.value) return;
  if (changed.value) {
    try {
      await ElMessageBox.confirm('尚有未保存的修改，确定关闭吗？', '放弃修改', {
        confirmButtonText: '放弃修改', cancelButtonText: '继续编辑',
      });
    } catch {
      return;
    }
  }
  open.value = false;
}
function adopt() {
  if (saving.value || !ready.value) return;
  draft.value.expires_on = props.asset.detected_expires_on!;
  expiryInvalid.value = false;
  draft.value.source = 'detected';
}
async function save() {
  if (saving.value || !ready.value || expiryInvalid.value) return;
  saving.value = true;
  emit('busy', true);
  error.value = '';
  try {
    const expires = instant(draft.value.expires_on);
    if (!expires) throw new Error('请填写更正后的到期日期');
    if (draft.value.notes.length > 4000) throw new Error('备注最多4000字符');
    await ElMessageBox.confirm(
      `确认将当前到期时间从 ${expiryLabel(draft.value.expected_expires_on, '未知')} 更正为 ${expiryLabel(expires)}？这不会产生付款历史。`,
      '确认日期更正',
      { confirmButtonText: '确认更正', cancelButtonText: '继续核对', type: 'warning' },
    );
    await api.correctExpiry(props.resource, props.asset.id, {
      ...draft.value, expires_on: expires,
    });
    markClean();
    open.value = false;
    emit('saved');
  } catch (e) {
    if (e !== 'cancel' && e !== 'close') error.value = readableError(e);
  } finally {
    saving.value = false;
    emit('busy', false);
  }
}
</script>
<template>
  <el-dialog
    v-model="open"
    title="核对与更正到期日期"
    width="560px"
    class="asset-dialog"
    :close-on-click-modal="false"
    :before-close="close"
    :close-on-press-escape="!saving"
  >
    <el-alert
      v-if="error"
      :title="error"
      type="error"
      :closable="false"
      show-icon
    />
    <div class="renew-current">
      <strong>
        {{assetName(asset)}}
      </strong>
      <span>
        当前：{{expiryLabel(asset.expires_on, '未知')}}
      </span>
      <span v-if="resource==='domains'">
        最近检测：{{expiryLabel(asset.detected_expires_on, '未知')}}
      </span>
    </div>
    <el-form
      label-position="top"
      :disabled="saving || !ready"
      @submit.prevent="save"
    >
      <el-form-item label="更正后的到期日期" required>
        <ExpiryTimeInput
          v-model="draft.expires_on"
          v-model:invalid="expiryInvalid"
          clearable
          @change="draft.source='manual'"
        />
      </el-form-item>
      <el-button
        v-if="canAdopt"
        :disabled="saving || !ready"
        @click="adopt"
      >
        采用最近检测日期
      </el-button>
      <p class="field-note">
        {{draft.source==='detected'?'采用检测日期':'手动更正'}}；保存只更正当前期限，不产生付款历史。
      </p>
      <el-form-item label="更正原因">
        <el-button
          v-if="draft.notes"
          text
          size="small"
          class="textarea-clear"
          :disabled="saving"
          @click="draft.notes=''"
        >
          清空
        </el-button>
        <el-input
          v-model="draft.notes"
          type="textarea"
          :rows="3"
          maxlength="4000"
          show-word-limit
          clearable
        />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button :disabled="saving" @click="close">
        取消
      </el-button>
      <el-button
        v-if="!ready"
        :disabled="saving"
        @click="loadPreferences"
      >
        重试加载偏好
      </el-button>
      <el-button
        type="primary"
        :disabled="saving || !ready || expiryInvalid"
        :loading="saving"
        @click="save"
      >
        确认日期更正
      </el-button>
    </template>
  </el-dialog>
</template>
