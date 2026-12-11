import type {
  Asset,
  ManagementAction,
  ProviderPresets,
  Automation,
  RuntimeDiagnostics,
  SystemStatus,
  Dashboard,
  Group,
  Job,
  Notifications,
  Page,
  Preferences,
  Query,
  Renewal,
  RenewalResource,
  RenewalCreate,
  RenewalFields,
  ExpiryCorrection,
  Resource,
  Session,
} from './types.ts';
export class ApiError extends Error {
  status: number;
  outcomeUncertain: boolean;
  constructor(
    message: string,
    status: number,
    outcomeUncertain = status === 0 || status >= 500,
  ) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.outcomeUncertain = outcomeUncertain;
  }
}
export function createClient(base = '/api/v1', timeoutMs = 30000) {
  let presetsRequest: Promise<ProviderPresets> | undefined;
  let pendingActivity: AbortController | undefined;
  const client = {
    session: null as Session | null,
    onExpired: undefined as ((reason?: 'password') => void) | undefined,
    async request<T>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal): Promise<T> {
      const requestSession = client.session;
      const headers: Record<string, string> = { Accept: 'application/json' };
      if (body !== undefined) headers['Content-Type'] = 'application/json';
      if (method !== 'GET' && client.session)
        headers['X-CSRF-Token'] = client.session.csrf_token;
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), timeoutMs);
      try {
        const response = await fetch(`${base}${path}`, {
          signal: signal ? AbortSignal.any([controller.signal, signal]) : controller.signal,
          method,
          headers,
          credentials: 'same-origin',
          body: body === undefined ? undefined : JSON.stringify(body),
        });
        if (response.status === 401 && path === '/auth/password') {
          // A wrong current password shares HTTP 401 with an expired session.
          // Verify the session before choosing validation feedback or logout.
          await client.request<Session>('/auth/me');
          throw new ApiError('当前密码不正确', 401);
        }
        if (response.status === 401 && path !== '/auth/login' && client.session === requestSession) {
          const hadSession = !!client.session;
          client.session = null;
          if (hadSession) client.onExpired?.();
        }
        let payload: {
          data?: T;
          detail?: string;
          title?: string;
          message?: string;
          errors?: { message?: string }[];
        } = {};
        if (response.status !== 204) {
          try {
            payload = await response.json();
          } catch (e) {
            if (controller.signal.aborted) throw e;
            throw new ApiError(
              response.status === 401
                ? '登录已过期，请重新登录'
                : response.ok
                  ? '服务返回了无法读取的结果'
                  : `服务暂时不可用（${response.status}）`,
              response.status,
              response.ok || response.status >= 500,
            );
          }
        }
        if (!response.ok) {
          const resource = /^\/(domains|servers|groups|ssl-monitors)(?:\/\d+)?$/.exec(path)?.[1];
          if (response.status === 409 && resource && (method === 'POST' || method === 'PATCH') && payload.detail === 'Resource already exists') {
            const name = ({ domains: '域名', servers: '服务器', groups: '分组', 'ssl-monitors': '证书监测' } as Record<string, string>)[resource];
            throw new ApiError(`${name}已存在，请在列表中查找并编辑已有记录`, 409);
          }
          const detail =
            payload.detail ||
            payload.message ||
            payload.errors
              ?.map((e) => e.message)
              .filter(Boolean)
              .join('；') ||
            payload.title;
          throw new ApiError(
            detail ||
              (response.status === 401
                ? '登录已过期，请重新登录'
                : `操作未完成（${response.status}）`),
            response.status,
          );
        }
        return payload.data as T;
      } catch (e) {
        if (e instanceof ApiError) throw e;
        throw new ApiError(
          controller.signal.aborted
            ? '请求超时，请稍后重试'
            : '无法连接服务，请检查网络后重试',
          0,
        );
      } finally {
        clearTimeout(timeout);
      }
    },
    async restore() {
      try {
        client.session = await client.request<Session>('/auth/me');
        return client.session;
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          client.session = null;
          return null;
        }
        throw e;
      }
    },
    async login(username: string, password: string) {
      pendingActivity?.abort();
      client.session = await client.request<Session>('/auth/login', 'POST', {
        username,
        password,
      });
      return client.session;
    },
    async recordActivity(signal?: AbortSignal) {
      const current = client.session;
      if (!current || signal?.aborted) return;
      pendingActivity?.abort();
      const controller = new AbortController();
      pendingActivity = controller;
      try {
        const renewed = await client.request<Session>('/auth/activity', 'POST', {},
          signal ? AbortSignal.any([signal, controller.signal]) : controller.signal);
        // A late response must not restore a logout or overwrite a newer login.
        if (!controller.signal.aborted && client.session === current && Date.parse(renewed.expires) >= Date.parse(current.expires))
          Object.assign(current, renewed);
      } finally {
        if (pendingActivity === controller) pendingActivity = undefined;
      }
    },
    async logout() {
      pendingActivity?.abort();
      await client.request('/auth/logout', 'POST', {});
      client.session = null;
    },
    async changePassword(current_password: string, new_password: string) {
      pendingActivity?.abort();
      await client.request('/auth/password', 'POST', {
        current_password,
        new_password,
      });
      client.session = null;
      client.onExpired?.('password');
    },
    list<T = Asset>(resource: string, query: Query = {}) {
      const params = new URLSearchParams();
      Object.entries(query).forEach(([key, value]) => {
        if (value !== '' && value !== null && value !== undefined)
          params.set(key, String(value));
      });
      return client.request<Page<T>>(
        `/${resource}${params.size ? '?' + params : ''}`,
      );
    },
    detail<T = Asset>(resource: Resource, id: number) {
      return client.request<T>(`/${resource}/${id}`);
    },
    save<T = Asset>(
      resource: Resource,
      id: number | undefined,
      payload: unknown,
    ) {
      return client.request<T>(
        `/${resource}${id ? '/' + id : ''}`,
        id ? 'PATCH' : 'POST',
        payload,
      );
    },
    remove(resource: Resource, id: number) {
      return client.request(`/${resource}/${id}`, 'DELETE');
    },
    batchDelete(resource: Resource, ids: number[]) {
      return client.request(`/${resource}/batch-delete`, 'POST', { ids });
    },
    batchUpdate(
      resource: 'domains' | 'ssl-monitors',
      ids: number[],
      patch: unknown,
    ) {
      return client.request(`/${resource}/batch-update`, 'POST', {
        ids,
        ...(patch as object),
      });
    },
    check(resource: 'domains' | 'ssl-monitors', ids: number[]) {
      return client.request<{ jobs: Job[] }>(
        `/${resource}${ids.length === 1 ? '/' + ids[0] : ''}/check`,
        'POST',
        ids.length === 1 ? {} : { ids },
      );
    },
    renew(resource: RenewalResource, id: number, payload: RenewalCreate) {
      return client.request<Renewal>(`/${resource}/${id}/renewals`, 'POST', payload);
    },
    renewals(resource: RenewalResource, id: number, page = 1, size = 20) {
      return client.request<Page<Renewal>>(`/${resource}/${id}/renewals?page=${page}&size=${size}`);
    },
    updateRenewal(resource: RenewalResource, id: number, renewalID: number, payload: Partial<RenewalFields>) {
      return client.request<Renewal>(`/${resource}/${id}/renewals/${renewalID}`, 'PATCH', payload);
    },
    deleteRenewal(resource: RenewalResource, id: number, renewalID: number) {
      return client.request<{ok: boolean}>(`/${resource}/${id}/renewals/${renewalID}`, 'DELETE');
    },
    correctExpiry(resource: RenewalResource, id: number, payload: ExpiryCorrection) {
      return client.request<Asset>(`/${resource}/${id}/expiry-correction`, 'POST', payload);
    },
    providerPresets() {
      presetsRequest ??= client.request<ProviderPresets>('/provider-presets').catch(error => {
        presetsRequest = undefined;
        throw error;
      });
      return presetsRequest;
    },
    manage(resource: RenewalResource, id: number, action: ManagementAction) {
      return client.request<Asset>(`/${resource}/${id}/management`, 'POST', { action });
    },
    dashboard() {
      return client.request<Dashboard>('/dashboard');
    },
    preferences() {
      return client.request<Preferences>('/settings/preferences');
    },
    notifications() {
      return client.request<Notifications>('/settings/notifications');
    },
    automation() {
      return client.request<Automation>('/settings/automation');
    },
    version() {
      return client.request<{ version: string }>('/system/version');
    },
    diagnostics() {
      return client.request<RuntimeDiagnostics>('/system/diagnostics');
    },
    systemStatus() {
      return client.request<SystemStatus>('/system/status');
    },
    updateSettings<T = Preferences>(
      section: 'preferences' | 'notifications',
      payload: unknown,
    ) {
      return client.request<T>(`/settings/${section}`, 'PATCH', payload);
    },
    testNotification() {
      return client.request<{ jobs: Job[] }>('/notifications/test', 'POST', {});
    },
    job(id: number) {
      return client.request<Job>(`/jobs/${id}`);
    },
    cancelJob(id: number) {
      return client.request<{ ok: boolean }>(`/jobs/${id}/cancel`, 'POST', {});
    },
    retryDelivery(id: number) {
      return client.request<{ jobs: Job[] }>(
        `/notifications/deliveries/${id}/retry`,
        'POST',
        {},
      );
    },
    tool(kind: 'domain' | 'ssl' | 'dns', payload: unknown) {
      return client.request<Record<string, unknown>>(
        `/tools/${kind}`,
        'POST',
        payload,
      );
    },
    async groups() {
      const all: Group[] = [];
      let page = 1;
      while (true) {
        const result = await client.list<Group>('groups', {
          page,
          size: 100,
          sort: 'name',
          order: 'asc',
        });
        all.push(...result.list);
        if (all.length >= result.total || !result.list.length) return all;
        page++;
      }
    },
  };
  return client;
}
export const api = createClient();
export type Client = ReturnType<typeof createClient>;
