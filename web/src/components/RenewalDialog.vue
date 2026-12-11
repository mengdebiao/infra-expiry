<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ElMessage, ElMessageBox } from 'element-plus';
import { api, ApiError } from '../api.ts';
import { canRecordRenewal } from '../asset-management.ts';
import { assetName, expiryLabel, setDisplayTimezone } from '../forms.ts';
import {
  businessToday,
  addRenewalYears,
  newRenewalDraft,
  prepareRenewal,
  renewalIntent,
  unresolvedRenewalDiscardMessage,
} from '../renewals.ts';
import { readableError, useDirty } from '../state.ts';
import type {
  Asset,
  Renewal,
  RenewalFields,
  RenewalMode,
  RenewalResource,
  RenewalCreate,
} from '../types.ts';
import MoneyInput from './MoneyInput.vue';
import CurrencySelect from './CurrencySelect.vue';
import ExpiryTimeInput from './ExpiryTimeInput.vue';
const props = withDefaults(
  defineProps<{
    resource: RenewalResource;
    asset: Asset;
    mode?: RenewalMode;
    record?: Renewal;
  }>(),
  { mode: 'record' },
);
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ saved: []; busy: [value: boolean] }>();
const draft = ref<RenewalFields>(newRenewalDraft(props.asset, ''));
const saving = ref(false),
  error = ref(''),
  today = ref(''),
  ready = ref(false),
  uncertain = ref(false);
const previousInvalid = ref(false), expiryInvalid = ref(false);
let submitted: RenewalCreate | undefined;
let intent = renewalIntent(), generation = 0, timezone = '';
const { changed, markClean } = useDirty(
  () => ({ draft: draft.value, uncertain: uncertain.value }),
  () => open.value,
  () => uncertain.value ? unresolvedRenewalDiscardMessage : undefined,
);
const recordBlocked = computed(() => !props.record && props.mode === 'record' && !canRecordRenewal(props.asset) && !uncertain.value);
const title = computed(() =>
  props.record ? '更正续费历史' : props.mode === 'history' ? '补录续费历史' : '记录续费',
);
const note = computed(() =>
  props.record
    ? '更正历史不会改变当前到期日期。'
    : props.mode === 'history'
      ? '补录只记录历史，不改变当前到期日期。'
      : '保存后更新当前到期日期并记录本次续费。',
);
async function initialize() {
  const token = ++generation;
  error.value = '';
  ready.value = false;
  uncertain.value = false;
  previousInvalid.value = false;
  expiryInvalid.value = false;
  submitted = undefined;
  intent = renewalIntent();
  draft.value = props.record
    ? {
        renewed_on: props.record.renewed_on,
        previous_expires_on: props.record.previous_expires_on,
        expires_on: props.record.expires_on,
        price: props.record.price,
        currency: props.record.currency,
        notes: props.record.notes,
      }
    : newRenewalDraft(props.asset, '');
  markClean();
  try {
    const prefs = await api.preferences();
    if (token !== generation || !open.value) return;
    timezone = prefs.timezone;
    setDisplayTimezone(timezone);
    today.value = businessToday(timezone);
    if (!props.record) draft.value.renewed_on = today.value;
    ready.value = true;
    markClean();
  } catch (e) {
    if (token === generation) error.value = readableError(e);
  }
}
watch(open, (value) => {
  if (value) initialize();
  else generation++;
}, { immediate: true });
async function close() {
  if (saving.value) return;
  if (changed.value) {
    try {
      await ElMessageBox.confirm(
        uncertain.value
          ? unresolvedRenewalDiscardMessage
          : '尚有未保存的修改，确定关闭吗？',
        '放弃修改',
        { confirmButtonText: '放弃修改', cancelButtonText: '继续编辑', type: 'warning' },
      );
    } catch {
      return;
    }
  }
  open.value = false;
}
function years(count: number) {
  try {
    draft.value.expires_on = addRenewalYears(draft.value.previous_expires_on!, count);
    expiryInvalid.value = false;
  } catch (e) {
    error.value = readableError(e);
  }
}
async function save() {
  if (saving.value || !ready.value || recordBlocked.value || previousInvalid.value || expiryInvalid.value) return;
  saving.value = true;
  emit('busy', true);
  error.value = '';
  try {
    if (uncertain.value && submitted) {
      // Replay the original intent even if business today or current expiry changed.
      await api.renew(props.resource, props.asset.id, submitted);
    } else {
      const payload = prepareRenewal(
        props.asset,
        draft.value,
        props.record ? 'edit' : props.mode,
        businessToday(timezone),
      );
      if (props.record) {
        await api.updateRenewal(props.resource, props.asset.id, props.record.id, payload);
      } else {
        submitted = intent.request(payload);
        await api.renew(props.resource, props.asset.id, submitted);
      }
    }
    uncertain.value = false;
    markClean();
    open.value = false;
    emit('saved');
    ElMessage.success('续费记录已保存');
  } catch (e) {
    if (!props.record && submitted) {
      // A rejected retry cannot resolve the outcome of an earlier attempt.
      uncertain.value = uncertain.value || (e instanceof ApiError && e.outcomeUncertain);
    }
    error.value = readableError(e) + (uncertain.value
      ? '。登记结果尚未确认，已锁定本次内容；请重试确认，会使用原请求编号和相同内容。'
      : '');
  } finally {
    saving.value = false;
    emit('busy', false);
  }
}
</script>
<template>
  <el-dialog
    v-model="open"
    :title="title"
    width="620px"
    class="asset-dialog renewal-dialog"
    :close-on-click-modal="false"
    :before-close="close"
    :close-on-press-escape="!saving"
    destroy-on-close
  >
    <el-alert
      v-if="error"
      :title="error"
      type="error"
      :closable="false"
      show-icon
    />
    <el-alert v-if="recordBlocked" title="此资产已不再续费或已归档，请先在详情恢复管理后登记当前续费。历史补录仍可使用。" type="info" :closable="false"/>
    <div class="renew-current">
      <strong>
        {{assetName(asset)}}
      </strong>
      <span>
        当前到期：{{expiryLabel(asset.expires_on, '未知')}}
      </span>
      <a v-if="asset.effective_management_url" class="management-link" :href="asset.effective_management_url" target="_blank" rel="noopener noreferrer">{{mode === 'record' && !record ? '前往服务商续费' : '打开管理平台'}}</a>
    </div>
    <p class="field-note">
      {{note}}
    </p>
    <el-form
      label-position="top"
      :disabled="saving || !ready || uncertain || recordBlocked"
      @submit.prevent="save"
    >
      <div class="form-grid">
        <el-form-item label="实际付款日期" :required="!record">
          <el-date-picker
            v-model="draft.renewed_on"
            type="date"
            value-format="YYYY-MM-DD"
            :placeholder="record?'未知可留空':'业务今天或过去'"
            clearable
          />
          <p class="field-note">
            业务今天：{{today || '正在加载'}}
            <template v-if="record && !record.renewed_on">
              ；原记录付款日期未知，可保留为空
            </template>
          </p>
        </el-form-item>
        <el-form-item label="前期到期日期">
          <ExpiryTimeInput
            v-model="draft.previous_expires_on"
            v-model:invalid="previousInvalid"
            placeholder="未知可清空"
            clearable
          />
        </el-form-item>
        <el-form-item
          label="新到期日期"
          required
          class="span-2"
        >
          <ExpiryTimeInput
            v-model="draft.expires_on"
            v-model:invalid="expiryInvalid"
            placeholder="确认最终日期"
            clearable
          />
          <div class="renewal-shortcuts">
            <el-button
              :disabled="saving || !ready || uncertain || previousInvalid || !draft.previous_expires_on"
              @click="years(1)"
            >
              原期限 +1 年
            </el-button>
            <el-button
              :disabled="saving || !ready || uncertain || previousInvalid || !draft.previous_expires_on"
              @click="years(2)"
            >
              原期限 +2 年
            </el-button>
          </div>
        </el-form-item>
        <el-form-item label="本次实付金额">
          <MoneyInput v-model="draft.price" placeholder="未知可留空，0 表示无支出"/>
          <p class="field-note">
            参考价：{{asset.renewal_price == null?'未知':asset.renewal_price+' '+asset.currency}}，仅供参考
          </p>
        </el-form-item>
        <el-form-item label="币种" required>
          <CurrencySelect v-model="draft.currency"/>
        </el-form-item>
        <el-form-item label="备注" class="span-2">
          <el-button
            v-if="draft.notes"
            text
            size="small"
            class="textarea-clear"
            :disabled="saving || uncertain"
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
      </div>
    </el-form>
    <template #footer>
      <el-button :disabled="saving" @click="close">
        取消
      </el-button>
      <el-button
        v-if="!ready"
        :disabled="saving"
        @click="initialize"
      >
        重试加载偏好
      </el-button>
      <el-button
        type="primary"
        :disabled="!ready || saving || recordBlocked || previousInvalid || expiryInvalid"
        :loading="saving"
        @click="save"
      >
        {{uncertain?'重试确认':'保存续费'}}
      </el-button>
    </template>
  </el-dialog>
</template>
