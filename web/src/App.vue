<script setup lang="ts">
import {
  computed,
  nextTick,
  onMounted,
  onBeforeUnmount,
  ref,
  watch,
} from 'vue';
import { NavigationFailureType, RouterView, isNavigationFailure, useRoute, useRouter } from 'vue-router';
import { ElMessage, ElMessageBox } from 'element-plus';
import zhCn from 'element-plus/es/locale/lang/zh-cn';
import { api } from './api.ts';
import { dirty, readableError, routeNames } from './state.ts';
import Icon from './components/Icon.vue';
import PageState from './components/PageState.vue';
import ThemeSelect from './components/ThemeSelect.vue';
import AccountMenu from './components/AccountMenu.vue';
import ProjectVersion from './components/ProjectVersion.vue';
import { setDisplayTimezone } from './forms.ts';
import { ensureSession, session, sessionReady, startupError } from './auth.ts';
import { loginLocation } from './router.ts';
import { startSessionActivity } from './session-activity.ts';
const busy = ref(false), mobileOpen = ref(false), showStartupProgress = ref(false);
const accountMenu = ref<InstanceType<typeof AccountMenu>>();
const sidebarCollapsed = ref(readSidebarPreference());
function readSidebarPreference() {
  try {
    return localStorage.getItem('infra-expiry.sidebarCollapsed') === 'true';
  } catch {
    return false;
  }
}
function toggleSidebar() {
  sidebarCollapsed.value = !sidebarCollapsed.value;
  try {
    localStorage.setItem('infra-expiry.sidebarCollapsed', String(sidebarCollapsed.value));
  } catch {
    // The menu remains usable when browser storage is unavailable.
  }
}
const router = useRouter();
const route = useRoute();
const pageName = computed(() => String(route.name || 'dashboard'));
watch(() => route.path, () => {
  mobileOpen.value = false;
  const viewport = document.getElementById('app');
  if (viewport) viewport.scrollTop = 0;
});
const initializing = computed(() => !sessionReady.value || !route.name || (!session.value && route.name !== 'login'));
let startupTimer: ReturnType<typeof setTimeout> | undefined;
watch(initializing, value => {
  clearTimeout(startupTimer);
  showStartupProgress.value = false;
  if (value) startupTimer = setTimeout(() => { showStartupProgress.value = true; }, 500);
}, { immediate: true });
const timezone = ref('Asia/Shanghai');
async function loadTimezone() {
  try {
    const prefs = await api.preferences();
    timezone.value = prefs.timezone || 'Asia/Shanghai';
    setDisplayTimezone(timezone.value);
  } catch {
    /*Resource pages expose their own settings load errors.*/
  }
}
let stopSessionActivity: (() => void) | undefined;
watch(session, value => {
  stopSessionActivity?.();
  stopSessionActivity = undefined;
  if (value) {
    void loadTimezone();
    stopSessionActivity = startSessionActivity(document, signal => api.recordActivity(signal));
  }
}, { immediate: true });
const nav = [
  { path: 'dashboard', icon: 'overview', subtitle: '掌握近期风险' },
  { path: 'domains', icon: 'domain', subtitle: '' },
  { path: 'servers', icon: 'server', subtitle: '' },
  { path: 'ssl-monitors', icon: 'ssl', subtitle: '' },
  { path: 'groups', icon: 'groups', subtitle: '' },
  { path: 'tools', icon: 'tools', subtitle: '' },
  { path: 'activity', icon: 'logs', subtitle: '' },
  { path: 'system-status', icon: 'activity', subtitle: '' },
  { path: 'settings', icon: 'settings', subtitle: '' },
];
async function retryStartup() {
  await ensureSession();
  if (!startupError.value) await router.replace(location.pathname + location.search);
}
async function navigate(path: string) {
  const failure = await router.push('/' + path);
  if (!failure || isNavigationFailure(failure, NavigationFailureType.duplicated)) {
    mobileOpen.value = false;
  }
}
async function openAccountSettings() {
  const section = route.name === 'settings' ? document.getElementById('account-settings') : null;
  if (section) {
    section.scrollIntoView({ block: 'start' });
    section.focus({ preventScroll: true });
    return;
  }
  await router.push({ name: 'settings', query: { section: 'account' } });
}
async function logout() {
  if (busy.value) return;
  busy.value = true;
  try {
    await ElMessageBox.confirm(
      dirty.value
        ? '还有未保存的修改，退出后将丢失。确定退出登录吗？'
        : '确定退出登录吗？',
      '退出登录',
      { confirmButtonText: '退出登录', cancelButtonText: '取消', type: 'warning' },
    );
    const returnPath = route.fullPath;
    await api.logout();
    session.value = null;
    mobileOpen.value = false;
    await router.replace(loginLocation(returnPath));
  } catch (e) {
    if (e === 'cancel' || e === 'close') return;
    ElMessage.error(readableError(e));
  } finally {
    busy.value = false;
    await nextTick();
    if (session.value) accountMenu.value?.focus();
  }
}
function beforeUnload(e: BeforeUnloadEvent) {
  if (dirty.value) {
    e.preventDefault();
    e.returnValue = '';
  }
}
api.onExpired = (reason) => {
  const returnPath = route.fullPath;
  session.value = null;
  void router.replace(loginLocation(returnPath));
  if (reason === 'password') ElMessage.success('密码已更新，请使用新密码登录');
  else ElMessage.warning('登录已过期，请重新登录');
};
onMounted(() => {
  window.addEventListener('beforeunload', beforeUnload);
});
onBeforeUnmount(() => {
  stopSessionActivity?.();
  clearTimeout(startupTimer);
  api.onExpired = undefined;
  window.removeEventListener('beforeunload', beforeUnload);
});
</script>
<template>
  <el-config-provider :locale="zhCn">
    <div v-if="startupError" class="startup-error">
      <PageState :error="startupError" @retry="retryStartup" />
    </div>
    <div v-else-if="initializing" class="app-startup" aria-busy="true">
      <div v-if="showStartupProgress" class="startup-progress" role="status" aria-label="正在检查登录状态" />
    </div>
    <RouterView v-else-if="route.name === 'login'" />
    <div v-else-if="session" class="app-shell" :class="{ 'sidebar-collapsed': sidebarCollapsed }">
      <div
        v-if="mobileOpen"
        class="sidebar-backdrop"
        @click="mobileOpen = false"
      />
      <aside class="sidebar" :class="{ open: mobileOpen }">
        <button
          class="brand brand-button"
          aria-label="到期台账首页"
          title="返回概览"
          @click="navigate('dashboard')"
        >
          <span class="brand-mark"><Icon name="calendar" :size="25" /></span
          ><span class="brand-copy"><strong>到期台账</strong><small>InfraExpiry</small></span>
        </button>
        <nav id="primary-navigation" aria-label="主导航">
          <button
            v-for="item in nav"
            :key="item.path"
            class="nav-item"
            :class="{ active: pageName === item.path }"
            :aria-current="pageName === item.path ? 'page' : undefined"
            :aria-label="routeNames[item.path]"
            :title="routeNames[item.path]"
            @click="navigate(item.path)"
          >
            <Icon :name="item.icon" /><span class="nav-text">{{ routeNames[item.path] }}</span>
          </button>
        </nav>
        <ProjectVersion />
      </aside>
      <div class="workspace">
        <header class="topbar">
          <div class="breadcrumb">
            <button
              class="icon-button sidebar-toggle"
              :aria-label="sidebarCollapsed ? '展开菜单' : '折叠菜单'"
              :title="sidebarCollapsed ? '展开菜单' : '折叠菜单'"
              :aria-expanded="!sidebarCollapsed"
              aria-controls="primary-navigation"
              @click="toggleSidebar"
            >
              <Icon :name="sidebarCollapsed ? 'sidebar-expand' : 'sidebar-collapse'" />
            </button>
            <button
              class="icon-button menu-toggle"
              aria-label="打开导航"
              @click="mobileOpen = true"
            >
              <Icon name="menu" /></button
            ><span>我的台账</span><Icon name="arrow" :size="13" /><strong>{{
              routeNames[pageName]
            }}</strong>
          </div>
          <div class="topbar-actions">
            <div class="topbar-date">
              <Icon name="calendar" :size="16" /><span>{{
                new Intl.DateTimeFormat('zh-CN', {
                  month: 'long',
                  day: 'numeric',
                  weekday: 'short',
                  timeZone: timezone,
                }).format(new Date())
              }}</span>
            </div>
            <a class="icon-button github-link" href="https://github.com/mengdebiao/infra-expiry"
              target="_blank" rel="noopener noreferrer" aria-label="打开 GitHub 项目（新标签页）" title="GitHub 项目">
              <Icon name="github" />
            </a>
            <ThemeSelect />
            <AccountMenu ref="accountMenu" :username="session.user.username" :disabled="busy" @settings="openAccountSettings" @logout="logout" />
          </div>
        </header>
        <main class="page-content">
          <RouterView :key="route.path" />
        </main>
        <footer class="workspace-footer">
          InfraExpiry <span>·</span> 到期台账
        </footer>
      </div>
    </div>
  </el-config-provider>
</template>
