export type AssetKind = 'domains' | 'ssl-monitors' | 'servers';
export type ManagementStatus = 'active' | 'retiring' | 'archived';
export type ManagementFilter = 'current' | ManagementStatus | 'all';
export type ManagementAction = 'retire' | 'archive' | 'restore';
export interface ProviderPreset { name: string; url: string }
export interface ProviderPresets { domains: ProviderPreset[]; servers: ProviderPreset[] }
export type Resource = AssetKind | 'groups';
export type ExpiryStatus =
  'unknown' | 'normal' | 'expiring' | 'due_today' | 'expired';
export interface Session {
  user: { username: string };
  expires: string;
  absolute_expires: string;
  csrf_token: string;
}
export interface Page<T> {
  list: T[];
  total: number;
  page: number;
  size: number;
}
export interface Query {
  page?: number;
  size?: number;
  keyword?: string;
  group_id?: number | null;
  status?: string;
  provider?: string;
  management_status?: ManagementFilter;
  region?: string;
  sort?: string;
  order?: string;
  category?: string;
  outcome?: string;
  state?: string;
  kind?: string;
}
export interface Disk {
  size: string | null;
  unit: string;
  type: string;
}
export interface Configuration {
  cpu_count: number | null;
  cpu_kind: string;
  memory_size: string | null;
  memory_unit: string;
  disks: Disk[];
  bandwidth_size: string | null;
  bandwidth_unit: string;
  bandwidth_kind: string;
  traffic_mode: string;
  traffic_size: string | null;
  traffic_unit: string;
  notes: string;
}
export interface Asset {
  id: number;
  name?: string;
  host?: string;
  port?: number;
  protocol?: string;
  alias?: string;
  group_id: number | null;
  registered_on?: string | null;
  expires_on?: string | null;
  not_before?: string | null;
  not_after?: string | null;
  purchased_on?: string | null;
  expiry_mode?: 'manual' | 'automatic';
  tags?: string[];
  notes?: string;
  auto_check?: boolean;
  reminder_enabled: boolean;
  remind_days: number | null;
  effective_remind_days: number;
  detected_registered_on?: string | null;
  detected_expires_on?: string | null;
  detected_not_before?: string | null;
  detected_not_after?: string | null;
  expiry_source?: 'manual' | 'renewal' | 'detected' | null;
  expiry_verification?: 'unknown' | 'pending' | 'matched' | 'conflict';
  effective_not_after?: string | null;
  remaining_days: number | null;
  status: ExpiryStatus;
  last_checked_at?: string | null;
  last_check_status?: string | null;
  last_check_error?: string | null;
  provider?: string;
  // Management fields are present on domain/server responses; SSL has none.
  management_url?: string;
  effective_management_url?: string;
  management_status?: ManagementStatus;
  provider_resource_id?: string;
  ip?: string;
  region?: string;
  configuration?: Configuration;
  renewal_price?: string | null;
  currency?: string;
  created_at?: string;
  updated_at?: string;
}
export interface AssetDraft {
  name: string;
  host: string;
  port: number | string;
  protocol: string;
  alias: string;
  group_id: number | null;
  registered_on: string | null;
  expires_on: string | null;
  not_before: string | null;
  not_after: string | null;
  purchased_on: string | null;
  expiry_mode?: 'manual' | 'automatic';
  tags: string[];
  notes: string;
  auto_check: boolean;
  reminder_enabled: boolean;
  remind_days: number | null;
  provider: string;
  management_url: string;
  provider_resource_id: string;
  ip: string;
  region: string;
  configuration: Configuration;
  renewal_price: string | null;
  currency: string;
}
export interface Group {
  id: number;
  name: string;
  notes: string;
  created_at?: string;
  updated_at?: string;
}
export type RenewalResource = 'domains' | 'servers';
export type RenewalMode = 'record' | 'history';
export interface RenewalFields {
  renewed_on: string | null;
  previous_expires_on: string | null;
  expires_on: string;
  price: string | null;
  currency: string;
  notes: string;
}
export interface RenewalCreate extends RenewalFields {
  request_key: string;
  mode: RenewalMode;
  renewed_on: string;
}
export interface Renewal extends RenewalFields {
  id: number;
  domain_id?: number;
  server_id?: number;
  created_at: string;
  updated_at: string;
}
export interface ExpiryCorrection {
  expires_on: string;
  expected_expires_on: string | null;
  source: 'manual' | 'detected';
  notes: string;
}
export interface Preferences {
  default_remind_days: number;
  check_interval_hours: number;
  reminder_time: string;
  timezone?: string;
}
export interface Notifications {
  enabled: boolean;
  bark_server: string;
  bark_key_configured: boolean;
}
export interface Automation {
  next_check_at: string | null;
  next_reminder_at: string | null;
  running: boolean;
}
export type SystemHealthState = 'healthy' | 'warning' | 'unknown' | 'disabled';
export interface SystemComponentStatus {
  code: 'scheduler' | 'worker' | 'bark';
  state: SystemHealthState;
  title: string;
  message: string;
  since: string | null;
  last_success_at: string | null;
  last_error_at: string | null;
  recovered_at: string | null;
  action: string;
}
export interface SystemStatus {
  state: Exclude<SystemHealthState, 'disabled'>;
  timestamp: string;
  valid_for_seconds: number;
  components: SystemComponentStatus[];
  next_check_at: string | null;
  next_reminder_at: string | null;
}
export interface RuntimeDiagnostics {
  status: SystemStatus;
  timestamp: string;
  uptime_seconds: number;
  http: {
    method: string;
    route: string;
    requests: number;
    client_errors: number;
    server_errors: number;
    mean_ms: number;
    max_ms: number;
    duration_buckets: number[];
  }[];
  duration_bucket_upper_ms: number[];
  database: {
    max_open_connections: number;
    open_connections: number;
    in_use: number;
    idle: number;
    wait_count: number;
    wait_duration_ms: number;
  };
  go_runtime: {
    heap_alloc_bytes: number;
    heap_in_use_bytes: number;
    goroutines: number;
    gc_cycles: number;
    memory_limit_bytes: number;
  };
  automation: {
    running: boolean;
    workers: number;
    capacity: number;
    pending: number;
    active: number;
    ready: number;
    retry_waiting: number;
    oldest_wait_seconds: number;
    oldest_ready_seconds: number;
    last_progress_at: string | null;
    scheduler: { last_attempt_at: string | null; stale_after_seconds: number };
    worker: { last_attempt_at: string | null; stale_after_seconds: number; unresponsive_workers: number };
    notification: { enabled: boolean; configured: boolean; last_attempt_at: string | null; last_result: 'succeeded' | 'failed' | null };
    worker_errors: number;
    scheduler_errors: number;
    last_error_at: string;
    execution_attempts: number;
    mean_attempt_ms: number;
    max_attempt_ms: number;
    outcomes: { succeeded: number; failed: number; cancelled: number; pending: number };
  };
}
export interface Job {
  id: number;
  kind: string;
  resource_type: string;
  resource_id: number | null;
  state: string;
  attempt: number;
  available_at: string;
  created_at: string;
  updated_at: string;
  error_code: string;
}
export interface Delivery {
  id: number;
  state: string;
  error_code?: string;
  attempt: number;
  created_at: string;
  sent_at?: string | null;
  job_id?: number;
}
export interface Event {
  id: number;
  category: string;
  action: string;
  resource_type: string;
  resource_id: number | null;
  message: string;
  outcome: string;
  source: 'request' | 'system' | null;
  client_ip: string | null;
  created_at: string;
}
export interface Counts {
  total: number;
  unknown: number;
  normal: number;
  expiring: number;
  due_today: number;
  expired: number;
}
export interface Attention {
  resource_type: string;
  id: number;
  name: string;
  status: ExpiryStatus;
  effective_expiry: string | null;
  remaining_days: number | null;
}
export interface Dashboard {
  domains: Counts;
  ssl_monitors: Counts;
  servers: Counts;
  attention: Attention[];
  checks_failed: number;
  notifications_failed: number;
}
