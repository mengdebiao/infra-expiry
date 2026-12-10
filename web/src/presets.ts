export const regions = ['北京', '上海', '广州', '深圳', '杭州', '香港', '台北', '东京', '大阪', '首尔', '新加坡', '洛杉矶', '圣何塞', '西雅图', '纽约', '达拉斯', '伦敦', '法兰克福', '阿姆斯特丹', '巴黎', '悉尼'];
const commonCurrencies = ['CNY', 'USD', 'EUR', 'HKD', 'JPY', 'GBP', 'SGD', 'AUD', 'CAD', 'TWD', 'KRW', 'CHF'];
const currencyNames = new Intl.DisplayNames(['zh-CN'], { type: 'currency' });
export const currencies = [...new Set([...commonCurrencies, ...Intl.supportedValuesOf('currency')])].map(value => ({ value, label: `${value} · ${currencyNames.of(value) || value}` }));
export const cpuCounts = ['1', '2', '4', '6', '8', '12', '16', '24', '32', '48', '64', '96', '128'];
export function capacityPresets(kind: 'memory' | 'disk' | 'traffic', unit: string): string[] {
  if (unit === 'MB' || unit === 'MiB') return ['128', '256', '512', '1024', '2048', '4096', '8192', '16384', '32768'];
  if (unit === 'TB' || unit === 'TiB') return ['0.5', '1', '2', '4', '8', '10', '16', '20', '32'];
  if (kind === 'memory') return ['0.5', '1', '2', '4', '8', '16', '32', '64', '128', '256', '512'];
  if (kind === 'traffic') return ['100', '200', '500', '1000', '1024', '2000', '2048', '3000', '5000', '10000'];
  return ['10', '20', '25', '40', '50', '60', '80', '100', '120', '128', '160', '200', '240', '250', '256', '320', '480', '500', '512', '1000', '1024', '2000', '2048'];
}
export function bandwidthPresets(unit: string) {
  return unit === 'Gbps' ? ['0.1', '0.5', '1', '2', '5', '10', '20', '40', '100'] : ['1', '5', '10', '20', '30', '50', '100', '200', '300', '500', '1000'];
}
