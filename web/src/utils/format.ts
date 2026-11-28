import dayjs from 'dayjs';

export function formatTime(value?: string): string {
  if (!value) return '-';
  return dayjs(value).format('YYYY-MM-DD HH:mm:ss');
}

export function formatDate(value?: string): string {
  if (!value) return '-';
  return dayjs(value).format('YYYY-MM-DD');
}

/** 剩余天数（向上取整，已过期返回负数）。 */
export function daysLeft(value?: string): number | null {
  if (!value) return null;
  return dayjs(value).endOf('day').diff(dayjs(), 'day');
}

export function formatUptime(seconds: number): string {
  if (!seconds || seconds < 0) return '-';
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  if (d > 0) return `${d} 天 ${h} 小时`;
  if (h > 0) return `${h} 小时 ${m} 分钟`;
  return `${m} 分钟`;
}

export function formatBytes(bytes: number): string {
  if (!bytes) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  return `${value.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export const actionLabels: Record<string, string> = {
  'auth.login': '登录成功',
  'auth.login_failed': '登录失败',
  'auth.logout': '退出登录',
  'auth.password_change': '修改密码',
  'auth.setup': '初始化管理员',
  'proxy.create': '新增代理',
  'proxy.update': '修改代理',
  'proxy.delete': '删除代理',
  'proxy.enable': '启用代理',
  'proxy.disable': '禁用代理',
  'proxy.reload': '重载配置',
  'proxy.test': '连通性检测',
  'domain.create': '新增基础域名',
  'domain.update': '修改基础域名',
  'domain.delete': '删除基础域名',
  'domain.check': 'DNS 检测',
  'cert.request': '申请证书',
  'cert.import': '导入证书',
  'cert.delete': '删除证书',
  'cert.retry': '重试证书',
  'cert.renewed': '证书续期',
  'cert.failed': '证书失败',
  'dns_provider.change': 'DNS Provider 变更',
  'dns_provider.test': 'DNS Provider 检测',
  'settings.update': '修改系统设置',
  'engine.apply': '配置加载',
};

export function actionLabel(action: string): string {
  return actionLabels[action] || action;
}
