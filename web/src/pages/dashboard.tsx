import {
  ApiOutlined,
  CheckCircleOutlined,
  CloudServerOutlined,
  GlobalOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { PageContainer, ProCard, ProDescriptions, StatisticCard } from '@ant-design/pro-components';
import { Link } from '@umijs/max';
import { Alert, App, Badge, Button, Empty, List, Space, Table, Tag, Typography } from 'antd';
import React, { useCallback, useEffect, useState } from 'react';
import { proxyApi, systemApi } from '@/services/api';
import type { Dashboard, ProxyService } from '@/services/types';
import { HealthTag, SyncTag, TLSModeTag } from '@/components/StatusTag';
import { actionLabel, formatTime } from '@/utils/format';

const DashboardPage: React.FC = () => {
  const { message } = App.useApp();
  const [data, setData] = useState<Dashboard>();
  const [loading, setLoading] = useState(true);
  const [reloading, setReloading] = useState(false);

  const refresh = useCallback(async () => {
    try {
      const res = await systemApi.dashboard();
      setData(res);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    refresh();
    const timer = window.setInterval(refresh, 15000);
    return () => window.clearInterval(timer);
  }, [refresh]);

  const stats = data?.stats;
  const engine = data?.engine;

  const reloadConfig = async () => {
    setReloading(true);
    try {
      await proxyApi.reload();
      message.success('已重新加载代理配置');
      await refresh();
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setReloading(false);
    }
  };

  return (
    <PageContainer
      title="仪表盘"
      extra={[
        <Button key="reload" icon={<ReloadOutlined />} loading={reloading} onClick={reloadConfig}>
          重新加载代理配置
        </Button>,
      ]}
    >
      <Space direction="vertical" size={16} style={{ width: '100%' }}>
        {!!data?.warnings?.length && (
          <Alert
            type="warning"
            showIcon
            message="运行提示"
            description={
              <ul style={{ margin: 0, paddingLeft: 18 }}>
                {data.warnings.map((w) => (
                  <li key={w}>{w}</li>
                ))}
              </ul>
            }
          />
        )}

        <ProCard ghost gutter={16} wrap>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: '基础域名',
                value: stats?.baseDomains ?? 0,
                icon: <GlobalOutlined style={{ fontSize: 24, color: '#1677ff' }} />,
              }}
            />
          </ProCard>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: '代理服务总数',
                value: stats?.proxies ?? 0,
                icon: <ApiOutlined style={{ fontSize: 24, color: '#1677ff' }} />,
              }}
            />
          </ProCard>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: '已启用 / 已禁用',
                value: `${stats?.proxiesEnabled ?? 0} / ${stats?.proxiesDisabled ?? 0}`,
              }}
            />
          </ProCard>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: 'HTTPS 已启用',
                value: stats?.httpsEnabled ?? 0,
                icon: <CheckCircleOutlined style={{ fontSize: 24, color: '#52c41a' }} />,
              }}
            />
          </ProCard>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: '有效证书',
                value: stats?.certificates ?? 0,
                icon: <SafetyCertificateOutlined style={{ fontSize: 24, color: '#722ed1' }} />,
              }}
            />
          </ProCard>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: '即将过期证书',
                value: stats?.certExpiring ?? 0,
                valueStyle: (stats?.certExpiring ?? 0) > 0 ? { color: '#faad14' } : undefined,
              }}
            />
          </ProCard>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: '证书申请失败',
                value: stats?.certFailed ?? 0,
                valueStyle: (stats?.certFailed ?? 0) > 0 ? { color: '#ff4d4f' } : undefined,
              }}
            />
          </ProCard>
          <ProCard colSpan={{ xs: 24, sm: 12, md: 6 }} ghost>
            <StatisticCard
              loading={loading}
              statistic={{
                title: '异常代理',
                value: stats?.abnormalProxies ?? 0,
                valueStyle: (stats?.abnormalProxies ?? 0) > 0 ? { color: '#ff4d4f' } : undefined,
                icon: <WarningOutlined style={{ fontSize: 24, color: '#faad14' }} />,
              }}
            />
          </ProCard>
        </ProCard>

        <ProCard
          title={
            <Space>
              <CloudServerOutlined />
              内置代理引擎
              <Badge
                status={engine?.running ? (engine?.lastError ? 'warning' : 'success') : 'error'}
                text={
                  engine?.running
                    ? engine?.lastError
                      ? '运行中（最近一次配置加载失败）'
                      : '运行中'
                    : '未运行'
                }
              />
            </Space>
          }
          extra={
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              单进程内嵌 Caddy，无需外部代理服务
            </Typography.Text>
          }
        >
          <ProDescriptions
            column={{ xs: 1, sm: 2, md: 3 }}
            dataSource={engine}
            emptyText="-"
            columns={[
              { title: '配置版本', dataIndex: 'configVersion' },
              { title: '已发布域名数', dataIndex: 'publishedHosts' },
              { title: '最近应用时间', dataIndex: 'lastAppliedAt', render: (v) => formatTime(v as string) },
              { title: '触发原因', dataIndex: 'lastReason' },
              {
                title: 'HTTP 监听',
                dataIndex: 'listenHttp',
                render: (v) => (Array.isArray(v) ? v.join('、') : '-'),
              },
              {
                title: 'HTTPS 监听',
                dataIndex: 'listenHttps',
                render: (v) => (Array.isArray(v) ? v.join('、') : '-'),
              },
            ]}
          />
          {engine?.lastError && (
            <Alert style={{ marginTop: 12 }} type="error" showIcon message="最近一次配置加载错误" description={engine.lastError} />
          )}
        </ProCard>

        <ProCard gutter={16} wrap>
          <ProCard colSpan={{ xs: 24, lg: 12 }} title="最近创建的代理" extra={<Link to="/proxies">查看全部</Link>}>
            <Table<ProxyService>
              size="small"
              rowKey="id"
              loading={loading}
              pagination={false}
              dataSource={data?.recentProxies || []}
              locale={{ emptyText: <Empty description="还没有代理服务" image={Empty.PRESENTED_IMAGE_SIMPLE} /> }}
              columns={[
                {
                  title: '访问域名',
                  dataIndex: 'fullDomain',
                  render: (v, row) => (
                    <Space direction="vertical" size={0}>
                      <Typography.Text copyable={{ text: `${row.appliedTlsMode === 'off' ? 'http' : 'https'}://${v}` }}>
                        {v}
                      </Typography.Text>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        → {row.targetScheme}://{row.targetHost}:{row.targetPort}
                      </Typography.Text>
                    </Space>
                  ),
                },
                {
                  title: '状态',
                  width: 150,
                  render: (_, row) => (
                    <Space size={4} wrap>
                      <SyncTag status={row.syncStatus} error={row.syncError} />
                      <HealthTag status={row.healthStatus} error={row.healthError} />
                    </Space>
                  ),
                },
                { title: 'HTTPS', width: 120, render: (_, row) => <TLSModeTag mode={row.appliedTlsMode || row.tlsMode} /> },
              ]}
            />
          </ProCard>

          <ProCard colSpan={{ xs: 24, lg: 12 }} title="最近操作记录" extra={<Link to="/logs">查看全部</Link>}>
            <List
              size="small"
              loading={loading}
              dataSource={data?.recentLogs || []}
              locale={{ emptyText: <Empty description="暂无操作记录" image={Empty.PRESENTED_IMAGE_SIMPLE} /> }}
              renderItem={(item) => (
                <List.Item>
                  <Space direction="vertical" size={0} style={{ width: '100%' }}>
                    <Space size={8} wrap>
                      <Tag color={item.result === 'success' ? 'success' : 'error'}>
                        {item.result === 'success' ? '成功' : '失败'}
                      </Tag>
                      <Typography.Text>{actionLabel(item.action)}</Typography.Text>
                      {item.targetName && (
                        <Typography.Text type="secondary">{item.targetName}</Typography.Text>
                      )}
                    </Space>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {formatTime(item.createdAt)} · {item.actor || '-'} {item.ip ? `· ${item.ip}` : ''}
                      {item.error ? ` · ${item.error}` : item.message ? ` · ${item.message}` : ''}
                    </Typography.Text>
                  </Space>
                </List.Item>
              )}
            />
          </ProCard>
        </ProCard>
      </Space>
    </PageContainer>
  );
};

export default DashboardPage;
