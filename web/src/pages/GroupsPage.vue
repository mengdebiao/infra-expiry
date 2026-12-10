<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from 'vue';
import { ElMessage, ElMessageBox } from 'element-plus';
import { api } from '../api.ts';
import { readableError, useDirty } from '../state.ts';
import { timestamp } from '../forms.ts';
import type { Group, Query } from '../types.ts';
import Icon from '../components/Icon.vue';
import PageState from '../components/PageState.vue';
const rows = ref<Group[]>([]),
  selected = ref<Group[]>([]),
  total = ref(0),
  loading = ref(true),
  error = ref(''),
  saving = ref(false),
  open = ref(false),
  editing = ref<Group>(),
  detailOpen = ref(false),
  detail = ref<Group>();
const draft = ref({ name: '', notes: '' }),
  formError = ref(''),
  query = ref<Query>({
    page: 1,
    size: 20,
    keyword: '',
    sort: 'name',
    order: 'asc',
  });
const { changed, markClean } = useDirty(
  () => draft.value,
  () => open.value,
);
let requestId = 0;
async function load() {
  const id = ++requestId;
  loading.value = true;
  error.value = '';
  selected.value = [];
  try {
    const result = await api.list<Group>('groups', query.value);
    if (id === requestId) {
      rows.value = result.list;
      total.value = result.total;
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
async function edit(group?: Group) {
  try {
    editing.value = group
      ? await api.detail<Group>('groups', group.id)
      : undefined;
    draft.value = {
      name: editing.value?.name || '',
      notes: editing.value?.notes || '',
    };
    formError.value = '';
    open.value = true;
    markClean();
  } catch (e) {
    ElMessage.error(readableError(e));
  }
}
async function showDetail(group: Group) {
  try {
    detail.value = await api.detail<Group>('groups', group.id);
    detailOpen.value = true;
  } catch (e) {
    ElMessage.error(readableError(e));
  }
}
async function close() {
  if (saving.value) return;
  if (changed.value) {
    try {
      await ElMessageBox.confirm('尚有未保存的修改，确定关闭吗？', '放弃修改', {
        confirmButtonText: '放弃修改',
        cancelButtonText: '继续编辑',
      });
    } catch {
      return;
    }
  }
  open.value = false;
}
async function save() {
  if (saving.value) return;
  formError.value = '';
  if (!draft.value.name.trim()) {
    formError.value = '请填写分组名称';
    return;
  }
  saving.value = true;
  try {
    await api.save('groups', editing.value?.id, {
      name: draft.value.name.trim(),
      notes: draft.value.notes.trim(),
    });
    markClean();
    open.value = false;
    ElMessage.success('分组已保存');
    load();
  } catch (e) {
    formError.value = readableError(e);
  } finally {
    saving.value = false;
  }
}
async function remove(groups: Group[]) {
  try {
    await ElMessageBox.confirm(
      `确定删除 ${groups.length} 个分组吗？关联资产将变为未分组，资产记录仍保留。`,
      '删除分组',
      {
        confirmButtonText: '删除分组',
        cancelButtonText: '取消',
        type: 'warning',
      },
    );
  } catch {
    return;
  }
  saving.value = true;
  try {
    if (groups.length === 1) await api.remove('groups', groups[0]!.id);
    else
      await api.batchDelete(
        'groups',
        groups.map((g) => g.id),
      );
    ElMessage.success('分组已删除');
    if (rows.value.length === groups.length && Number(query.value.page) > 1)
      query.value.page = Number(query.value.page) - 1;
    load();
  } catch (e) {
    ElMessage.error(readableError(e));
  } finally {
    saving.value = false;
  }
}
onMounted(load);
onBeforeUnmount(() => requestId++);
</script>
<template>
  <div class="page-heading">
    <div>
      <span class="eyebrow">ASSET GROUPS</span>
      <h1>资产分组</h1>
      <p>按用途、项目或服务商整理资产，让台账更好查找。</p>
    </div>
    <el-button type="primary" @click="edit()"
      ><Icon name="plus" :size="17" />新增分组</el-button
    >
  </div>
  <section class="panel inventory-panel">
    <div class="filter-bar">
      <el-input
        v-model="query.keyword"
        placeholder="搜索分组名称、备注"
        class="search-input"
        clearable
        @keyup.enter="filter"
        @clear="filter"
        ><template #prefix
          ><Icon name="search" :size="17" /></template></el-input
      ><el-button type="primary" @click="filter">查询</el-button
      ><el-button
        @click="
          query.keyword = '';
          filter();
        "
        >重置</el-button
      >
    </div>
    <div class="inventory-meta">
      <span
        >共 <strong>{{ total }}</strong> 个分组</span
      >
      <div class="meta-actions">
        <el-button
          v-if="selected.length"
          size="small"
          type="danger"
          plain
          :disabled="saving"
          @click="remove(selected)"
          >删除所选 {{ selected.length }} 个分组</el-button
        ><button class="icon-button" aria-label="刷新分组" @click="load">
          <Icon name="refresh" :size="17" />
        </button>
      </div>
    </div>
    <PageState
      v-if="loading || error || !rows.length"
      :loading="loading"
      :error="error"
      :empty="!loading && !error && !rows.length"
      title="还没有分组"
      description="创建一个分组，给相关域名、服务器和证书一个归处。"
      @retry="load"
      ><el-button type="primary" @click="edit()">新增分组</el-button></PageState
    ><template v-else
      ><el-table
        class="desktop-table"
        :data="rows"
        row-key="id"
        @selection-change="selected = $event"
        @sort-change="
          query.sort = $event.prop || 'name';
          query.order = $event.order === 'descending' ? 'desc' : 'asc';
          filter();
        "
        ><el-table-column type="selection" width="48" /><el-table-column
          label="分组名称"
          prop="name"
          min-width="200"
          sortable="custom"
          ><template #default="{ row }"
            ><button class="table-name" @click="showDetail(row)">
              {{ row.name }}
            </button></template
          ></el-table-column
        ><el-table-column
          label="备注"
          prop="notes"
          min-width="260"
          show-overflow-tooltip
        /><el-table-column
          label="创建时间"
          prop="created_at"
          min-width="180"
          sortable="custom"
          ><template #default="{ row }">{{
            timestamp(row.created_at)
          }}</template></el-table-column
        ><el-table-column label="操作" width="150" fixed="right"
          ><template #default="{ row }"
            ><el-button link type="primary" @click="edit(row)">编辑</el-button
            ><el-button link type="danger" @click="remove([row])"
              >删除</el-button
            ></template
          ></el-table-column
        ></el-table
      >
      <div class="mobile-assets">
        <article v-for="row in rows" :key="row.id" class="mobile-asset-card">
          <div class="mobile-card-top">
            <el-checkbox
              :model-value="selected.some((g) => g.id === row.id)"
              @change="
                $event
                  ? selected.push(row)
                  : (selected = selected.filter((g) => g.id !== row.id))
              "
              :aria-label="'选择 ' + row.name"
            /><button class="table-name" @click="showDetail(row)">
              {{ row.name }}
            </button>
          </div>
          <p class="mobile-group-note">{{ row.notes || '暂无备注' }}</p>
          <div class="mobile-card-actions">
            <el-button link type="primary" @click="edit(row)">编辑</el-button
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
  <el-dialog
    v-model="open"
    :title="editing ? '编辑分组' : '新增分组'"
    width="520px"
    :close-on-click-modal="false"
    :before-close="close"
    :close-on-press-escape="!saving"
    ><el-alert
      v-if="formError"
      :title="formError"
      type="error"
      :closable="false"
    /><el-form label-position="top" :disabled="saving"
      ><el-form-item label="分组名称" required
        ><el-input
          v-model="draft.name"
          placeholder="例如：个人项目"
          clearable /></el-form-item
      ><el-form-item label="备注"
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
          :rows="4"
          placeholder="描述这个分组的用途" /></el-form-item></el-form
    ><template #footer
      ><el-button @click="close">取消</el-button
      ><el-button type="primary" :loading="saving" @click="save"
        >保存分组</el-button
      ></template
    ></el-dialog
  ><el-dialog v-model="detailOpen" title="分组详情" width="500px"
    ><template v-if="detail"
      ><h2>{{ detail.name }}</h2>
      <p class="preserve-lines">{{ detail.notes || '暂无备注' }}</p>
      <p class="detail-meta">
        创建于 {{ timestamp(detail.created_at) }}<br />更新于
        {{ timestamp(detail.updated_at) }}
      </p></template
    ></el-dialog
  >
</template>
