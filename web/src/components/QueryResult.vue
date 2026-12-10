<script setup lang="ts">
import { computed } from 'vue';
const props = defineProps<{ result: Record<string, unknown> }>();
const labels: Record<string, string> = {
  target: '查询目标',
  name: '名称',
  domain: '域名',
  host: '主机',
  port: '端口',
  protocol: '连接方式',
  registered_on: '注册日期',
  expires_on: '到期日期',
  not_before: '生效日期',
  not_after: '到期日期',
  registrar: '注册商',
  status: '状态',
  nameservers: '域名服务器',
  name_servers: '域名服务器',
  issuer: '签发机构',
  subject: '证书主体',
  serial_number: '证书序列号',
  dns_names: '证书域名',
  ip_addresses: 'IP 地址',
  addresses: '解析地址',
  records: '解析记录',
  type: '记录类型',
  value: '记录值',
  ttl: '有效时间（秒）',
  rdap_url: '查询来源',
  checked_at: '查询时间',
  cname: '别名记录',
  a: 'IPv4 地址',
  aaaa: 'IPv6 地址',
  mx: '邮件服务器',
  ns: '域名服务器',
  txt: '文本记录',
  registered: '注册日期',
  expires: '到期日期',
  certificate: '证书信息',
  registration: '注册日期',
  expiration: '到期日期',
  events: '注册事件',
  eventAction: '事件',
  eventDate: '日期',
  handle: '登记编号',
  ldhName: '域名',
  unicodeName: '国际化域名',
  objectClassName: '记录类型',
  links: '相关信息',
  entities: '相关机构',
  issuer_common_name: '签发机构',
  subject_common_name: '证书主体',
  authority: '查询机构',
  source: '信息来源',
  error: '错误',
  dns: '域名解析',
  ipv4: 'IPv4 地址',
  ipv6: 'IPv6 地址',
};
function flatten(
  value: unknown,
  label: string,
): { label: string; value: string }[] {
  if (value === null || value === undefined) return [{ label, value: '未知' }];
  if (Array.isArray(value)) {
    if (!value.length) return [{ label, value: '暂无' }];
    if (value.every((v) => typeof v !== 'object' || v === null))
      return [{ label, value: value.map(String).join('、') }];
    return value.flatMap((v, i) => flatten(v, `${label} ${i + 1}`));
  }
  if (typeof value === 'object')
    return Object.entries(value).flatMap(([key, v]) =>
      flatten(v, `${label ? label + ' · ' : ''}${labels[key] || key}`),
    );
  return [
    {
      label,
      value: typeof value === 'boolean' ? (value ? '是' : '否') : String(value),
    },
  ];
}
const fields = computed(() => flatten(props.result, ''));
</script>
<template>
  <dl class="query-result-fields">
    <template v-for="(field, i) in fields" :key="i"
      ><dt>{{ field.label }}</dt>
      <dd>{{ field.value }}</dd></template
    >
  </dl>
</template>
