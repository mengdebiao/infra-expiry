<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue';
import { ElMessage, ElMessageBox } from 'element-plus';
import { api } from '../api.ts';
import { useNavigation, readableError } from '../state.ts';
import { jobLabel, timestamp } from '../forms.ts';
import type { Delivery, Event, Job, Query } from '../types.ts';
import Icon from '../components/Icon.vue';
import PageState from '../components/PageState.vue';
import StatusBadge from '../components/StatusBadge.vue';
const go = useNavigation();
const props = defineProps<{ initialTab: string }>();
const tab = ref(
    ['jobs', 'events', 'deliveries'].includes(props.initialTab)
      ? props.initialTab
      : 'jobs',
  ),
  rows = ref<(Job | Event | Delivery)[]>([]),
  loading = ref(true),
  error = ref(''),
  total = ref(0),
  busy = ref(false),
  notificationConfigured = ref<boolean | null>(null),
  detailOpen = ref(false),
  detail = ref<Job>();
const query = ref<Query>({
  page: 1,
  size: 20,
  state: '',
  kind: '',
  category: '',
  outcome: '',
});
const resource = computed(() =>
  tab.value === 'deliveries' ? 'notifications/deliveries' : tab.value,
);
const jobs = computed(() => rows.value as Job[]),
  events = computed(() => rows.value as Event[]),
  deliveries = computed(() => rows.value as Delivery[]);
const eventSource = (event: Event) => event.source === 'system'
  ? '系统任务 / 本机维护'
  : event.client_ip || '未记录';
const kindLabel = (kind: string) =>
  (
    ({
      'domain.check': '域名检测',
      'ssl.check': '证书检测',
      'notification.test': '通知测试',
      'notification.reminder': '到期提醒',
    }) as Record<string, string>
  )[kind] || kind;
let requestId = 0,
  timer: ReturnType<typeof setInterval> | undefined;
async function load(background = false) {
  const id = ++requestId;
  if (!background) loading.value = true;
  error.value = '';
  try {
    const filters: Query = { page: query.value.page, size: query.value.size };
    if (tab.value === 'jobs') {
      filters.state = query.value.state;
      filters.kind = query.value.kind;
    } else if (tab.value === 'events') {
      filters.category = query.value.category;
      filters.outcome = query.value.outcome;
    } else filters.state = query.value.state;
    const result = await api.list<Job | Event | Delivery>(
      resource.value,
      filters,
    );
    if (id === requestId) {
      rows.value = result.list;
      total.value = result.total;
      if (tab.value === 'jobs' && detailOpen.value && detail.value) {
        const latest = (result.list as Job[]).find(
          (job) => job.id === detail.value?.id,
        );
        if (latest) detail.value = latest;
      }
    }
  } catch (e) {
    if (id === requestId) error.value = readableError(e);
  } finally {
    if (id === requestId) loading.value = false;
  }
}
function filter() {
  query.value.page = 1;
  load();
}
watch(tab, () => {
  query.value = {
    page: 1,
    size: 20,
    state: '',
    kind: '',
    category: '',
    outcome: '',
  };
  rows.value = [];
  load();
});
watch(
  () => props.initialTab,
  (value) => {
    if (['jobs', 'events', 'deliveries'].includes(value)) tab.value = value;
  },
);
async function showJob(job: Job) {
  try {
    detail.value = await api.job(job.id);
    detailOpen.value = true;
  } catch (e) {
    ElMessage.error(readableError(e));
  }
}
async function cancel(job: Job) {
  try {
    await ElMessageBox.confirm('确定取消此任务吗？', '取消任务', {
      confirmButtonText: '取消任务',
      cancelButtonText: '继续执行',
    });
  } catch {
    return;
  }
  busy.value = true;
  try {
    await api.cancelJob(job.id);
    ElMessage.success('已提交取消');
    load();
    if (detailOpen.value && detail.value?.id === job.id)
      detail.value = await api.job(job.id);
  } catch (e) {
    ElMessage.error(readableError(e));
  } finally {
    busy.value = false;
  }
}
async function retry(delivery: Delivery) {
  if (delivery.state !== 'failed') return;
  busy.value = true;
  try {
    await api.retryDelivery(delivery.id);
    ElMessage.success('已加入通知重试队列');
    load();
  } catch (e) {
    ElMessage.error(readableError(e));
  } finally {
    busy.value = false;
  }
}
onMounted(async () => {
  load();
  try {
    notificationConfigured.value = (
      await api.notifications()
    ).bark_key_configured;
  } catch {
    /*main list keeps explicit errors*/
  }
  timer = setInterval(() => {
    if (
      document.visibilityState === 'visible' &&
      tab.value !== 'events' &&
      !loading.value &&
      !error.value &&
      rows.value.some(
        (j) => 'state' in j && (j.state === 'pending' || j.state === 'running'),
      )
    )
      load(true);
  }, 7000);
});
onBeforeUnmount(() => {
  requestId++;
  if (timer) clearInterval(timer);
});
</script>
<template>
  <div class="page-heading">
    <div>
      <span class="eyebrow">SYSTEM LOGS</span>
      <h1>系统日志</h1>
      <p>检测进度、操作记录与通知结果，发生了什么都可追踪。</p>
    </div>
    <el-button :loading="loading" @click="load()"
      ><Icon name="refresh" :size="16" />刷新</el-button
    >
  </div>
  <section class="panel activity-panel">
    <el-tabs v-model="tab"
      ><el-tab-pane label="检测与任务" name="jobs" /><el-tab-pane
        label="操作事件"
        name="events" /><el-tab-pane label="通知记录" name="deliveries"
    /></el-tabs>
    <div
      v-if="tab === 'deliveries' && notificationConfigured === false"
      class="notification-unconfigured"
    >
      <Icon name="mail" :size="24" />
      <div>
        <strong>Bark 尚未配置</strong>
        <p>配置通知设备后，才能接收到期提醒与测试通知。</p>
      </div>
      <el-button @click="go('settings')">前往系统设置</el-button>
    </div>
    <div class="filter-bar activity-filters">
      <template v-if="tab === 'jobs'"
        ><el-select
          v-model="query.state"
          placeholder="全部任务状态"
          clearable
          @change="filter"
          ><el-option
            v-for="state in [
              'pending',
              'running',
              'succeeded',
              'failed',
              'cancelled',
            ]"
            :key="state"
            :value="state"
            :label="jobLabel(state)" /></el-select
        ><el-select
          v-model="query.kind"
          placeholder="全部任务类型"
          clearable
          @change="filter"
          ><el-option
            v-for="kind in [
              'domain.check',
              'ssl.check',
              'notification.test',
              'notification.reminder',
            ]"
            :key="kind"
            :value="kind"
            :label="kindLabel(kind)" /></el-select></template
      ><template v-else-if="tab === 'events'"
        ><el-input
          v-model="query.category"
          placeholder="事件类别"
          clearable
          @keyup.enter="filter"
          @clear="filter" /><el-select
          v-model="query.outcome"
          placeholder="全部结果"
          clearable
          @change="filter"
          ><el-option value="succeeded" label="成功" /><el-option
            value="failed"
            label="失败" /></el-select></template
      ><el-select
        v-else
        v-model="query.state"
        placeholder="全部通知状态"
        clearable
        @change="filter"
        ><el-option value="pending" label="等待发送" /><el-option
          value="succeeded"
          label="发送成功" /><el-option
          value="failed"
          label="发送失败" /></el-select
      ><el-button type="primary" @click="filter">查询</el-button
      ><span class="filter-count">{{ total }} 条记录</span>
    </div>
    <PageState
      v-if="loading || error || !rows.length"
      :loading="loading"
      :error="error"
      :empty="!loading && !error && !rows.length"
      :title="
        tab === 'jobs'
          ? '暂无检测任务'
          : tab === 'events'
            ? '暂无操作事件'
            : '暂无通知记录'
      "
      :description="
        tab === 'jobs'
          ? '在资产台账点击检测后，任务进度会出现在这里。'
          : tab === 'events'
            ? '资产新增、修改与续费等操作会保留记录。'
            : '配置 Bark 并测试后，可在这里查看真实发送结果。'
      "
      @retry="load()"
    /><template v-else
      ><el-table
        v-if="tab === 'jobs'"
        class="desktop-table"
        :data="jobs"
        row-key="id"
        ><el-table-column label="任务" min-width="200"
          ><template #default="{ row }"
            ><button class="table-name" @click="showJob(row)">
              {{ kindLabel(row.kind) }}</button
            ><small class="table-subline"
              >任务 #{{ row.id
              }}{{
                row.resource_id ? ' · 资产 #' + row.resource_id : ''
              }}</small
            ></template
          ></el-table-column
        ><el-table-column label="状态" min-width="130"
          ><template #default="{ row }"
            ><StatusBadge :status="row.state" job /></template></el-table-column
        ><el-table-column
          label="执行次数"
          prop="attempt"
          width="100"
        /><el-table-column label="创建时间" width="210"
          ><template #default="{ row }">{{
            timestamp(row.created_at)
          }}</template></el-table-column
        ><el-table-column label="错误" min-width="180"
          ><template #default="{ row }"
            ><span :class="{ 'error-text': row.error_code }">{{
              row.error_code || '—'
            }}</span></template
          ></el-table-column
        ><el-table-column label="操作" width="140" fixed="right"
          ><template #default="{ row }"
            ><el-button link type="primary" @click="showJob(row)"
              >详情</el-button
            ><el-button
              v-if="row.state === 'pending' || row.state === 'running'"
              link
              type="danger"
              :disabled="busy"
              @click="cancel(row)"
              >取消</el-button
            ></template
          ></el-table-column
        ></el-table
      ><el-table
        v-else-if="tab === 'events'"
        class="desktop-table"
        :data="events"
        row-key="id"
        ><el-table-column label="事件" min-width="340"
          ><template #default="{ row }"
            ><span>{{ row.message }}</span
            ><small class="table-subline"
              >{{ row.category }} · {{ row.action }}</small
            ></template
          ></el-table-column
        ><el-table-column label="结果" min-width="110"
          ><template #default="{ row }"
            ><StatusBadge :status="row.outcome" job :label="row.outcome === 'succeeded' ? '成功' : undefined" /></template
          ></el-table-column
        ><el-table-column label="来源 IP" min-width="220"
          ><template #default="{ row }"><span class="event-source">{{ eventSource(row) }}</span></template
          ></el-table-column
        ><el-table-column label="发生时间" min-width="210"
          ><template #default="{ row }">{{
            timestamp(row.created_at)
          }}</template></el-table-column
        ></el-table
      ><el-table v-else class="desktop-table" :data="deliveries" row-key="id"
        ><el-table-column label="通知" min-width="160"
          ><template #default="{ row }"
            >通知 #{{ row.id
            }}<small class="table-subline">{{
              row.job_id ? '任务 #' + row.job_id : ''
            }}</small></template
          ></el-table-column
        ><el-table-column label="状态" min-width="130"
          ><template #default="{ row }"
            ><StatusBadge :status="row.state" job /></template></el-table-column
        ><el-table-column
          label="尝试次数"
          prop="attempt"
          width="100"
        /><el-table-column label="创建 / 发送时间" width="210"
          ><template #default="{ row }"
            >{{ timestamp(row.created_at)
            }}<small v-if="row.sent_at" class="table-subline"
              >发送于 {{ timestamp(row.sent_at) }}</small
            ></template
          ></el-table-column
        ><el-table-column label="错误原因" min-width="180"
          ><template #default="{ row }"
            ><span :class="{ 'error-text': row.error_code }">{{
              row.error_code || '—'
            }}</span></template
          ></el-table-column
        ><el-table-column label="操作" width="110" fixed="right"
          ><template #default="{ row }"
            ><el-button
              v-if="row.state === 'failed'"
              link
              type="primary"
              :disabled="busy"
              @click="retry(row)"
              >重新发送</el-button
            ><span v-else class="muted">—</span></template
          ></el-table-column
        ></el-table
      >
      <div class="mobile-assets">
        <template v-if="tab === 'jobs'"
          ><article v-for="job in jobs" :key="job.id" class="mobile-asset-card">
            <div class="mobile-card-top">
              <button class="table-name" @click="showJob(job)">
                {{ kindLabel(job.kind) }} #{{ job.id }}</button
              ><StatusBadge :status="job.state" job />
            </div>
            <div class="mobile-card-body">
              <small
                >{{ timestamp(job.created_at) }} · 执行
                {{ job.attempt }} 次</small
              ><small v-if="job.error_code" class="error-text">{{
                job.error_code
              }}</small>
            </div>
            <div class="mobile-card-actions">
              <el-button link type="primary" @click="showJob(job)"
                >详情</el-button
              ><el-button
                v-if="job.state === 'pending' || job.state === 'running'"
                link
                type="danger"
                :disabled="busy"
                @click="cancel(job)"
                >取消任务</el-button
              >
            </div>
          </article></template
        ><template v-else-if="tab === 'events'"
          ><article
            v-for="event in events"
            :key="event.id"
            class="mobile-asset-card"
          >
            <p class="mobile-group-note">{{ event.message }}</p>
            <div class="mobile-card-body">
              <StatusBadge :status="event.outcome" job :label="event.outcome === 'succeeded' ? '成功' : undefined" />
              <small>{{ event.category }} · {{ event.action }}</small>
              <small class="event-source">来源 IP：{{ eventSource(event) }}</small>
              <small>{{ timestamp(event.created_at) }}</small>
            </div>
          </article></template
        ><template v-else
          ><article
            v-for="delivery in deliveries"
            :key="delivery.id"
            class="mobile-asset-card"
          >
            <div class="mobile-card-top">
              <strong>通知 #{{ delivery.id }}</strong
              ><StatusBadge :status="delivery.state" job />
            </div>
            <div class="mobile-card-body">
              <small
                >{{ timestamp(delivery.created_at) }} · 尝试
                {{ delivery.attempt }} 次</small
              ><small v-if="delivery.error_code" class="error-text">{{
                delivery.error_code
              }}</small>
            </div>
            <div v-if="delivery.state === 'failed'" class="mobile-card-actions">
              <el-button
                link
                type="primary"
                :disabled="busy"
                @click="retry(delivery)"
                >重新发送</el-button
              >
            </div>
          </article></template
        >
      </div>
      <div class="pagination">
        <el-pagination
          v-model:current-page="query.page"
          v-model:page-size="query.size"
          :page-sizes="[20, 50, 100]"
          :total="total"
          layout="total, sizes, prev, pager, next"
          @current-change="load()"
          @size-change="filter"
        /></div
    ></template>
  </section>
  <p class="page-note">
    <Icon name="clock" :size="15" />{{
      tab === 'events'
        ? '操作事件保留 30 天。'
        : tab === 'jobs'
          ? '等待执行和执行中的任务会自动刷新；失败会保留错误记录。'
          : '通知以服务端实际发送结果为准，成功通知不能重复发送。'
    }}
  </p>
  <el-dialog v-model="detailOpen" title="任务详情" width="540px"
    ><template v-if="detail"
      ><div class="detail-title">
        <h2>{{ kindLabel(detail.kind) }} #{{ detail.id }}</h2>
        <StatusBadge :status="detail.state" job />
      </div>
      <dl class="detail-grid">
        <dt>关联资产</dt>
        <dd>
          {{ detail.resource_id ? '#' + detail.resource_id : '实例任务' }}
        </dd>
        <dt>尝试次数</dt>
        <dd>{{ detail.attempt }}</dd>
        <dt>计划执行</dt>
        <dd>{{ timestamp(detail.available_at) }}</dd>
        <dt>创建时间</dt>
        <dd>{{ timestamp(detail.created_at) }}</dd>
        <dt>更新时间</dt>
        <dd>{{ timestamp(detail.updated_at) }}</dd>
        <dt>错误原因</dt>
        <dd :class="{ 'error-text': detail.error_code }">
          {{ detail.error_code || '无' }}
        </dd>
      </dl></template
    ></el-dialog
  >
</template>
