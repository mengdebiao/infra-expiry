<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue';
import { ElMessageBox } from 'element-plus';
import { api } from '../api.ts';
import { timestamp, expiryLabel } from '../forms.ts';
import { readableError } from '../state.ts';
import type { Asset, Renewal, RenewalResource } from '../types.ts';
import PageState from './PageState.vue';
import RenewalDialog from './RenewalDialog.vue';
const props = defineProps<{ resource: RenewalResource; asset: Asset; revision?: number }>();
const emit = defineEmits<{ changed: []; busy: [value: boolean] }>();
const rows = ref<Renewal[]>([]),
  page = ref(1),
  total = ref(0),
  loading = ref(false),
  error = ref(''),
  deleting = ref(false),
  editing = ref<Renewal>(),
  dialog = ref(false),
  editBusy = ref(false);
let request = 0;
async function load() {
  const token = ++request;
  loading.value = true;
  error.value = '';
  try {
    const result = await api.renewals(props.resource, props.asset.id, page.value, 10);
    if (token === request) {
      rows.value = result.list;
      total.value = result.total;
      if (!rows.value.length && page.value > 1) {
        page.value--;
        await load();
      }
    }
  } catch (e) {
    if (token === request) error.value = readableError(e);
  } finally {
    if (token === request) loading.value = false;
  }
}
watch(() => [props.resource, props.asset.id], () => {
  page.value = 1;
  load();
}, { immediate: true });
watch(() => props.revision, () => {
  page.value = 1;
  load();
});
onBeforeUnmount(() => request++);
function edit(record?: Renewal) {
  editing.value = record;
  dialog.value = true;
}
async function remove(record: Renewal) {
  if (deleting.value || editBusy.value) return;
  deleting.value = true;
  emit('busy', true);
  try {
    await ElMessageBox.confirm(
      '删除此续费历史？此操作不改变当前到期日期。',
      '删除续费历史',
      { confirmButtonText: '删除', cancelButtonText: '取消', type: 'warning' },
    );
    await api.deleteRenewal(props.resource, props.asset.id, record.id);
    await load();
    emit('changed');
  } catch (e) {
    if (e !== 'cancel' && e !== 'close') error.value = readableError(e);
  } finally {
    deleting.value = false;
    emit('busy', false);
  }
}
async function saved() {
  await load();
  emit('changed');
}
function busy(value: boolean) {
  editBusy.value = value;
  emit('busy', value);
}
</script>
<template>
  <section class="detail-section renewal-history">
    <div class="renewal-heading">
      <h3>
        续费记录
      </h3>
      <el-button :disabled="deleting || editBusy" @click="edit()">
        补录历史
      </el-button>
    </div>
    <PageState
      :loading="loading"
      :error="error"
      @retry="load"
    />
    <p v-if="!loading && !error && !rows.length" class="muted empty-state">
      尚无续费记录
    </p>
    <div
      v-for="record in !loading && !error?rows:[]"
      :key="record.id"
      class="renewal-record"
    >
      <strong>
        {{expiryLabel(record.previous_expires_on, '未知')}} → {{expiryLabel(record.expires_on)}}
      </strong>
      <span>
        实付：{{record.price===null?'未知':record.price+' '+record.currency}}
      </span>
      <span>
        付款日期：{{record.renewed_on || '未知'}}
      </span>
      <p v-if="record.notes" class="preserve-lines">
        {{record.notes}}
      </p>
      <small>
        录入：{{timestamp(record.created_at)}} · 更新：{{timestamp(record.updated_at)}}
      </small>
      <div class="renewal-record-actions">
        <el-button
          link
          type="primary"
          :disabled="deleting || editBusy"
          @click="edit(record)"
        >
          更正历史
        </el-button>
        <el-button
          link
          type="danger"
          :disabled="deleting || editBusy"
          @click="remove(record)"
        >
          删除
        </el-button>
      </div>
    </div>
    <el-pagination
      v-if="total>10"
      v-model:current-page="page"
      :page-size="10"
      :total="total"
      :disabled="loading || deleting || editBusy"
      layout="prev, pager, next"
      size="small"
      @current-change="load"
    />
    <RenewalDialog
      v-model="dialog"
      :resource="resource"
      :asset="asset"
      mode="history"
      :record="editing"
      @saved="saved"
      @busy="busy"
    />
  </section>
</template>
