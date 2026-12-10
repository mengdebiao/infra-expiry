<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import { ElMessage, ElMessageBox } from 'element-plus';
import { api } from '../api.ts';
import {
  prepareNotifications,
  preparePassword,
  preparePreferences,
  setDisplayTimezone,
  timestamp,
} from '../forms.ts';
import type { BarkKeyAction } from '../forms.ts';
import { useNavigation, readableError, useDirty } from '../state.ts';
import type { Automation, Job, Notifications, Preferences } from '../types.ts';
import Icon from '../components/Icon.vue';
import PageState from '../components/PageState.vue';
import StatusBadge from '../components/StatusBadge.vue';
const go = useNavigation();
const route = useRoute();
const accountPanel = ref<HTMLElement>(), notificationPanel = ref<HTMLElement>();
const preferences = ref<Preferences>({
  default_remind_days: 30,
  check_interval_hours: 24,
  reminder_time: '09:00',
});
const notifications = ref({
  enabled: false,
  bark_server: 'https://api.day.app',
  bark_device_key: '',
});
const configured = ref(false),
  keyAction = ref<BarkKeyAction>('keep');
const automation = ref<Automation | null>(null),
  automationError = ref('');
const refreshingRuntime = ref(false);
const loading = ref(true),
  error = ref(''),
  savingPreferences = ref(false),
  savingNotifications = ref(false),
  savingPassword = ref(false);
const preferenceError = ref(''),
  notificationError = ref(''),
  passwordError = ref('');
const password = ref({
  current_password: '',
  new_password: '',
  confirm_password: '',
});
watch([() => route.query.section, loading], ([section, pending]) => {
  if (!pending && !error.value) {
    const target=section==='account'?accountPanel.value:section==='notifications'?notificationPanel.value:undefined;
    target?.scrollIntoView({block:'start'});
    target?.focus({preventScroll:true});
  }
}, { flush: 'post' });
const testing = ref(false),
  testJob = ref<Job | null>(null),
  testError = ref('');
const { changed: preferencesChanged, markClean: cleanPreferences } = useDirty(
  () => preferences.value,
);
const { changed: notificationsChanged, markClean: cleanNotifications } =
  useDirty(() => ({ ...notifications.value, keyAction: keyAction.value }));
const { markClean: cleanPassword } = useDirty(() => password.value);
const keyStatus = computed(() =>
  configured.value ? '设备 Key 已配置' : '尚未配置设备 Key',
);
let timer: ReturnType<typeof setInterval> | undefined,
  alive = true;
async function loadAutomation() {
  try {
    const value = await api.automation();
    if (alive) {
      automation.value = value;
      automationError.value = '';
    }
  } catch (e) {
    if (alive) automationError.value = readableError(e);
  }
}
async function refreshRuntime() {
  if (refreshingRuntime.value) return;
  refreshingRuntime.value = true;
  try {
    await loadAutomation();
  } finally {
    if (alive) refreshingRuntime.value = false;
  }
}
async function load() {
  loading.value = true;
  error.value = '';
  try {
    const [prefs, notify] = await Promise.all([
      api.preferences(),
      api.notifications(),
    ]);
    if (!alive) return;
    preferences.value = prefs;
    setDisplayTimezone(prefs.timezone || 'Asia/Shanghai');
    notifications.value = {
      enabled: notify.enabled,
      bark_server: notify.bark_server,
      bark_device_key: '',
    };
    configured.value = notify.bark_key_configured;
    keyAction.value = 'keep';
    cleanPreferences();
    cleanNotifications();
    void loadAutomation();
  } catch (e) {
    if (alive) error.value = readableError(e);
  } finally {
    if (alive) loading.value = false;
  }
}
async function savePreferences() {
  if (savingPreferences.value) return;
  preferenceError.value = '';
  savingPreferences.value = true;
  try {
    preferences.value = await api.updateSettings<Preferences>(
      'preferences',
      preparePreferences(preferences.value),
    );
    cleanPreferences();
    ElMessage.success('提醒与检测偏好已保存');
    await loadAutomation();
  } catch (e) {
    preferenceError.value = readableError(e);
  } finally {
    savingPreferences.value = false;
  }
}
async function saveNotifications() {
  if (savingNotifications.value) return;
  notificationError.value = '';
  if (keyAction.value === 'clear' && configured.value) {
    try {
      await ElMessageBox.confirm(
        '清除设备 Key 后将无法发送通知，确定清除吗？',
        '清除设备 Key',
        {
          confirmButtonText: '清除',
          cancelButtonText: '取消',
          type: 'warning',
        },
      );
    } catch {
      return;
    }
  }
  savingNotifications.value = true;
  try {
    const saved = await api.updateSettings<Notifications>(
      'notifications',
      prepareNotifications(notifications.value, keyAction.value),
    );
    notifications.value = {
      enabled: saved.enabled,
      bark_server: saved.bark_server,
      bark_device_key: '',
    };
    configured.value = saved.bark_key_configured;
    keyAction.value = 'keep';
    cleanNotifications();
    testJob.value = null;
    ElMessage.success('Bark 通知设置已保存');
  } catch (e) {
    notificationError.value = readableError(e);
  } finally {
    savingNotifications.value = false;
  }
}
async function pollTest() {
  if (!testJob.value || !['pending', 'running'].includes(testJob.value.state))
    return;
  try {
    const result = await api.job(testJob.value.id);
    if (alive) {
      testJob.value = result;
      testError.value = '';
    }
  } catch (e) {
    if (alive) testError.value = readableError(e);
  }
}
async function testNotification() {
  testError.value = '';
  testing.value = true;
  testJob.value = null;
  try {
    const result = await api.testNotification();
    testJob.value = result.jobs[0] || null;
    if (!testJob.value) throw new Error('无法读取通知测试任务');
    ElMessage.success('测试通知已加入队列，请查看实际发送结果');
  } catch (e) {
    testError.value = readableError(e);
  } finally {
    testing.value = false;
  }
}
async function savePassword() {
  if (savingPassword.value) return;
  passwordError.value = '';
  savingPassword.value = true;
  try {
    const payload = preparePassword(password.value);
    await api.changePassword(payload.current_password, payload.new_password);
    password.value = {
      current_password: '',
      new_password: '',
      confirm_password: '',
    };
    cleanPassword();
  } catch (e) {
    passwordError.value = readableError(e);
  } finally {
    savingPassword.value = false;
  }
}
onMounted(() => {
  load();
  timer = setInterval(() => {
    if (document.visibilityState === 'visible') {
      pollTest();
      if (!loading.value && !error.value) loadAutomation();
    }
  }, 7000);
});
onBeforeUnmount(() => {
  alive = false;
  if (timer) clearInterval(timer);
  password.value = {
    current_password: '',
    new_password: '',
    confirm_password: '',
  };
  notifications.value.bark_device_key = '';
});
</script>
<template>
  <div class="page-heading">
    <div>
      <span class="eyebrow">SYSTEM SETTINGS</span>
      <h1>系统设置</h1>
      <p>按你的节奏检查，让提醒在合适的时间到达。</p>
    </div>
  </div>
  <PageState
    v-if="loading || error"
    :loading="loading"
    :error="error"
    @retry="load"
  />
  <div v-else class="settings-layout">
    <section class="panel settings-panel">
      <div class="section-heading">
        <div class="section-icon-heading">
          <span class="asset-icon"><Icon name="calendar" /></span>
          <div>
            <h2>提醒与自动检测</h2>
            <p>每项资产可单独设置提醒天数。</p>
          </div>
        </div>
      </div>
      <el-alert
        v-if="preferenceError"
        :title="preferenceError"
        type="error"
        :closable="false"
        show-icon
      />
      <el-form
        label-position="top"
        :disabled="savingPreferences"
        @submit.prevent="savePreferences"
        ><div class="form-grid">
          <el-form-item label="默认提前提醒"
            ><el-input-number
              v-model="preferences.default_remind_days"
              :min="0"
              :max="3650"
              :precision="0"
              controls-position="right"
            /><span class="unit-note">天</span></el-form-item
          ><el-form-item label="自动检测间隔"
            ><el-input-number
              v-model="preferences.check_interval_hours"
              :min="1"
              :max="720"
              :precision="0"
              controls-position="right"
            /><span class="unit-note">小时</span></el-form-item
          ><el-form-item label="每日提醒时间"
            ><el-time-select
              v-model="preferences.reminder_time"
              start="00:00"
              end="23:59"
              step="00:01"
              placeholder="选择时间" /></el-form-item
          ><el-form-item label="业务时区"
            ><div class="readonly-field">
              {{ preferences.timezone || 'Asia/Shanghai'
              }}<small>在部署配置中设置</small>
            </div></el-form-item
          >
        </div>
        <p class="field-note">
          自动检测仅检查开启自动检测的域名和证书。到期提醒按资产分别发送。
        </p>
        <div class="settings-actions">
          <el-button
            type="primary"
            native-type="submit"
            :loading="savingPreferences"
            :disabled="!preferencesChanged"
            >保存偏好</el-button
          >
        </div></el-form
      >
    </section>
    <section id="notification-settings" ref="notificationPanel" class="panel settings-panel" tabindex="-1" aria-label="Bark 通知配置">
      <div class="section-heading">
        <div class="section-icon-heading">
          <span class="asset-icon"><Icon name="mail" /></span>
          <div>
            <h2>Bark 通知</h2>
            <p>将到期提醒发送到你的设备。</p>
          </div>
        </div>
        <span class="count-chip" :class="{ configured }">{{ keyStatus }}</span>
      </div>
      <el-alert
        v-if="notificationError"
        :title="notificationError"
        type="error"
        :closable="false"
        show-icon
      />
      <el-form
        label-position="top"
        :disabled="savingNotifications"
        @submit.prevent="saveNotifications"
        ><div class="switch-field">
          <div>
            <strong>启用 Bark 通知</strong>
            <p>保存配置后生效。</p>
          </div>
          <el-switch v-model="notifications.enabled" />
        </div>
        <el-form-item label="Bark 服务地址"
          ><el-input
            v-model="notifications.bark_server"
            placeholder="https://api.day.app"
            clearable /></el-form-item
        ><el-form-item label="设备 Key"
          ><el-radio-group v-model="keyAction" class="key-actions"
            ><el-radio value="keep">保留当前配置</el-radio
            ><el-radio value="replace">填写新 Key</el-radio
            ><el-radio value="clear">清除 Key</el-radio></el-radio-group
          ><el-input
            v-if="keyAction === 'replace'"
            v-model="notifications.bark_device_key"
            type="password"
            show-password
            clearable
            autocomplete="off"
            placeholder="从 Bark App 复制设备 Key"
          />
          <p class="field-note">
            {{
              keyAction === 'keep'
                ? keyStatus + '，保存时不会覆盖。'
                : keyAction === 'clear'
                  ? '保存后将清除设备 Key。'
                  : '设备 Key 保存后不再显示，发送记录也不会包含它。'
            }}
          </p></el-form-item
        >
        <div class="settings-actions">
          <el-button
            type="primary"
            native-type="submit"
            :loading="savingNotifications"
            :disabled="!notificationsChanged"
            >保存通知设置</el-button
          ><el-button
            :loading="testing"
            :disabled="
              notificationsChanged || !configured || !notifications.enabled
            "
            @click="testNotification"
            >发送测试通知</el-button
          >
        </div></el-form
      >
      <div v-if="testJob || testError" class="test-notification-result">
        <el-alert
          v-if="testError"
          :title="testError"
          type="error"
          :closable="false"
          show-icon
        /><template v-if="testJob"
          ><div>
            <strong>测试任务 #{{ testJob.id }}</strong
            ><StatusBadge :status="testJob.state" job />
          </div>
          <p v-if="testJob.state === 'succeeded'" class="success-text">
            Bark 服务已确认发送成功。
          </p>
          <p v-else-if="testJob.state === 'failed'" class="error-text">
            发送失败：{{ testJob.error_code || '请查看通知记录' }}
          </p>
          <p v-else-if="testJob.state === 'cancelled'" class="muted">
            测试已取消。
          </p>
          <p v-else class="muted">测试已入队，正在等待实际发送结果。</p>
          <el-button text type="primary" @click="go('activity?tab=deliveries')"
            >查看通知记录</el-button
          ></template
        >
      </div>
    </section>
    <section class="panel settings-panel automation-panel">
      <div class="section-heading">
        <div class="section-icon-heading">
          <span class="asset-icon"><Icon name="clock" /></span>
          <div>
            <h2>运行安排</h2>
            <p>时间按业务时区显示。</p>
          </div>
        </div>
        <button
          class="icon-button"
          aria-label="刷新运行安排"
          :disabled="refreshingRuntime"
          :aria-busy="refreshingRuntime"
          @click="refreshRuntime"
        >
          <Icon name="refresh" :size="18" />
        </button>
      </div>
      <el-alert
        v-if="automationError"
        :title="automationError"
        type="error"
        :closable="false"
        show-icon
      />
      <dl v-if="automation" class="detail-grid">
        <dt>自动任务</dt><dd>{{ automation.running ? '已启动' : '尚未启动' }}</dd>
        <dt>下一次自动检测扫描</dt><dd>{{ timestamp(automation.next_check_at) }}</dd>
        <dt>下一次到期提醒</dt><dd>{{ timestamp(automation.next_reminder_at) }}</dd>
      </dl>
      <p class="field-note">这里展示运行计划。当前状态、异常与技术诊断请查看系统状态。</p>
      <router-link class="runtime-settings-link" to="/system-status">查看系统状态<Icon name="arrow" :size="14" /></router-link>
      <p class="field-note">
        检测失败会保留已确认的日期。通知结果可以在系统日志中查看。
      </p>
    </section>
    <section id="account-settings" ref="accountPanel" class="panel settings-panel account-settings" tabindex="-1" aria-labelledby="account-settings-title">
      <div class="section-heading">
        <div class="section-icon-heading">
          <span class="asset-icon"><Icon name="user" /></span>
          <div>
            <h2 id="account-settings-title">修改密码</h2>
            <p>当前账号：{{ api.session?.user.username }}</p>
          </div>
        </div>
      </div>
      <el-alert
        v-if="passwordError"
        :title="passwordError"
        type="error"
        :closable="false"
        show-icon
      /><el-form
        label-position="top"
        :disabled="savingPassword"
        @submit.prevent="savePassword"
        ><el-form-item label="当前密码"
          ><el-input
            v-model="password.current_password"
            type="password"
            clearable
            show-password
            autocomplete="current-password"
        /></el-form-item>
        <div class="form-grid">
          <el-form-item label="新密码"
            ><el-input
              v-model="password.new_password"
              type="password"
              clearable
              show-password
              autocomplete="new-password"
              placeholder="至少 12 个字符" /></el-form-item
          ><el-form-item label="确认新密码"
            ><el-input
              v-model="password.confirm_password"
              type="password"
              clearable
              show-password
              autocomplete="new-password"
          /></el-form-item>
        </div>
        <p class="field-note">
          修改成功后，所有已登录会话都会退出，需要使用新密码重新登录。
        </p>
        <div class="settings-actions">
          <el-button
            type="primary"
            native-type="submit"
            :loading="savingPassword"
            >更新密码</el-button
          >
        </div></el-form
      >
    </section>
  </div>
</template>
