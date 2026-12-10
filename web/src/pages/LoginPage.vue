<script setup lang="ts">
import { ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { api } from '../api.ts';
import { session } from '../auth.ts';
import { safeReturnPath } from '../router.ts';
import { readableError } from '../state.ts';
import Icon from '../components/Icon.vue';
import ThemeSelect from '../components/ThemeSelect.vue';

const route = useRoute(), router = useRouter();
const username = ref(''), password = ref(''), busy = ref(false), error = ref('');
async function login() {
  if (busy.value) return;
  if (!username.value.trim() || !password.value) {
    error.value = '请填写账号和密码';
    return;
  }
  busy.value = true;
  error.value = '';
  try {
    session.value = await api.login(username.value.trim(), password.value);
    password.value = '';
    await router.replace(safeReturnPath(route.query.redirect));
  } catch (e) {
    error.value = readableError(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <main class="login-screen">
    <section class="login-story">
      <div class="brand">
        <span class="brand-mark"><Icon name="calendar" :size="26" /></span>
        <div><strong>到期台账</strong><small>InfraExpiry</small></div>
      </div>
      <div class="login-intro">
        <span class="eyebrow">安心管理每一次到期</span>
        <h1>资产有期限。<br />计划有余地。</h1>
        <p>域名、SSL 证书与服务器到期管理及提醒。<br />把分散的日期收进一本清晰的台账。</p>
        <div class="story-line"><Icon name="check" /><span>一处记录 · 提前提醒 · 从容续费</span></div>
      </div>
      <span class="login-footnote">你的资产工作台</span>
    </section>
    <section class="login-form-wrap">
      <div class="login-appearance"><ThemeSelect /></div>
      <div class="login-form">
        <span class="eyebrow">WELCOME BACK</span>
        <h2>登录你的台账</h2>
        <p>使用初始化时设置的操作员账号。</p>
        <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
        <el-form label-position="top" :disabled="busy" @submit.prevent="login">
          <el-form-item label="账号">
            <el-input v-model="username" placeholder="操作员账号" autocomplete="username" clearable size="large" />
          </el-form-item>
          <el-form-item label="密码">
            <el-input v-model="password" placeholder="输入密码" type="password" autocomplete="current-password" clearable show-password size="large" />
          </el-form-item>
          <el-button class="login-submit" type="primary" native-type="submit" size="large" :loading="busy">登录</el-button>
        </el-form>
        <p class="login-note">忘记密码时，请在部署设备上进行受控恢复。</p>
      </div>
    </section>
  </main>
</template>
