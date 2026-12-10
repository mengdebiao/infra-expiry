import { defineAsyncComponent, h } from 'vue';
import { createRouter, createWebHistory } from 'vue-router';
import type { RouteRecordRaw } from 'vue-router';
import { confirmDiscard, routeNames } from './state.ts';
import { ensureSession, session, startupError } from './auth.ts';
import PageState from './components/PageState.vue';
import LoginPage from './pages/LoginPage.vue';

export function safeReturnPath(value: unknown): string {
  if (typeof value !== 'string' || !value.startsWith('/') || value.startsWith('//') || /[\\\u0000-\u001f\u007f]/.test(value)) {
    return '/dashboard';
  }
  const url = new URL(value, location.origin);
  // Static business routes use Vue Router's default case-insensitive matching
  // and optional trailing slash. Validate the same paths without prototype keys.
  const match = /^\/([^/]+)\/?$/.exec(url.pathname);
  if (url.origin !== location.origin || url.hash || !match || !Object.hasOwn(routeNames, match[1]!.toLowerCase())) return '/dashboard';
  return url.pathname + url.search;
}
export function loginLocation(path: string) {
  return { name: 'login', query: { redirect: safeReturnPath(path) } };
}

function lazyPage(loader: () => Promise<any>) {
  return defineAsyncComponent({
    loader,
    delay: 150,
    timeout: 30000,
    loadingComponent: { render: () => h(PageState, { loading: true }) },
    errorComponent: {
      render: () => h('div', { class: 'page-state error-state', role: 'alert' }, [
        h('h3', '页面暂时无法加载'),
        h('p', '请检查网络后重新加载。'),
        h('button', { class: 'text-link', onClick: () => location.reload() }, '重新加载'),
      ]),
    },
  });
}

const AssetsPage = lazyPage(() => import('./pages/AssetsPage.vue'));
const routes: RouteRecordRaw[] = [
  { path: '/login', name: 'login', component: LoginPage },
  { path: '/', redirect: '/dashboard' },
  { path: '/dashboard', name: 'dashboard', component: lazyPage(() => import('./pages/DashboardPage.vue')) },
  ...(['domains', 'servers', 'ssl-monitors'] as const).map(kind => ({
    path: `/${kind}`,
    name: kind,
    component: AssetsPage,
    props: (route: { query: Record<string, unknown> }) => ({
      kind,
      initialStatus: typeof route.query.status === 'string' ? route.query.status : '',
      initialId: typeof route.query.id === 'string' && /^\d+$/.test(route.query.id)
        ? Number(route.query.id) || undefined : undefined,
    }),
  })),
  { path: '/groups', name: 'groups', component: lazyPage(() => import('./pages/GroupsPage.vue')) },
  { path: '/tools', name: 'tools', component: lazyPage(() => import('./pages/ToolsPage.vue')) },
  {
    path: '/activity', name: 'activity', component: lazyPage(() => import('./pages/ActivityPage.vue')),
    props: route => ({ initialTab: typeof route.query.tab === 'string' ? route.query.tab : 'jobs' }),
  },
  { path: '/settings', name: 'settings', component: lazyPage(() => import('./pages/SettingsPage.vue')) },
  { path: '/system-status', name: 'system-status', component: lazyPage(() => import('./pages/SystemStatusPage.vue')) },
  { path: '/:pathMatch(.*)*', redirect: '/dashboard' },
];

export function createAppRouter() {
  const router = createRouter({ history: createWebHistory(), routes });
  router.beforeEach(async (to, from) => {
    await ensureSession();
    if (startupError.value) return false;
    if (!session.value && to.name !== 'login') return loginLocation(to.fullPath);
    if (session.value && to.name === 'login') return safeReturnPath(to.query.redirect);
    if (session.value && from.name && from.name !== 'login' && to.fullPath !== from.fullPath) {
      return confirmDiscard();
    }
    return true;
  });
  return router;
}
