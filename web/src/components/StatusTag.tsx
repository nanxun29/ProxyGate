import { Badge, Tag, Tooltip } from 'antd';
import React from 'react';
import type { CertStatus, DNSStatus, HealthStatus, SyncStatus, TLSMode } from '@/services/types';

const certStatusMap: Record<CertStatus, { color: string; text: string }> = {
  disabled: { color: 'default', text: '未启用' },
  pending: { color: 'gold', text: '等待申请' },
  issuing: { color: 'processing', text: '正在申请' },
  issued: { color: 'success', text: '已签发' },
  renewing: { color: 'processing', text: '正在续期' },
  failed: { color: 'error', text: '申请失败' },
  expired: { color: 'error', text: '已过期' },
  awaiting_dns: { color: 'gold', text: '等待添加解析' },
};

export const CertStatusTag: React.FC<{ status: CertStatus; error?: string }> = ({
  status,
  error,
}) => {
  const item = certStatusMap[status] || { color: 'default', text: status };
  const tag = <Tag color={item.color}>{item.text}</Tag>;
  return error ? <Tooltip title={error}>{tag}</Tooltip> : tag;
};

const syncMap: Record<SyncStatus, { status: 'success' | 'processing' | 'error'; text: string }> = {
  applied: { status: 'success', text: '已生效' },
  pending: { status: 'processing', text: '待应用' },
  failed: { status: 'error', text: '应用失败' },
};

export const SyncTag: React.FC<{ status: SyncStatus; error?: string }> = ({ status, error }) => {
  const item = syncMap[status] || { status: 'default' as const, text: status };
  const node = <Badge status={item.status} text={item.text} />;
  return error ? <Tooltip title={error}>{node}</Tooltip> : node;
};

const healthMap: Record<HealthStatus, { status: 'default' | 'success' | 'error'; text: string }> = {
  unknown: { status: 'default', text: '未检测' },
  ok: { status: 'success', text: '正常' },
  failed: { status: 'error', text: '不可达' },
};

export const HealthTag: React.FC<{ status: HealthStatus; error?: string }> = ({
  status,
  error,
}) => {
  const item = healthMap[status] || { status: 'default' as const, text: status };
  const node = <Badge status={item.status} text={item.text} />;
  return error ? <Tooltip title={error}>{node}</Tooltip> : node;
};

const tlsMap: Record<string, { color: string; text: string }> = {
  inherit: { color: 'default', text: '继承基础域名' },
  off: { color: 'default', text: '仅 HTTP' },
  auto: { color: 'blue', text: '自动申请证书' },
  wildcard: { color: 'purple', text: '泛域名证书' },
  manual: { color: 'cyan', text: '手动导入证书' },
};

export const TLSModeTag: React.FC<{ mode?: TLSMode }> = ({ mode }) => {
  const item = tlsMap[mode || 'inherit'] || { color: 'default', text: mode || '-' };
  return <Tag color={item.color}>{item.text}</Tag>;
};

const dnsMap: Record<DNSStatus, { color: string; text: string }> = {
  unknown: { color: 'default', text: '未检测' },
  ok: { color: 'success', text: '解析正常' },
  mismatch: { color: 'warning', text: '解析异常' },
  error: { color: 'error', text: '检测失败' },
};

export const DNSTag: React.FC<{ status: DNSStatus; detail?: string }> = ({ status, detail }) => {
  const item = dnsMap[status] || { color: 'default', text: status };
  const tag = <Tag color={item.color}>{item.text}</Tag>;
  return detail ? <Tooltip title={detail}>{tag}</Tooltip> : tag;
};
