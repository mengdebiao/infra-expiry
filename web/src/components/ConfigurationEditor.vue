<script setup lang="ts">
import { blankDisk } from '../forms.ts';
import type { Configuration } from '../types.ts';
import Icon from './Icon.vue';
import NumericPreset from './NumericPreset.vue';
import { cpuCounts, capacityPresets, bandwidthPresets } from '../presets.ts';
const props = defineProps<{ disabled?: boolean }>();
const model = defineModel<Configuration>({ required: true });
const capacityUnits = ['MB', 'GB', 'TB', 'MiB', 'GiB', 'TiB'];
</script>
<template>
  <div class="configuration-editor">
    <div class="form-grid">
      <el-form-item label="CPU 核数"
        ><NumericPreset
          :model-value="model.cpu_count"
          @update:model-value="
            model.cpu_count = $event === null ? null : Number($event)
          "
          :options="cpuCounts" integer
          />
        </el-form-item
      ><el-form-item label="CPU 类型"
        ><el-select v-model="model.cpu_kind"
          ><el-option label="未知" value="unknown" /><el-option
            label="虚拟 CPU"
            value="vcpu" /><el-option
            label="物理 CPU"
            value="physical" /></el-select></el-form-item
      ><el-form-item label="内存"
        ><div class="value-unit">
          <NumericPreset
            v-model="model.memory_size"
            :options="capacityPresets('memory', model.memory_unit)"
          /><el-select v-model="model.memory_unit" class="unit-select"
            ><el-option
              v-for="unit in capacityUnits"
              :key="unit"
              :value="unit"
              :label="unit"
          /></el-select></div></el-form-item
      ><el-form-item label="带宽"
        ><div class="value-unit">
          <NumericPreset
            v-model="model.bandwidth_size"
            :options="bandwidthPresets(model.bandwidth_unit)"
          /><el-select v-model="model.bandwidth_unit" class="unit-select"
            ><el-option label="Mbps" value="Mbps" /><el-option
              label="Gbps"
              value="Gbps"
          /></el-select></div></el-form-item
      ><el-form-item label="带宽类型"
        ><el-select v-model="model.bandwidth_kind"
          ><el-option label="未知" value="unknown" /><el-option
            label="共享"
            value="shared" /><el-option
            label="独享"
            value="dedicated" /><el-option
            label="峰值"
            value="peak" /></el-select></el-form-item
      ><el-form-item label="流量方案"
        ><el-select v-model="model.traffic_mode"
          ><el-option label="未知" value="unknown" /><el-option
            label="限额流量"
            value="limited" /><el-option
            label="不限流量"
            value="unlimited" /></el-select></el-form-item
      ><el-form-item v-if="model.traffic_mode === 'limited'" label="流量限额"
        ><div class="value-unit">
          <NumericPreset
            v-model="model.traffic_size"
            :options="capacityPresets('traffic', model.traffic_unit)"
          /><el-select v-model="model.traffic_unit" class="unit-select"
            ><el-option
              v-for="unit in capacityUnits"
              :key="unit"
              :value="unit"
              :label="unit"
          /></el-select></div
      ></el-form-item>
    </div>
    <div class="disk-heading">
      <strong>磁盘</strong
      ><el-button
        text
        type="primary"
        :disabled="model.disks.length >= 16"
        @click="model.disks.push(blankDisk())"
        ><Icon name="plus" :size="15" />添加磁盘</el-button
      >
    </div>
    <div v-for="(disk, i) in model.disks" :key="i" class="disk-row">
      <span class="disk-number">{{ i + 1 }}</span>
      <div class="value-unit">
        <NumericPreset
          v-model="disk.size"
          :options="capacityPresets('disk', disk.unit)"
        /><el-select v-model="disk.unit" class="unit-select"
          ><el-option
            v-for="unit in capacityUnits"
            :key="unit"
            :value="unit"
            :label="unit"
        /></el-select>
      </div>
      <el-select v-model="disk.type" class="disk-type"
        ><el-option label="未知类型" value="unknown" /><el-option
          label="HDD"
          value="hdd" /><el-option label="SSD" value="ssd" /><el-option
          label="NVMe"
          value="nvme" /></el-select
      ><button
        type="button"
        :disabled="props.disabled"
        class="icon-button"
        :aria-label="'移除磁盘 ' + (i + 1)"
        @click="model.disks.splice(i, 1)"
      >
        <Icon name="close" :size="17" />
      </button>
    </div>
    <el-form-item class="configuration-notes" label="配置说明"
      ><el-button
        v-if="model.notes"
        text
        size="small"
        class="textarea-clear"
        @click="model.notes = ''"
        >清空</el-button
      ><el-input
        v-model="model.notes"
        type="textarea"
        :rows="2"
        placeholder="记录特殊配置、流量周期等补充信息"
    /></el-form-item>
  </div>
</template>
