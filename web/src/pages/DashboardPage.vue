<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { api } from '../api.ts';
import { useNavigation, readableError } from '../state.ts';
import { remainingLabel, expiryLabel } from '../forms.ts';
import type { Dashboard } from '../types.ts';
import Icon from '../components/Icon.vue';
import PageState from '../components/PageState.vue';
import StatusBadge from '../components/StatusBadge.vue';
import SystemStatusSummary from '../components/SystemStatusSummary.vue';
const go = useNavigation();
const focus = ref('');
const data = ref<Dashboard | null>(null),
  loading = ref(true),
  error = ref('');
const totals = computed(() => {
  const counts = data.value
    ? [data.value.domains, data.value.servers, data.value.ssl_monitors]
    : [];
  return {
    total: counts.reduce((s, c) => s + c.total, 0),
    expired: counts.reduce((s, c) => s + c.expired + c.due_today, 0),
    expiring: counts.reduce((s, c) => s + c.expiring, 0),
    unknown: counts.reduce((s, c) => s + c.unknown, 0),
  };
});
const categories = computed(() =>
  data.value
    ? [
        {
          name: '域名',
          icon: 'domain',
          path: 'domains',
          counts: data.value.domains,
        },
        {
          name: '服务器',
          icon: 'server',
          path: 'servers',
          counts: data.value.servers,
        },
        {
          name: 'SSL 证书',
          icon: 'ssl',
          path: 'ssl-monitors',
          counts: data.value.ssl_monitors,
        },
      ]
    : [],
);
const resourcePath = (type: string) =>
  (
    ({
      domain: 'domains',
      server: 'servers',
      ssl_monitor: 'ssl-monitors',
    }) as Record<string, string>
  )[type] || 'dashboard';
async function load() {
  loading.value = true;
  error.value = '';
  try {
    data.value = await api.dashboard();
  } catch (e) {
    error.value = readableError(e);
  } finally {
    loading.value = false;
  }
}
onMounted(load);
</script>
<template>
  <div class="page-heading">
    <div>
      <span class="eyebrow">ASSET OVERVIEW</span>
      <h1>先关注，需要关注的事。</h1>
      <p>到期风险、未知日期和检测异常，一眼掌握。</p>
    </div>
    <el-button @click="load" :loading="loading"
      ><Icon name="refresh" :size="16" />刷新</el-button
    >
  </div>
  <SystemStatusSummary />
  <PageState
    v-if="loading || error"
    :loading="loading"
    :error="error"
    @retry="load"
  /><template v-else-if="data"
    ><div class="metrics-grid">
      <button
        class="metric-card risk"
        @click="focus = focus === 'due' ? '' : 'due'"
      >
        <div class="metric-label">
          <span>已到期 / 今天到期</span><Icon name="alert" />
        </div>
        <strong>{{ totals.expired }}</strong
        ><span class="metric-note">优先检查续费与使用状态</span></button
      ><button
        class="metric-card warning"
        @click="focus = focus === 'expiring' ? '' : 'expiring'"
      >
        <div class="metric-label">
          <span>即将到期</span><Icon name="clock" />
        </div>
        <strong>{{ totals.expiring }}</strong
        ><span class="metric-note">按各资产提前天数计算</span></button
      ><button
        class="metric-card neutral"
        @click="focus = focus === 'unknown' ? '' : 'unknown'"
      >
        <div class="metric-label">
          <span>日期未知</span><Icon name="calendar" />
        </div>
        <strong>{{ totals.unknown }}</strong
        ><span class="metric-note">补全日期，减少遗漏</span></button
      ><button
        class="metric-card green"
        @click="focus = focus === 'failures' ? '' : 'failures'"
      >
        <div class="metric-label">
          <span>检测 / 通知失败记录</span><Icon name="activity" />
        </div>
        <strong
          >{{ data.checks_failed }}<span class="metric-divider">/</span
          >{{ data.notifications_failed }}</strong
        ><span class="metric-note">最近检测失败 / 历史通知失败记录</span>
      </button>
    </div>
    <section v-if="focus" class="panel risk-breakdown">
      <div class="section-heading">
        <h2>
          {{
            focus === 'due'
              ? '已到期与今天到期'
              : focus === 'expiring'
                ? '即将到期'
                : focus === 'unknown'
                  ? '日期未知'
                  : '检测与通知失败'
          }}
        </h2>
        <button class="icon-button" aria-label="收起分类" @click="focus = ''">
          <Icon name="close" :size="17" />
        </button>
      </div>
      <div v-if="focus === 'failures'" class="risk-links">
        <el-button @click="go('activity?tab=jobs')"
          >检测失败 {{ data.checks_failed }}</el-button
        ><el-button @click="go('activity?tab=deliveries')"
          >通知失败 {{ data.notifications_failed }}</el-button
        >
      </div>
      <div v-else class="risk-links">
        <div v-for="category in categories" :key="category.path">
          <strong>{{ category.name }}</strong
          ><template v-if="focus === 'due'"
            ><el-button
              size="small"
              @click="go(category.path + '?status=expired')"
              >已过期 {{ category.counts.expired }}</el-button
            ><el-button
              size="small"
              @click="go(category.path + '?status=due_today')"
              >今天到期 {{ category.counts.due_today }}</el-button
            ></template
          ><el-button
            v-else
            size="small"
            @click="go(category.path + '?status=' + focus)"
            >查看
            {{
              focus === 'unknown'
                ? category.counts.unknown
                : category.counts.expiring
            }}
            项</el-button
          >
        </div>
      </div>
    </section>
    <div class="dashboard-columns">
      <section class="panel attention-panel">
        <div class="section-heading">
          <div>
            <h2>到期关注</h2>
            <p>按风险排序 · 最多显示 12 条</p>
          </div>
          <span class="count-chip">{{ data.attention.length }} 项</span>
        </div>
        <PageState
          v-if="!data.attention.length"
          empty
          title="目前没有需要关注的资产"
          description="新增资产或完成检测后，近期风险会出现在这里。"
          ><el-button type="primary" @click="go('domains')"
            >添加域名</el-button
          ></PageState
        >
        <div v-else class="attention-list">
          <button
            v-for="item in data.attention"
            :key="item.resource_type + '-' + item.id"
            class="attention-row"
            @click="go(resourcePath(item.resource_type) + '?id=' + item.id)"
          >
            <span class="asset-icon"
              ><Icon
                :name="
                  item.resource_type.includes('ssl')
                    ? 'ssl'
                    : item.resource_type.includes('server')
                      ? 'server'
                      : 'domain'
                " /></span
            ><span class="attention-name"
              ><strong>{{ item.name }}</strong
              ><small>{{
                expiryLabel(item.effective_expiry, '到期日期待补充')
              }}</small></span
            ><span class="attention-risk"
              ><StatusBadge :status="item.status" /><small>{{
                remainingLabel(item.remaining_days, item.status)
              }}</small></span
            ><Icon class="row-arrow" name="arrow" :size="16" />
          </button>
        </div>
      </section>
      <div class="dashboard-side">
        <section class="panel asset-summary">
          <div class="section-heading">
            <div>
              <h2>资产台账</h2>
              <p>共 {{ totals.total }} 项资产</p>
            </div>
          </div>
          <button
            v-for="category in categories"
            :key="category.path"
            class="category-row"
            @click="go(category.path)"
          >
            <span class="asset-icon"><Icon :name="category.icon" /></span
            ><span
              ><strong>{{ category.name }}</strong
              ><small
                >{{ category.counts.expired }} 项过期 ·
                {{ category.counts.unknown }} 项日期未知</small
              ></span
            ><b>{{ category.counts.total }}</b
            ><Icon name="arrow" :size="15" />
          </button>
        </section>
        <section class="tip-card">
          <span class="tip-icon"><Icon name="ssl" :size="24" /></span>
          <h3>日期与提醒，各自清晰</h3>
          <p>
            关闭提醒不会改变资产的到期状态。自动检测失败时，仍保留上一次已确认的日期。
          </p>
          <button class="text-link" @click="go('settings')">
            管理提醒偏好 <Icon name="arrow" :size="14" />
          </button>
        </section>
      </div></div
  ></template>
</template>
