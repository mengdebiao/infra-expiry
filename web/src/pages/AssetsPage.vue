<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue';
import { ElMessage, ElMessageBox } from 'element-plus';
import { useRoute, useRouter } from 'vue-router';
import { managementFilter, managementFilters, managementLabel, canRecordRenewal, canCheckAsset } from '../asset-management.ts';
import { api } from '../api.ts';
import { assetExpirySort, initialAssetQuery } from '../asset-query.ts';
import {
  assetName,
  configurationSummary,
  effectiveDate,
  expiryLabel,
  remainingLabel,
  statuses,
  timestamp,
  expirySourceLabel,
  setDisplayTimezone,
} from '../forms.ts';
import { useNavigation, readableError, useDirty } from '../state.ts';
import type { Asset, AssetKind, Group, Query } from '../types.ts';
import Icon from '../components/Icon.vue';
import PageState from '../components/PageState.vue';
import StatusBadge from '../components/StatusBadge.vue';
import AssetForm from '../components/AssetForm.vue';
import AssetDetail from '../components/AssetDetail.vue';
import RenewalDialog from '../components/RenewalDialog.vue';
const go = useNavigation();
const route = useRoute(), router = useRouter();
const props = defineProps<{
  kind: AssetKind;
  initialStatus: string;
  initialId?: number;
}>();
const title = computed(() =>
  props.kind === 'domains'
    ? '域名'
    : props.kind === 'servers'
      ? '服务器'
      : 'SSL 证书',
);
const subtitle = computed(() =>
  props.kind === 'domains'
    ? '记录当前到期与续费，独立检测并核对日期。'
    : props.kind === 'servers'
      ? '整理服务商、配置与续费安排，让每一笔支出有记录。'
      : '持续关注证书有效期，支持 TLS 与邮件证书检测。',
);
const rows = ref<Asset[]>([]),
  groups = ref<Group[]>([]),
  total = ref(0),
  loading = ref(true),
  error = ref(''),
  selected = ref<Asset[]>([]),
  defaultDays = ref(30),
  mutating = ref(false);
const optionsLoading = ref(true),
  optionsError = ref('');
const expirySort = computed(() => assetExpirySort(props.kind));
const query = ref<Query>(initialAssetQuery(props.kind, props.initialStatus, route.query.management_status));
const formOpen = ref(false),
  editing = ref<Asset>(),
  detailOpen = ref(false),
  detailId = ref<number>();
const renewOpen = ref(false), renewAsset = ref<Asset>();
const detailRef = ref<InstanceType<typeof AssetDetail>>();
const batchOpen = ref(false),
  batchError = ref(''),
  batchFields = ref<string[]>([]),
  batch = ref({
    group_id: null as number | null,
    auto_check: true,
    reminder_enabled: true,
    remind_days: null as number | null,
  });
const { changed: batchChanged, markClean: cleanBatch } = useDirty(
    () => ({ fields: batchFields.value, ...batch.value }),
    () => batchOpen.value,
  );
let requestNumber = 0;
async function load() {
  const request = ++requestNumber;
  loading.value = true;
  error.value = '';
  selected.value = [];
  try {
    const result = await api.list(props.kind, query.value);
    if (request === requestNumber) {
      rows.value = result.list;
      total.value = result.total;
    }
  } catch (e) {
    if (request === requestNumber) error.value = readableError(e);
  } finally {
    if (request === requestNumber) loading.value = false;
  }
}
async function loadOptions() {
  optionsLoading.value = true;
  optionsError.value = '';
  try {
    const [all, prefs] = await Promise.all([api.groups(), api.preferences()]);
    groups.value = all;
    setDisplayTimezone(prefs.timezone);
    defaultDays.value = prefs.default_remind_days;
  } catch (e) {
    optionsError.value = readableError(e);
  } finally {
    optionsLoading.value = false;
  }
}
async function initialize() {
  await Promise.all([loadOptions(), load()]);
  if (props.initialId) {
    detailId.value = props.initialId;
    detailOpen.value = true;
  }
}
function syncManagementURL() {
  if (props.kind !== 'ssl-monitors' && route.query.management_status !== query.value.management_status)
    router.replace({ query: { ...route.query, management_status: query.value.management_status } });
}
function filter() {
  syncManagementURL();
  query.value.page = 1;
  load();
}
function reset() {
  query.value = initialAssetQuery(props.kind);
  syncManagementURL();
  load();
}
function sort(event: { prop?: string; order?: string | null }) {
  query.value.sort = event.prop || expirySort.value;
  query.value.order = event.order === 'descending' ? 'desc' : 'asc';
  filter();
}
function create() {
  if (optionsLoading.value || optionsError.value) {
    ElMessage.warning('请先完成分组与偏好的加载');
    return;
  }
  editing.value = undefined;
  formOpen.value = true;
}
async function edit(asset: Asset) {
  if (optionsLoading.value || optionsError.value) {
    ElMessage.warning('请先完成分组与偏好的加载');
    return;
  }
  try {
    editing.value = await api.detail(props.kind, asset.id);
    detailOpen.value = false;
    formOpen.value = true;
  } catch (e) {
    ElMessage.error(readableError(e));
  }
}
function detail(asset: Asset) {
  detailId.value = asset.id;
  detailOpen.value = true;
}
async function remove(assets: Asset[]) {
  try {
    await ElMessageBox.confirm(
      `确定删除 ${assets.length === 1 ? '“' + assetName(assets[0]!) + '”' : assets.length + ' 项资产'}吗？`,
      '删除资产',
      { confirmButtonText: '删除', cancelButtonText: '取消', type: 'warning' },
    );
  } catch {
    return;
  }
  mutating.value = true;
  try {
    if (assets.length === 1) await api.remove(props.kind, assets[0]!.id);
    else
      await api.batchDelete(
        props.kind,
        assets.map((a) => a.id),
      );
    ElMessage.success('资产已删除');
    if (rows.value.length === assets.length && Number(query.value.page) > 1)
      query.value.page = Number(query.value.page) - 1;
    await load();
  } catch (e) {
    ElMessage.error(readableError(e));
  } finally {
    mutating.value = false;
  }
}
async function check(assets: Asset[]) {
  if (props.kind === 'servers') return;
  if (assets.some(asset => !canCheckAsset(props.kind, asset))) {
    ElMessage.warning('已归档域名需先恢复管理后检测');
    return;
  }
  mutating.value = true;
  try {
    const result = await api.check(
      props.kind,
      assets.map((a) => a.id),
    );
    ElMessage.success(
      `${result.jobs.length} 项检测已加入任务队列，可在系统日志中查看结果`,
    );
  } catch (e) {
    ElMessage.error(readableError(e));
  } finally {
    mutating.value = false;
  }
}
function openRenew(asset: Asset) {
  if (!canRecordRenewal(asset)) { ElMessage.warning('请先恢复管理后登记当前续费'); return; }
  renewAsset.value = asset;
  renewOpen.value = true;
}
async function renewed() {
  await load();
  if (detailOpen.value) await detailRef.value?.refresh(true);
}
function openBatch() {
  if (optionsLoading.value || optionsError.value) {
    ElMessage.warning('请先完成分组与偏好的加载');
    return;
  }
  batchFields.value = [];
  batch.value = {
    group_id: null,
    auto_check: true,
    reminder_enabled: true,
    remind_days: null,
  };
  batchError.value = '';
  batchOpen.value = true;
  cleanBatch();
}
async function saveBatch() {
  if (mutating.value) return;
  if (props.kind === 'servers') return;
  batchError.value = '';
  if (!batchFields.value.length) {
    batchError.value = '请选择至少一个需要修改的字段';
    return;
  }
  const patch: Record<string, unknown> = {};
  batchFields.value.forEach(
    (field) => (patch[field] = batch.value[field as keyof typeof batch.value]),
  );
  mutating.value = true;
  try {
    await api.batchUpdate(
      props.kind,
      selected.value.map((a) => a.id),
      patch,
    );
    cleanBatch();
    batchOpen.value = false;
    ElMessage.success('批量修改已保存');
    load();
  } catch (e) {
    batchError.value = readableError(e);
  } finally {
    mutating.value = false;
  }
}
async function closeSmallDialog(done: () => void) {
  if (mutating.value) return;
  if (
    (batchOpen.value && batchChanged.value)
  ) {
    try {
      await ElMessageBox.confirm('确定关闭并放弃未保存的修改吗？', '关闭窗口', {
        confirmButtonText: '关闭',
        cancelButtonText: '继续编辑',
      });
    } catch {
      return;
    }
  }
  done();
}
watch(
  () => props.initialId,
  (value) => {
    if (value) {
      detailId.value = value;
      detailOpen.value = true;
    }
  },
);
onBeforeUnmount(() => requestNumber++);
watch(
  () => props.initialStatus,
  (value) => {
    query.value.status = value;
    filter();
  },
);
watch(() => route.query.management_status, value => {
  if (props.kind === 'ssl-monitors') return;
  const filter = managementFilter(value);
  if (query.value.management_status !== filter) {
    query.value.management_status = filter;
    query.value.page = 1;
    load();
  }
});
onMounted(initialize);
</script>
<template>
  <div class="page-heading">
    <div>
      <span class="eyebrow">{{
        kind === 'domains'
          ? 'DOMAIN INVENTORY'
          : kind === 'servers'
            ? 'SERVER INVENTORY'
            : 'CERTIFICATE INVENTORY'
      }}</span>
      <h1>{{ title }}台账</h1>
      <p>{{ subtitle }}</p>
    </div>
    <el-button
      type="primary"
      :disabled="optionsLoading || !!optionsError"
      @click="create"
      ><Icon name="plus" :size="17" />新增{{ title }}</el-button
    >
  </div>
  <el-alert v-if="optionsError" type="error" :closable="false" show-icon
    ><template #title>分组与提醒偏好加载失败</template>
    <p>{{ optionsError }}</p>
    <el-button size="small" @click="loadOptions">重新加载</el-button></el-alert
  >
  <section class="panel inventory-panel">
    <div class="filter-bar">
      <el-input
        v-model="query.keyword"
        placeholder="搜索名称、备注…"
        clearable
        class="search-input"
        @keyup.enter="filter"
        @clear="filter"
        ><template #prefix
          ><Icon name="search" :size="17" /></template></el-input
      ><el-select
        v-model="query.group_id"
        placeholder="全部分组"
        clearable
        filterable
        @change="filter"
        ><el-option
          v-for="group in groups"
          :key="group.id"
          :label="group.name"
          :value="group.id" /></el-select
      ><el-select
        v-model="query.status"
        placeholder="全部状态"
        clearable
        @change="filter"
        ><el-option
          v-for="status in statuses"
          :key="status.value"
          :label="status.label"
          :value="status.value" /></el-select
      ><el-select v-if="kind !== 'ssl-monitors'" v-model="query.management_status" aria-label="管理状态" @change="filter">
        <el-option v-for="status in managementFilters" :key="status.value" :label="status.label" :value="status.value"/>
      </el-select>
      <el-input v-if="kind !== 'ssl-monitors'" v-model="query.provider" placeholder="服务商" clearable @keyup.enter="filter" @clear="filter"/>
      <template v-if="kind === 'servers'"
        ><el-input
          v-model="query.region"
          placeholder="地区"
          clearable
          @keyup.enter="filter"
          @clear="filter" /></template
      ><el-button type="primary" @click="filter">查询</el-button
      ><el-button @click="reset">重置</el-button>
    </div>
    <div class="inventory-meta">
      <span
        >共 <strong>{{ total }}</strong> 项{{ title }}</span
      >
      <div class="meta-actions">
        <span v-if="selected.length" class="selection-label"
          >已选 {{ selected.length }} 项</span
        ><template v-if="selected.length"
          ><el-button
            v-if="kind !== 'servers'"
            size="small"
            :disabled="mutating || selected.some(asset => !canCheckAsset(kind, asset))"
            @click="check(selected)"
            >批量检测</el-button
          ><el-button v-if="kind !== 'servers'" size="small" @click="openBatch"
            >批量修改</el-button
          ><el-button
            size="small"
            type="danger"
            plain
            :disabled="mutating"
            @click="remove(selected)"
            >删除</el-button
          ></template
        ><button class="icon-button" aria-label="刷新列表" @click="load">
          <Icon name="refresh" :size="17" />
        </button>
      </div>
    </div>
    <PageState
      v-if="loading || error || !rows.length"
      :loading="loading"
      :error="error"
      :empty="!loading && !error && !rows.length"
      :title="
        query.keyword || query.status || query.group_id || query.provider || (kind !== 'ssl-monitors' && query.management_status !== 'current')
          ? '没有符合条件的资产'
          : '开始整理你的' + title
      "
      :description="
        query.keyword || query.status || query.group_id || query.provider || (kind !== 'ssl-monitors' && query.management_status !== 'current')
          ? '调整筛选条件，或清除筛选查看全部资产。'
          : '新增第一项资产，记录用途与到期日期。'
      "
      @retry="load"
      ><el-button type="primary" @click="create"
        >新增{{ title }}</el-button
      ></PageState
    ><template v-else
      ><el-table
        class="desktop-table"
        :data="rows"
        row-key="id"
        @selection-change="selected = $event"
        @sort-change="sort"
        ><el-table-column type="selection" width="48" /><el-table-column
          :label="kind === 'ssl-monitors' ? '证书主机' : '名称'"
          :prop="kind === 'ssl-monitors' ? 'host' : 'name'"
          min-width="220"
          sortable="custom"
          ><template #default="{ row }"
            ><button class="table-name" @click="detail(row)">
              {{ assetName(row) }}</button
            ><small class="table-subline">{{
              kind === 'ssl-monitors'
                ? row.host + ':' + row.port
                : kind === 'servers'
                  ? row.provider || '服务商待补充'
                  : row.tags?.join(' · ') || '域名'
            }}</small
            ><small v-if="kind === 'servers'" class="table-subline">{{
              configurationSummary(row.configuration)
            }}</small></template
          ></el-table-column
        ><el-table-column label="分组" width="126"
          ><template #default="{ row }"
            ><span class="group-tag">{{
              groups.find((g) => g.id === row.group_id)?.name || '未分组'
            }}</span></template
          ></el-table-column
        ><el-table-column
          label="到期日期"
          :prop="expirySort"
          min-width="160"
          sortable="custom"
          ><template #default="{ row }"
            ><span class="date-text">{{
              expiryLabel(effectiveDate(row), '—')
            }}</span
            ><small class="table-subline">{{
              remainingLabel(row.remaining_days, row.status)
            }}</small></template
          ></el-table-column
        ><el-table-column label="状态" min-width="128"
          ><template #default="{ row }"
            ><div class="asset-statuses"><StatusBadge :status="row.status" /><span v-if="kind !== 'ssl-monitors'" class="management-badge" :data-status="row.management_status">{{managementLabel(row.management_status)}}</span></div></template></el-table-column
        ><el-table-column label="提醒 / 来源" min-width="162"
          ><template #default="{ row }"
            ><span class="small-text">{{
              kind !== 'ssl-monitors' && row.management_status !== 'active'
                ? '提醒已暂停'
                : row.reminder_enabled
                ? '提前 ' + row.effective_remind_days + ' 天'
                : '提醒已关闭'
            }}</span
            ><small class="table-subline"
              >{{
                kind !== 'ssl-monitors'
                  ? (kind === 'domains' ? expirySourceLabel(row) : '当前期限')
                  : row.expiry_mode === 'manual'
                    ? '手工日期'
                    : '检测日期'
              }}{{ row.remind_days === null ? ' · 全局偏好' : '' }}</small
            ><small
              v-if="row.last_check_error"
              class="error-text table-subline"
              :title="row.last_check_error"
              >最近检测失败</small
            ></template
          ></el-table-column
        ><el-table-column label="操作" fixed="right" width="192"
          ><template #default="{ row }"
            ><div class="row-actions">
              <el-button link type="primary" @click="edit(row)">编辑</el-button
              ><el-button
                v-if="kind !== 'ssl-monitors' && canRecordRenewal(row)"
                link
                type="primary"
                :disabled="mutating"
                @click="openRenew(row)"
                >续费</el-button
              ><el-button
                v-if="canCheckAsset(kind, row)"
                link
                type="primary"
                :disabled="mutating"
                @click="check([row])"
                >检测</el-button
              ><el-button
                link
                type="danger"
                :disabled="mutating"
                @click="remove([row])"
                >删除</el-button
              >
            </div></template
          ></el-table-column
        ></el-table
      >
      <div class="mobile-assets">
        <div class="mobile-sort">
          <span>排序</span
          ><el-select
            :model-value="query.sort + ':' + query.order"
            size="small"
            @change="
              query.sort = String($event).split(':')[0];
              query.order = String($event).split(':')[1];
              filter();
            "
            ><el-option
              :value="expirySort + ':asc'"
              label="到期日期 · 从近到远" /><el-option
              :value="(kind === 'ssl-monitors' ? 'host' : 'name') + ':asc'"
              label="名称 · A 到 Z" /><el-option
              value="created_at:desc"
              label="创建时间 · 最新优先"
          /></el-select>
        </div>
        <article v-for="row in rows" :key="row.id" class="mobile-asset-card">
          <div class="mobile-card-top">
            <el-checkbox
              :model-value="selected.some((a) => a.id === row.id)"
              @change="
                $event
                  ? selected.push(row)
                  : (selected = selected.filter((a) => a.id !== row.id))
              "
              :aria-label="'选择 ' + assetName(row)"
            /><button class="table-name" @click="detail(row)">
              {{ assetName(row) }}</button
            ><StatusBadge :status="row.status" />
          </div>
          <div class="mobile-card-body">
            <span v-if="kind !== 'ssl-monitors'" class="management-badge" :data-status="row.management_status">{{managementLabel(row.management_status)}}</span>
            <span>{{ expiryLabel(effectiveDate(row)) }}</span
            ><strong>{{ remainingLabel(row.remaining_days, row.status) }}</strong
            ><small v-if="kind === 'servers'">{{
              configurationSummary(row.configuration)
            }}</small
            ><small
              >{{ groups.find((g) => g.id === row.group_id)?.name || '未分组' }}
              ·
              {{
                kind !== 'ssl-monitors' && row.management_status !== 'active'
                  ? '提醒已暂停'
                  : row.reminder_enabled
                  ? '提前 ' + row.effective_remind_days + ' 天提醒'
                  : '提醒关闭'
              }}
              ·
              {{
                kind !== 'ssl-monitors' ? (kind === 'domains' ? expirySourceLabel(row) : '当前期限') : row.expiry_mode === 'manual' ? '手工日期' : '检测日期'
              }}</small
            ><small v-if="row.last_check_error" class="error-text"
              >检测失败：{{ row.last_check_error }}</small
            >
          </div>
          <div class="mobile-card-actions">
            <el-button link @click="detail(row)">详情</el-button
            ><el-button link type="primary" @click="edit(row)">编辑</el-button
            ><el-button
              v-if="kind !== 'ssl-monitors' && canRecordRenewal(row)"
              link
              type="primary"
              :disabled="mutating"
              @click="openRenew(row)"
              >续费</el-button
            ><el-button v-if="canCheckAsset(kind, row)" link type="primary" :disabled="mutating" @click="check([row])"
              >检测</el-button
            ><el-button link type="danger" @click="remove([row])"
              >删除</el-button
            >
          </div>
        </article>
      </div>
      <div class="pagination">
        <el-pagination
          v-model:current-page="query.page"
          v-model:page-size="query.size"
          :page-sizes="[20, 50, 100]"
          :total="total"
          layout="total, sizes, prev, pager, next"
          @current-change="load"
          @size-change="filter"
        /></div
    ></template>
  </section>
  <p v-if="kind !== 'servers'" class="page-note">
    <Icon
      name="clock"
      :size="15"
    />检测会加入任务队列，成功后更新检测日期。<button
      class="text-link"
      @click="go('activity?tab=jobs')"
    >
      查看系统日志
    </button>
  </p>
  <AssetForm
    v-model="formOpen"
    :kind="kind"
    :asset="editing"
    :groups="groups"
    :default-days="defaultDays"
    :options-ready="!optionsLoading && !optionsError"
    @saved="load"
  /><AssetDetail
    ref="detailRef"
    @changed="load"
    v-model="detailOpen"
    :kind="kind"
    :id="detailId"
    :groups="groups"
    @edit="edit"
    @check="check([$event])"
    @renew="openRenew"
  /><RenewalDialog v-if="kind !== 'ssl-monitors' && renewAsset" v-model="renewOpen" :resource="kind" :asset="renewAsset" @saved="renewed" @busy="mutating=$event"
  /><el-dialog
    v-model="batchOpen"
    title="批量修改资产"
    width="540px"
    :close-on-click-modal="false"
    :before-close="closeSmallDialog"
    :close-on-press-escape="!mutating"
    ><el-alert
      v-if="batchError"
      :title="batchError"
      type="error"
      :closable="false"
    />
    <p class="field-note">已选 {{ selected.length }} 项。仅修改勾选的字段。</p>
    <el-form :disabled="mutating"
      ><el-checkbox-group v-model="batchFields" class="batch-fields"
        ><div>
          <el-checkbox value="group_id">修改分组</el-checkbox
          ><el-select
            v-if="batchFields.includes('group_id')"
            v-model="batch.group_id"
            placeholder="未分组（清除关联）"
            clearable
            ><el-option
              v-for="group in groups"
              :key="group.id"
              :label="group.name"
              :value="group.id"
          /></el-select>
        </div>
        <div>
          <el-checkbox value="auto_check">修改自动检测</el-checkbox
          ><el-switch
            v-if="batchFields.includes('auto_check')"
            v-model="batch.auto_check"
            active-text="开启"
            inactive-text="关闭"
          />
        </div>
        <div>
          <el-checkbox value="reminder_enabled">修改到期提醒</el-checkbox
          ><el-switch
            v-if="batchFields.includes('reminder_enabled')"
            v-model="batch.reminder_enabled"
            active-text="开启"
            inactive-text="关闭"
          />
        </div>
        <div>
          <el-checkbox value="remind_days">修改提前提醒天数</el-checkbox>
          <div v-if="batchFields.includes('remind_days')" class="batch-days">
            <el-input-number
              :model-value="batch.remind_days ?? undefined"
              @update:model-value="batch.remind_days = $event ?? null"
              :min="0"
              :max="3650"
              :precision="0"
              placeholder="留空继承全局"
            /><el-button text @click="batch.remind_days = null"
              >继承全局 {{ defaultDays }} 天</el-button
            >
          </div>
        </div></el-checkbox-group
      ></el-form
    ><template #footer
      ><el-button @click="closeSmallDialog(() => (batchOpen = false))"
        >取消</el-button
      ><el-button type="primary" :loading="mutating" @click="saveBatch"
        >保存批量修改</el-button
      ></template
    ></el-dialog
  >
</template>
