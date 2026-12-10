<script setup lang="ts">
import { currencies } from '../presets.ts';
const model = defineModel<string>({ required: true });
</script>
<template>
  <el-select v-model="model" filterable default-first-option placeholder="选择币种" aria-label="币种">
    <el-option v-for="currency in currencies" :key="currency.value" :value="currency.value" :label="currency.label" />
  </el-select>
</template>
