<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ElMessage, ElMessageBox } from 'element-plus';
import { api } from '../api.ts';
import {
  blankAsset,
  editDraft,
  prepareAsset,
  timestamp,
  expiryLabel,
} from '../forms.ts';
import { readableError, useDirty } from '../state.ts';
import type { Asset, AssetDraft, AssetKind, Group, ProviderPreset } from '../types.ts';
import ConfigurationEditor from './ConfigurationEditor.vue';
import MoneyInput from './MoneyInput.vue';
import CurrencySelect from './CurrencySelect.vue';
import ExpiryTimeInput from './ExpiryTimeInput.vue';
import { regions } from '../presets.ts';
const props = defineProps<{
  kind: AssetKind;
  asset?: Asset;
  groups: Group[];
  defaultDays: number;
  optionsReady: boolean;
}>();
const providerOptions = ref<ProviderPreset[]>([]), providersLoading = ref(false), providersError = ref('');
let providerGeneration = 0;
const archived = computed(() => props.kind !== 'ssl-monitors' && props.asset?.management_status === 'archived');
async function loadProviders() {
  const kind = props.kind;
  if (kind === 'ssl-monitors') return;
  const token = ++providerGeneration;
  providersLoading.value = true;
  providersError.value = '';
  try {
    const presets = await api.providerPresets();
    if (token === providerGeneration) providerOptions.value = presets[kind];
  } catch (e) { if (token === providerGeneration) providersError.value = readableError(e); }
  finally { if (token === providerGeneration) providersLoading.value = false; }
}
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ saved: [] }>();
const draft = ref<AssetDraft>(blankAsset(props.kind)),
  saving = ref(false),
  error = ref(''),
  override = ref(false);
const expiryInvalid = ref(false);
const { changed, markClean } = useDirty(
  () => draft.value,
  () => open.value,
);
const title = computed(
  () =>
    `${props.asset ? '编辑' : '新增'}${props.kind === 'domains' ? '域名' : props.kind === 'servers' ? '服务器' : 'SSL 证书'}`,
);
watch(open, (value) => {
  if (value) {
    draft.value = props.asset
      ? editDraft(props.kind, props.asset)
      : blankAsset(props.kind);
    override.value = draft.value.remind_days !== null;
    error.value = '';
    expiryInvalid.value = false;
    markClean();
    loadProviders();
  } else providerGeneration++;
});
function reminderOverride(enabled: unknown) {
  draft.value.remind_days = enabled ? props.defaultDays : null;
}
async function close() {
  if (saving.value) return;
  if (changed.value) {
    try {
      await ElMessageBox.confirm('尚有未保存的修改，确定关闭吗？', '放弃修改', {
        confirmButtonText: '放弃修改',
        cancelButtonText: '继续编辑',
        type: 'warning',
      });
    } catch {
      return;
    }
  }
  open.value = false;
}
async function save() {
  if (saving.value || expiryInvalid.value) return;
  if (!props.optionsReady) {
    error.value = '分组与提醒偏好尚未加载，请重试后保存';
    return;
  }
  saving.value = true;
  error.value = '';
  try {
    await api.save(
      props.kind,
      props.asset?.id,
      prepareAsset(props.kind, draft.value),
    );
    markClean();
    open.value = false;
    emit('saved');
    ElMessage.success('资产已保存');
  } catch (e) {
    error.value = readableError(e);
  } finally {
    saving.value = false;
  }
}
</script>
<template>
  <el-dialog
    v-model="open"
    :title="title"
    width="780px"
    class="asset-dialog"
    :close-on-click-modal="false"
    :before-close="close"
    :close-on-press-escape="!saving"
    destroy-on-close
    ><el-alert
      v-if="error"
      :title="error"
      type="error"
      show-icon
      :closable="false"
    /><el-form label-position="top" :disabled="saving" @submit.prevent="save"
      ><section class="form-section">
        <h3>基本信息</h3>
        <div class="form-grid">
          <el-form-item
            v-if="kind !== 'ssl-monitors'"
            :label="kind === 'domains' ? '域名或网址' : '服务器名称'"
            class="span-2"
            required
            ><el-input
              v-model="draft.name"
              :disabled="saving || (archived && kind === 'domains')"
              :placeholder="
                kind === 'domains'
                  ? 'example.com 或 https://example.com'
                  : '例如：东京主服务器'
              "
              clearable /></el-form-item
          ><template v-if="kind === 'ssl-monitors'"
            ><el-form-item label="主机或网址" class="span-2" required
              ><el-input
                v-model="draft.host"
                placeholder="example.com 或 https://example.com"
                clearable /></el-form-item
            ><el-form-item label="端口" required
              ><el-input
                v-model="draft.port"
                placeholder="443"
                inputmode="numeric"
                clearable /></el-form-item
            ><el-form-item label="连接方式"
              ><el-select v-model="draft.protocol"
                ><el-option label="TLS / HTTPS" value="tls" /><el-option
                  label="SMTP STARTTLS"
                  value="smtp_starttls" /></el-select></el-form-item
            ><el-form-item label="显示名称"
              ><el-input
                v-model="draft.alias"
                placeholder="可留空"
                clearable /></el-form-item></template
          ><el-form-item label="分组"
            ><el-select
              v-model="draft.group_id"
              placeholder="未分组"
              clearable
              filterable
              ><el-option
                v-for="group in groups"
                :key="group.id"
                :label="group.name"
                :value="group.id" /></el-select></el-form-item
          ><el-form-item v-if="kind === 'domains'" label="标签"
            ><el-select
              v-model="draft.tags"
              multiple
              filterable
              allow-create
              default-first-option
              clearable
              placeholder="输入标签后回车" /></el-form-item
          ><template v-if="kind !== 'ssl-monitors'">
            <el-form-item label="服务商">
              <el-select v-model="draft.provider" placeholder="选择服务商，或输入后回车" filterable allow-create default-first-option clearable :loading="providersLoading">
                <el-option v-for="provider in providerOptions" :key="provider.name" :label="provider.name" :value="provider.name" />
              </el-select>
              <p class="field-note">填写实际购买和管理平台，不会自动使用检测注册商。</p>
            </el-form-item>
            <el-form-item label="自定义管理地址" class="span-2">
              <el-input v-model="draft.management_url" placeholder="https://…（可留空）" clearable />
              <p class="field-note">留空使用服务商预设入口；没有已核实的入口时不会显示跳转链接。</p>
            </el-form-item>
            <el-alert v-if="providersError" :title="'服务商预设加载失败：' + providersError" type="warning" :closable="false" class="span-2">
              <p>可输入自定义服务商和管理地址。</p><el-button @click="loadProviders">重试加载预设</el-button>
            </el-alert>
          </template>
          <template v-if="kind === 'servers'"
            ><el-form-item label="地区"
              ><el-select
                v-model="draft.region"
                placeholder="选择地区，或输入后回车"
                filterable allow-create default-first-option clearable
                ><el-option v-for="region in regions" :key="region" :label="region" :value="region" /></el-select></el-form-item
            ><el-form-item label="IP 地址"
              ><el-input
                v-model="draft.ip"
                placeholder="可留空"
                clearable /></el-form-item
            ><el-form-item label="服务商资源 ID"
              ><el-input
                v-model="draft.provider_resource_id"
                placeholder="方便在服务商控制台查找"
                clearable /></el-form-item
          ></template>
        </div>
      </section>
      <section v-if="kind === 'servers'" class="form-section">
        <h3>服务器配置 <small>选择常用数值，或输入后回车；未知可留空</small></h3>
        <ConfigurationEditor v-model="draft.configuration" :disabled="saving" />
      </section>
      <section class="form-section">
        <el-alert v-if="kind === 'domains' && asset && draft.name !== asset.name" title="更改域名会清空当前及检测日期，原续费历史仍保留。请确认新域名的日期。" type="warning" :closable="false"/>
        <el-alert v-if="archived" title="已归档资产可编辑资料与参考价。修改到期日期或域名目标前，请先在详情恢复管理。" type="info" :closable="false"/>
        <p v-if="kind === 'domains'" class="field-note">当前到期日期用于状态与提醒；检测开关独立设置，续费与日期核对可在详情进行。</p>
        <h3>{{ kind === 'ssl-monitors' ? '到期日期来源' : '当前到期日期' }}</h3>
        <template v-if="kind === 'ssl-monitors'"
          ><el-radio-group v-model="draft.expiry_mode" class="source-selector"
            ><el-radio-button value="automatic">使用检测日期</el-radio-button
            ><el-radio-button value="manual"
              >使用手工日期</el-radio-button
            ></el-radio-group
          >
          <p class="field-note">
            {{
              draft.expiry_mode === 'automatic'
                ? '台账按最新成功检测的日期计算到期状态。下方手工日期独立保留。'
                : '台账按你填写的日期计算到期状态，检测结果仍会独立记录。'
            }}
          </p>
          <div v-if="asset" class="detected-summary">
            <span
              >检测到期：<b>{{
                expiryLabel(asset.detected_not_after, '未知')
              }}</b></span
            ><span>最近检测：{{ timestamp(asset.last_checked_at) }}</span>
            <p v-if="asset.last_check_error" class="error-text">
              {{ asset.last_check_error }}
            </p>
          </div></template
        >
        <div class="form-grid">
          <el-form-item
            :label="
              kind === 'domains'
                ? '注册日期'
                : kind === 'servers'
                  ? '购买日期'
                  : '手工生效日期'
            "
            ><el-date-picker
              v-if="kind === 'domains'"
              v-model="draft.registered_on"
              type="date"
              value-format="YYYY-MM-DD"
              placeholder="未知可留空"
              clearable /><el-date-picker
              v-else-if="kind === 'servers'"
              v-model="draft.purchased_on"
              type="date"
              value-format="YYYY-MM-DD"
              placeholder="未知可留空"
              clearable /><el-date-picker
              v-else
              v-model="draft.not_before"
              type="datetime"
              value-format="YYYY-MM-DDTHH:mm:ssZ"
              placeholder="未知可留空"
              clearable /></el-form-item
          ><el-form-item
            :label="kind === 'ssl-monitors' ? '手工到期日期' : '当前到期日期'"
            ><el-date-picker
              v-if="kind === 'ssl-monitors'"
              v-model="draft.not_after"
              type="datetime"
              value-format="YYYY-MM-DDTHH:mm:ssZ"
              placeholder="未知可留空"
              clearable /><ExpiryTimeInput
              v-else
              v-model="draft.expires_on"
              v-model:invalid="expiryInvalid"
              :disabled="saving || archived"
              placeholder="未知可留空"
              clearable /></el-form-item
          ><template v-if="kind !== 'ssl-monitors'"
            ><el-form-item label="参考续费金额"
              ><MoneyInput
                v-model="draft.renewal_price"
                placeholder="未知可留空"
                /></el-form-item
            ><el-form-item label="币种"
              ><CurrencySelect v-model="draft.currency" /></el-form-item
          ></template>
        </div>
      </section>
      <section class="form-section">
        <h3>提醒与检测</h3>
        <div class="switch-field">
          <div>
            <strong>到期提醒</strong>
            <p>关闭提醒后，到期状态仍正常显示。</p>
          </div>
          <el-switch v-model="draft.reminder_enabled" />
        </div>
        <div class="switch-field">
          <div>
            <strong>单独设置提前天数</strong>
            <p>默认使用全局设置：提前 {{ defaultDays }} 天。</p>
          </div>
          <el-switch v-model="override" @change="reminderOverride" />
        </div>
        <el-form-item v-if="override" label="提前提醒天数"
          ><el-input-number
            :model-value="draft.remind_days ?? undefined"
            @update:model-value="draft.remind_days = $event ?? null"
            :min="0"
            :max="3650"
            :precision="0"
            controls-position="right"
          /><span class="unit-note">天</span></el-form-item
        >
        <div v-if="kind !== 'servers'" class="switch-field">
          <div>
            <strong>自动检测</strong>
            <p>按全局检查间隔更新检测结果。</p>
          </div>
          <el-switch v-model="draft.auto_check" />
        </div>
      </section>
      <el-form-item v-if="kind !== 'ssl-monitors'" label="备注"
        ><el-button
          v-if="draft.notes"
          text
          size="small"
          class="textarea-clear"
          @click="draft.notes = ''"
          >清空</el-button
        ><el-input
          v-model="draft.notes"
          type="textarea"
          :rows="3"
          placeholder="记录用途、续费安排或需要记住的事" /></el-form-item></el-form
    ><template #footer
      ><el-button :disabled="saving" @click="close">取消</el-button
      ><el-button
        type="primary"
        :loading="saving"
        :disabled="!optionsReady || expiryInvalid"
        @click="save"
        >保存资产</el-button
      ></template
    ></el-dialog
  >
</template>
