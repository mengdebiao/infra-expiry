<script setup lang="ts">
import { statusLabel, jobLabel } from '../forms.ts';
defineProps<{ status: string; job?: boolean; label?: string }>();
</script>
<template>
  <span class="status-badge" :class="'status-' + status"
    ><span class="status-dot" />{{
      label ?? (job ? jobLabel(status) : statusLabel(status))
    }}</span
  >
</template>
