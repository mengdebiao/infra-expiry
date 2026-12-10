<script setup lang="ts">
import { api } from '../api.ts';
import { timestamp } from '../forms.ts';
import { useSystemSnapshot, systemStateLabels } from '../system-status.ts';
import Icon from '../components/Icon.vue';
import PageState from '../components/PageState.vue';
const { value: data, status, loading, error, refresh } = useSystemSnapshot(api.diagnostics, value => value.status);
const mib = (bytes: number) => (bytes / 1024 / 1024).toFixed(1) + ' MiB';
</script>
<template>
  <div class="page-heading">
    <div><span class="eyebrow">SYSTEM STATUS</span><h1>系统状态</h1><p>确认检测与提醒是否正常推进，再查看排查依据。</p></div>
    <el-button @click="refresh" :loading="loading"><Icon name="refresh" :size="16" />刷新</el-button>
  </div>
  <div class="system-status-page">
    <div class="runtime-overview" :class="status?.state || 'unknown'" role="status">
      <Icon :name="status?.state === 'warning' ? 'alert' : status?.state === 'healthy' ? 'check' : 'clock'" />
      <div><strong>{{ !status ? '状态未知' : status.state === 'healthy' ? '未发现运行异常' : status.state === 'warning' ? '有运行问题需要处理' : '部分状态尚待确认' }}</strong><p>{{ status ? '以下判断来自最近的成功运行与发送观测。' : '当前状态无法确认，旧快照不能代表现在正常。' }}</p></div>
      <span v-if="data">采集于 {{ timestamp(data.timestamp) }}</span>
    </div>
    <PageState v-if="!data" :loading="loading" :error="error" @retry="refresh" />
    <template v-if="data">
      <el-alert v-if="!status" title="以下为上次采集的快照，请刷新确认当前状态。" type="warning" :closable="false" show-icon />
      <div class="runtime-components">
        <section v-for="item in data.status.components" :key="item.code" class="panel runtime-component">
          <div class="section-heading"><h2>{{ item.title }}</h2><span class="runtime-state" :class="status ? item.state : 'unknown'">{{ status ? systemStateLabels[item.state] : '状态未知' }}</span></div>
          <p>{{ item.message }}</p>
          <dl class="detail-grid">
            <template v-if="item.since"><dt>异常开始</dt><dd>{{ timestamp(item.since) }}</dd></template>
            <dt>最近成功确认</dt><dd>{{ item.last_success_at ? timestamp(item.last_success_at) : '尚无成功观测' }}</dd>
            <template v-if="item.last_error_at"><dt>最近失败</dt><dd>{{ timestamp(item.last_error_at) }}</dd></template>
            <template v-if="item.recovered_at"><dt>恢复确认</dt><dd>{{ timestamp(item.recovered_at) }}</dd></template>
          </dl>
          <router-link :to="'/' + item.action">{{ item.code === 'bark' ? '检查通知配置' : '查看任务记录' }}<Icon name="arrow" :size="14" /></router-link>
        </section>
      </div>
      <section class="panel runtime-queue">
        <div class="section-heading"><div><h2>任务与运行计划</h2><p>正常排队、重试等待和单项查询失败不会直接判为系统故障。</p></div><router-link to="/activity?tab=jobs">查看任务</router-link></div>
        <dl class="detail-grid">
          <dt>排队任务</dt><dd>{{ data.automation.pending }} 项</dd>
          <dt>已可执行</dt><dd>{{ data.automation.ready }} 项</dd>
          <dt>等待执行时间</dt><dd>{{ data.automation.retry_waiting }} 项</dd>
          <dt>执行中</dt><dd>{{ data.automation.active }} 项 / {{ data.automation.workers }} 个执行器</dd>
          <dt>需检查执行器</dt><dd>{{ data.automation.worker.unresponsive_workers }} 个</dd>
          <dt>队列容量</dt><dd>{{ data.automation.capacity }} 项</dd>
          <dt>最长排队</dt><dd>{{ Math.ceil(data.automation.oldest_wait_seconds) }} 秒（含重试等待）</dd>
          <dt>最近任务推进</dt><dd>{{ data.automation.last_progress_at ? timestamp(data.automation.last_progress_at) : '尚无已完成的执行尝试' }}</dd>
          <dt>下次自动检测扫描</dt><dd>{{ timestamp(data.status.next_check_at) }}</dd>
          <dt>下次提醒时间</dt><dd>{{ timestamp(data.status.next_reminder_at) }}</dd>
        </dl>
        <p class="field-note">调度成功确认允许 {{ data.automation.scheduler.stale_after_seconds }} 秒间隔；执行器允许 {{ data.automation.worker.stale_after_seconds }} 秒。提醒计划按业务时区显示。</p>
      </section>
      <details class="panel runtime-technical">
        <summary>技术诊断<span>请求、数据库连接池与 Go 运行时</span></summary>
        <div class="runtime-technical-content">
          <p class="field-note">统计自本次启动累计，运行 {{ Math.floor(data.uptime_seconds / 60) }} 分钟；重启后重新计数。当前没有历史趋势、CPU、磁盘或容器 RSS 数据。</p>
          <h2>任务执行</h2>
          <dl class="detail-grid"><dt>执行尝试</dt><dd>{{ data.automation.execution_attempts }} 次</dd><dt>平均 / 最长耗时</dt><dd>{{ data.automation.execution_attempts ? (data.automation.mean_attempt_ms / 1000).toFixed(2) + ' / ' + (data.automation.max_attempt_ms / 1000).toFixed(2) + ' 秒' : '暂无执行记录' }}</dd><dt>内部累计错误</dt><dd>执行器 {{ data.automation.worker_errors }} 次 / 调度 {{ data.automation.scheduler_errors }} 次</dd><dt>执行结果</dt><dd>成功 {{ data.automation.outcomes.succeeded }} / 失败 {{ data.automation.outcomes.failed }} / 取消 {{ data.automation.outcomes.cancelled }} / 重试 {{ data.automation.outcomes.pending }}</dd></dl>
          <h2>HTTP 请求</h2><p class="field-note">4xx 包含认证和表单校验等客户端错误；5xx 为服务端错误。平均和最大耗时不能当作 p95。</p>
          <div class="runtime-http-scroll"><table class="runtime-http"><thead><tr><th>方法 / 路由</th><th>请求</th><th>4xx</th><th>5xx</th><th>平均</th><th>最长</th></tr></thead><tbody><tr v-for="item in data.http" :key="item.method + item.route"><td>{{ item.method }} {{ item.route }}</td><td>{{ item.requests }}</td><td>{{ item.client_errors }}</td><td>{{ item.server_errors }}</td><td>{{ item.mean_ms.toFixed(2) }} ms</td><td>{{ item.max_ms.toFixed(2) }} ms</td></tr><tr v-if="!data.http.length"><td colspan="6">暂无请求统计</td></tr></tbody></table></div>
          <h2>数据库连接池</h2><dl class="detail-grid"><dt>连接使用 / 上限</dt><dd>{{ data.database.in_use }} / {{ data.database.max_open_connections }}</dd><dt>已打开 / 空闲</dt><dd>{{ data.database.open_connections }} / {{ data.database.idle }}</dd><dt>累计等待</dt><dd>{{ data.database.wait_count }} 次 / {{ data.database.wait_duration_ms.toFixed(2) }} ms</dd></dl><p class="field-note">累计等待可以来自并发请求，不能视为墙钟时间占比。</p>
          <h2>Go 运行时</h2><dl class="detail-grid"><dt>应用堆内存</dt><dd>{{ mib(data.go_runtime.heap_alloc_bytes) }}</dd><dt>在用堆空间</dt><dd>{{ mib(data.go_runtime.heap_in_use_bytes) }}</dd><dt>协程 / GC</dt><dd>{{ data.go_runtime.goroutines }} / {{ data.go_runtime.gc_cycles }}</dd><dt>内存软目标</dt><dd>{{ data.go_runtime.memory_limit_bytes < 9007199254740991 ? mib(data.go_runtime.memory_limit_bytes) : '未设置' }}</dd></dl><p class="field-note">堆内存只是进程内存的一部分，不等于容器总内存或峰值；软目标不是硬限制。</p>
        </div>
      </details>
    </template>
  </div>
</template>
