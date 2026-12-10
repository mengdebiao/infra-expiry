<script setup lang="ts">
import { computed, nextTick, ref } from 'vue';
import Icon from './Icon.vue';

const props = defineProps<{ username: string; disabled: boolean }>();
const emit = defineEmits<{ settings: []; logout: [] }>();
const initial = computed(() => Array.from(props.username.trim())[0]?.toLocaleUpperCase() || '?');
const trigger = ref<HTMLButtonElement>();
defineExpose({ focus: () => trigger.value?.focus() });
let pending: 'settings' | 'logout' | undefined;
function choose(command: string) {
  if (props.disabled) return;
  if (command === 'settings' || command === 'logout') pending = command;
}
async function visibleChanged(visible: boolean) {
  if (visible) { pending = undefined; return; }
  const command = pending;
  pending = undefined;
  if (!command || props.disabled) return;
  // Closing is asynchronous in Element Plus. Transfer focus only after its
  // actual visibility change has released the menu's focus trap.
  await nextTick();
  if (props.disabled) return;
  if (command === 'settings') emit('settings');
  else if (command === 'logout') emit('logout');
}
</script>
<template>
  <el-dropdown class="account-menu" trigger="click" placement="bottom-end" popper-class="account-options" :disabled="disabled" @command="choose" @visible-change="visibleChanged">
    <button ref="trigger" type="button" class="icon-button account-toggle" :aria-label="`账号菜单：${username}`" :title="username" :disabled="disabled">
      <span class="account-avatar" aria-hidden="true">{{ initial }}</span>
      <span class="account-username" aria-hidden="true">{{ username }}</span>
      <Icon class="account-caret" name="arrow" :size="12" />
    </button>
    <template #dropdown>
      <el-dropdown-menu>
        <li class="account-identity" role="presentation"><span>当前账号</span><strong>{{ username }}</strong></li>
        <el-dropdown-item command="settings" :disabled="disabled"><Icon name="settings" :size="16" />账号设置</el-dropdown-item>
        <el-dropdown-item command="logout" class="account-signout" :disabled="disabled"><Icon name="logout" :size="16" />退出登录</el-dropdown-item>
      </el-dropdown-menu>
    </template>
  </el-dropdown>
</template>
