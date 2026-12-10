<script setup lang="ts">
import { computed } from 'vue';
import { useTheme } from '../theme.ts';
import type { ThemeMode } from '../theme.ts';
import Icon from './Icon.vue';

const { state, setMode } = useTheme();
const options: { value: ThemeMode; label: string; icon: string }[] = [
  { value: 'light', label: '明亮模式', icon: 'sun' },
  { value: 'dark', label: '暗黑模式', icon: 'moon' },
  { value: 'auto', label: '自动模式', icon: 'monitor' },
];
const current = computed(() => options.find(option => option.value === state.value.mode)!);
const title = computed(() => state.value.mode === 'auto'
  ? `跟随系统，当前为${state.value.resolved === 'dark' ? '暗黑' : '明亮'}模式`
  : current.value.label);
</script>
<template>
  <el-dropdown class="theme-select" trigger="click" placement="bottom-end" popper-class="theme-options" @command="setMode">
    <button class="icon-button theme-toggle" :aria-label="`外观模式：${current.label}`" :title="title">
      <Icon :name="current.icon" :size="18" />
    </button>
    <template #dropdown>
      <el-dropdown-menu>
        <el-dropdown-item v-for="option in options" :key="option.value" :command="option.value" :class="{ 'theme-selected': state.mode === option.value }">
          <span class="theme-option"><Icon :name="option.icon" :size="16" /><span>{{ option.label }}</span><Icon v-if="state.mode === option.value" class="theme-check" name="check" :size="15" /></span>
        </el-dropdown-item>
      </el-dropdown-menu>
    </template>
  </el-dropdown>
</template>
