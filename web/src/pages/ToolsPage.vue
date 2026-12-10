<script setup lang="ts">
import { ref, watch } from 'vue';
import { api } from '../api.ts';
import { readableError } from '../state.ts';
import Icon from '../components/Icon.vue';
import QueryResult from '../components/QueryResult.vue';
const kind = ref<'domain' | 'ssl' | 'dns'>('domain'),
  target = ref(''),
  port = ref('443'),
  protocol = ref('tls'),
  loading = ref(false),
  error = ref(''),
  result = ref<Record<string, unknown> | null>(null);
const tools = [
  {
    key: 'domain',
    name: '域名信息',
    icon: 'domain',
    description: '查询注册日期、到期日期与注册信息。',
  },
  {
    key: 'ssl',
    name: 'SSL 证书',
    icon: 'ssl',
    description: '检查真实证书的有效期与签发信息。',
  },
  {
    key: 'dns',
    name: 'DNS 查询',
    icon: 'tools',
    description: '查看域名当前的解析结果。',
  },
];
let requestId = 0;
watch(kind, () => {
  requestId++;
  result.value = null;
  error.value = '';
  loading.value = false;
});
async function query() {
  if (!target.value.trim()) {
    error.value = '请填写域名或网址';
    return;
  }
  const id = ++requestId;
  loading.value = true;
  error.value = '';
  result.value = null;
  try {
    const body: Record<string, unknown> = { target: target.value.trim() };
    if (kind.value === 'ssl') {
      const p = Number(port.value);
      if (!Number.isInteger(p) || p < 1 || p > 65535)
        throw new Error('端口应在 1 到 65535 之间');
      body.port = p;
      body.protocol = protocol.value;
    }
    const response = await api.tool(kind.value, body);
    if (id === requestId) result.value = response;
  } catch (e) {
    if (id === requestId) error.value = readableError(e);
  } finally {
    if (id === requestId) loading.value = false;
  }
}
</script>
<template>
  <div class="page-heading">
    <div>
      <span class="eyebrow">QUICK LOOKUP</span>
      <h1>工具箱</h1>
      <p>即时查询，辅助判断。查询不会自动新增资产。</p>
    </div>
  </div>
  <div class="tool-selector">
    <button
      v-for="tool in tools"
      :key="tool.key"
      class="tool-card"
      :class="{ active: kind === tool.key }"
      @click="kind = tool.key as typeof kind"
    >
      <Icon :name="tool.icon" :size="24" /><strong>{{ tool.name }}</strong
      ><span>{{ tool.description }}</span>
    </button>
  </div>
  <section class="panel tool-query-panel">
    <div class="section-heading">
      <div>
        <h2>{{ tools.find((t) => t.key === kind)?.name }}</h2>
        <p>
          {{
            kind === 'domain'
              ? '通过注册局查询权威域名信息。'
              : kind === 'ssl'
                ? '连接目标并验证实际证书。'
                : '查询当前域名解析。'
          }}
        </p>
      </div>
    </div>
    <el-form label-position="top" @submit.prevent="query"
      ><div class="tool-form-row" :class="{ 'with-ssl': kind === 'ssl' }">
        <el-form-item label="域名或网址" class="tool-target"
          ><el-input
            v-model="target"
            placeholder="example.com 或 https://example.com"
            clearable
            size="large" /></el-form-item
        ><el-form-item v-if="kind === 'ssl'" label="端口" class="tool-port"
          ><el-input
            v-model="port"
            inputmode="numeric"
            clearable
            size="large" /></el-form-item
        ><el-form-item
          v-if="kind === 'ssl'"
          label="连接方式"
          class="tool-protocol"
          ><el-select v-model="protocol" size="large"
            ><el-option label="TLS / HTTPS" value="tls" /><el-option
              label="SMTP STARTTLS"
              value="smtp_starttls" /></el-select></el-form-item
        ><el-button
          type="primary"
          size="large"
          :loading="loading"
          native-type="submit"
          ><Icon name="search" :size="17" />开始查询</el-button
        >
      </div></el-form
    ><el-alert
      v-if="error"
      :title="error"
      type="error"
      show-icon
      :closable="false"
    />
    <div v-if="loading" class="tool-loading">
      <el-skeleton :rows="4" animated />
      <p>正在查询目标，请稍候…</p>
    </div>
    <div v-else-if="result" class="tool-result">
      <div class="result-heading">
        <span class="status-badge status-succeeded"
          ><span class="status-dot" />查询完成</span
        ><span>仅本次查询结果</span>
      </div>
      <QueryResult :result="result" />
    </div>
    <div v-else-if="!error" class="tool-placeholder">
      <Icon
        :name="tools.find((t) => t.key === kind)?.icon || 'domain'"
        :size="36"
      />
      <h3>输入目标，了解当前状态</h3>
      <p>结果将在这里显示，查询失败会给出实际原因。</p>
    </div>
  </section>
</template>
