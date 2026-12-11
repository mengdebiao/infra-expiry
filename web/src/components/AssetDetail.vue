<script setup lang="ts">
import { computed, h, ref, watch, onBeforeUnmount } from 'vue';
import { ElMessage, ElMessageBox } from 'element-plus';
import { canRecordRenewal, canCheckAsset, managementLabel, managementActions, managementActionLabels, managementConfirmations } from '../asset-management.ts';
import { api } from '../api.ts';
import {
  assetName,
  configurationSummary,
  effectiveDate,
  expiryLabel,
  remainingLabel,
  timestamp,
  expirySourceLabel,
  verificationLabel,
} from '../forms.ts';
import { readableError, confirmDiscard, dirty } from '../state.ts';
import type { Asset, AssetKind, Group, ManagementAction } from '../types.ts';
import StatusBadge from './StatusBadge.vue';
import PageState from './PageState.vue';
import RenewalHistory from './RenewalHistory.vue';
import ExpiryCorrectionDialog from './ExpiryCorrectionDialog.vue';
const props = defineProps<{ kind: AssetKind; id?: number; groups: Group[] }>();
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{
  edit: [asset: Asset];
  renew: [asset: Asset];
  changed: [];
  check: [asset: Asset];
}>();
const asset = ref<Asset | null>(null), loading = ref(false), error = ref('');
const correctionOpen = ref(false),
  historyBusy = ref(false),
  correctionBusy = ref(false),
  historyRevision = ref(0);
const managementBusy = ref(false), managementError = ref('');
const busy = computed(() => historyBusy.value || correctionBusy.value || managementBusy.value);
let request = 0;
async function manage(action: ManagementAction) {
  if (!asset.value || props.kind === 'ssl-monitors' || busy.value || dirty.value) return;
  managementBusy.value = true;
  managementError.value = '';
  try {
    const effect = action === 'retire' && !asset.value.expires_on
      ? '停止提醒，保留在当前列表。到期日未知，需要手动归档。'
      : action === 'retire' && asset.value.status === 'expired'
        ? '登记的到期日已过，将立即归档并停止提醒与检测。'
        : managementConfirmations[action];
    const message = h('div', { class: 'management-confirmation' }, [
      h('p', { class: 'management-confirmation-asset' }, assetName(asset.value)),
      h('p', effect),
      action !== 'restore' ? h('p', { class: 'management-confirm-note' }, '资料和续费记录保留，可恢复管理；服务商自动续费不受影响。') : null,
    ]);
    await ElMessageBox.confirm(message, managementActionLabels[action], {
      confirmButtonText: managementActionLabels[action],
      cancelButtonText: '取消',
      type: action === 'archive' ? 'error' : action === 'retire' ? 'warning' : 'info',
      confirmButtonType: action === 'archive' ? 'danger' : action === 'retire' ? 'warning' : 'primary',
      confirmButtonClass: action === 'restore' ? '' : 'management-confirm-' + action,
    });
    const result = await api.manage(props.kind, asset.value.id, action);
    asset.value = result;
    emit('changed');
    ElMessage.success('管理状态已更新');
  } catch (e) { if (e !== 'cancel' && e !== 'close') managementError.value = readableError(e); }
  finally { managementBusy.value = false; }
}
function moreAction(command: string) {
  if (!asset.value || busy.value || dirty.value) return;
  if (command === 'check') emit('check', asset.value);
  else if (command === 'correct') correctionOpen.value = true;
  else manage(command as ManagementAction);
}
async function refresh(reloadHistory = false) {
  if (!props.id) return;
  const token = ++request;
  try {
    const value = await api.detail(props.kind, props.id);
    if (token === request) {
      asset.value = value;
      if (reloadHistory) historyRevision.value++;
      emit('changed');
    }
  } catch (e) {
    if (token === request) error.value = readableError(e);
  }
}
defineExpose({ refresh });
async function close(done: () => void) {
  if (busy.value) return;
  if (await confirmDiscard()) {
    correctionOpen.value = false;
    done();
  }
}
async function load() {
  if (!props.id) return;
  const token = ++request;
  loading.value = true;
  error.value = '';
  managementError.value = '';
  asset.value = null;
  try {
    const result = await api.detail(props.kind, props.id);
    if (token === request) {
      asset.value = result;
    }
  } catch (e) {
    if (token === request) error.value = readableError(e);
  } finally {
    if (token === request) loading.value = false;
  }
}
watch([open, () => props.id], ([visible]) => {
  if (visible) load();
  else {
    request++;
  }
});
onBeforeUnmount(() => {
  request++;
});
</script>
<template>
  <el-drawer v-model="open" title="资产详情" size="560px" class="detail-drawer" :before-close="close"
    ><PageState :loading="loading" :error="error" @retry="load" /><template
      v-if="open && !loading && !error && asset"
      ><div class="detail-title">
        <h2>{{ assetName(asset) }}</h2>
        <StatusBadge :status="asset.status" />
        <span v-if="kind !== 'ssl-monitors'" class="management-badge" :data-status="asset.management_status">{{managementLabel(asset.management_status)}}</span>
      </div>
      <a v-if="kind !== 'ssl-monitors' && asset.effective_management_url" class="management-link" :href="asset.effective_management_url" target="_blank" rel="noopener noreferrer">打开管理平台</a>
      <el-alert v-if="managementError" :title="managementError" type="error" :closable="false" show-icon/>
      <p v-if="kind !== 'ssl-monitors' && asset.management_status !== 'active'" class="field-note">{{asset.management_status === 'archived' ? '已归档，提醒与检测已停止；资料与历史仍保留。' : '不再续费，提醒已停止；到期后自动归档。'}}</p>
      <div class="detail-expiry">
        <span>当前用于计算的到期日期</span
        ><strong>{{ expiryLabel(effectiveDate(asset)) }}</strong>
        <p>
          {{ remainingLabel(asset.remaining_days, asset.status) }}
          <span v-if="kind === 'ssl-monitors'"
            >·
            {{ asset.expiry_mode === 'manual' ? '手工填写' : '自动检测' }}</span
          >
        </p>
      </div>
      <dl class="detail-grid">
        <template v-if="kind === 'domains'"><dt>服务商</dt><dd>{{asset.provider || '—'}}</dd></template>
        <dt>分组</dt>
        <dd>
          {{ groups.find((g) => g.id === asset?.group_id)?.name || '未分组' }}
        </dd>
        <template v-if="kind === 'domains'"
          ><dt>日期来源</dt>
          <dd>{{ expirySourceLabel(asset) }}</dd>
          <dt>日期核对</dt>
          <dd>{{ verificationLabel(asset.expiry_verification) }}</dd>
          <dt>参考续费金额</dt>
          <dd>{{ asset.renewal_price == null ? '未知' : asset.renewal_price + ' ' + asset.currency }}</dd>
          <dt>域名</dt>
          <dd>{{ asset.name }}</dd>
          <dt>标签</dt>
          <dd>{{ asset.tags?.join('、') || '—' }}</dd></template
        ><template v-if="kind === 'ssl-monitors'"
          ><dt>主机</dt>
          <dd>{{ asset.host }}</dd>
          <dt>端口 / 连接方式</dt>
          <dd>
            {{ asset.port }} /
            {{ asset.protocol === 'tls' ? 'TLS' : 'SMTP STARTTLS' }}
          </dd></template
        ><template v-if="kind === 'servers'"
          ><dt>服务商 / 地区</dt>
          <dd>{{ asset.provider || '—' }} / {{ asset.region || '—' }}</dd>
          <dt>资源 ID</dt>
          <dd>{{ asset.provider_resource_id || '—' }}</dd>
          <dt>IP 地址</dt>
          <dd>{{ asset.ip || '—' }}</dd>
          <dt>配置</dt>
          <dd>{{ configurationSummary(asset.configuration) }}</dd>
          <dt>配置说明</dt>
          <dd class="preserve-lines">
            {{ asset.configuration?.notes || '—' }}
          </dd>
          <dt>购买日期</dt>
          <dd>{{ asset.purchased_on || '未知' }}</dd>
          <dt>参考续费金额</dt>
          <dd>
            {{
              asset.renewal_price === null || asset.renewal_price === undefined
                ? '未知'
                : asset.renewal_price + ' ' + asset.currency
            }}
          </dd></template
        >
        <dt>到期提醒</dt>
        <dd>
          {{ asset.reminder_enabled ? '开启' : '关闭' }} · 提前
          {{ asset.effective_remind_days }} 天{{
            asset.remind_days === null ? '（继承全局设置）' : '（单独设置）'
          }}
        </dd>
      </dl>
      <section v-if="kind !== 'servers'" class="detail-section">
        <h3>{{ kind === 'domains' ? '当前日期与检测记录' : '手工日期与检测记录' }}</h3>
        <dl class="detail-grid">
          <dt>{{ kind === 'domains' ? '注册日期' : '手工生效日期' }}</dt>
          <dd>
            {{
              kind === 'domains'
                ? asset.registered_on || '未知'
                : expiryLabel(asset.not_before, '未知')
            }}
          </dd>
          <dt>{{kind === 'domains' ? '当前到期日期' : '手工到期日期'}}</dt>
          <dd>
            {{
              kind === 'domains'
                ? expiryLabel(asset.expires_on, '未知')
                : expiryLabel(asset.not_after, '未知')
            }}
          </dd>
          <dt>检测{{ kind === 'domains' ? '注册' : '生效' }}日期</dt>
          <dd>
            {{
              kind === 'domains'
                ? asset.detected_registered_on || '未知'
                : expiryLabel(asset.detected_not_before, '未知')
            }}
          </dd>
          <dt>检测到期日期</dt>
          <dd>
            {{
              kind === 'domains'
                ? expiryLabel(asset.detected_expires_on, '未知')
                : expiryLabel(asset.detected_not_after, '未知')
            }}
          </dd>
          <dt>自动检测</dt>
          <dd>{{ asset.auto_check ? '开启' : '关闭' }}</dd>
          <dt>最近检测</dt>
          <dd>{{ timestamp(asset.last_checked_at) }}</dd>
          <dt>检测状态</dt>
          <dd>
            {{
              asset.last_check_status === 'succeeded'
                ? '成功'
                : asset.last_check_status === 'failed'
                  ? '失败'
                  : asset.last_check_status || '尚未检测'
            }}
          </dd>
        </dl>
        <el-alert
          v-if="asset.last_check_error"
          :title="asset.last_check_error"
          type="error"
          :closable="false"
          show-icon
        />
      </section>
      <RenewalHistory v-if="kind !== 'ssl-monitors'" :resource="kind" :asset="asset" :revision="historyRevision" @changed="refresh" @busy="historyBusy=$event"/>
      <ExpiryCorrectionDialog v-if="kind !== 'ssl-monitors'" v-model="correctionOpen" :resource="kind" :asset="asset" @saved="refresh" @busy="correctionBusy=$event"/>
      <section v-if="asset.notes" class="detail-section">
        <h3>备注</h3>
        <p class="preserve-lines">{{ asset.notes }}</p>
      </section>
      <p class="detail-meta">
        创建于 {{ timestamp(asset.created_at) }}<br />更新于
        {{ timestamp(asset.updated_at) }}
      </p></template
    ><template #footer
      ><div v-if="asset">
        <div class="drawer-actions">
        <el-button v-if="kind === 'ssl-monitors'" :disabled="busy" @click="emit('check', asset)">立即检测</el-button>
        <el-button v-if="kind !== 'ssl-monitors' && canRecordRenewal(asset)" :disabled="busy" @click="emit('renew', asset)">记录续费</el-button>
        <el-button v-if="kind !== 'ssl-monitors' && asset.management_status === 'active'" type="warning" plain class="management-retire-button" :disabled="busy || dirty" @click="manage('retire')">不再续费</el-button>
        <el-dropdown v-if="kind !== 'ssl-monitors'" trigger="click" @command="moreAction">
          <el-button :disabled="busy || dirty">更多操作</el-button>
          <template #dropdown><el-dropdown-menu>
            <el-dropdown-item v-if="canCheckAsset(kind, asset)" command="check">立即检测</el-dropdown-item>
            <el-dropdown-item v-if="asset.management_status !== 'archived'" command="correct">核对日期</el-dropdown-item>
            <el-dropdown-item v-for="action in managementActions(asset.management_status).filter(action => action !== 'retire')" :key="action" :command="action" class="management-menu-item" :data-action="action">
              <span class="management-menu-title">{{managementActionLabels[action]}}</span>
            </el-dropdown-item>
          </el-dropdown-menu></template>
        </el-dropdown>
        <el-button type="primary" :disabled="busy" @click="emit('edit', asset)">编辑资产</el-button>
        </div>
      </div></template
    ></el-drawer
  >
</template>
