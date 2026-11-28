import { PageContainer, ProDescriptions, ProTable } from '@ant-design/pro-components';
import type { ActionType, ProColumns } from '@ant-design/pro-components';
import { App, Button, Segmented, Space, Tag, Typography } from 'antd';
import React, { useRef, useState } from 'react';
import { systemApi } from '@/services/api';
import type { OperationLog } from '@/services/types';
import { actionLabel, formatTime } from '@/utils/format';

const actionOptions = [
  'auth.login',
  'auth.login_failed',
  'auth.logout',
  'auth.password_change',
  'auth.setup',
  'proxy.create',
  'proxy.update',
  'proxy.delete',
  'proxy.enable',
  'proxy.disable',
  'proxy.reload',
  'proxy.test',
  'domain.create',
  'domain.update',
  'domain.delete',
  'domain.check',
  'cert.request',
  'cert.import',
  'cert.delete',
  'cert.retry',
  'dns_provider.change',
  'dns_provider.test',
  'settings.update',
  'engine.apply',
].map((value) => ({ label: actionLabel(value), value }));

const LogsPage: React.FC = () => {
  const { message } = App.useApp();
  const actionRef = useRef<ActionType>();
  const [result, setResult] = useState<string>('');

  const columns: ProColumns<OperationLog>[] = [
    {
      title: '时间',
      dataIndex: 'createdAt',
      width: 170,
      hideInSearch: true,
      render: (v) => formatTime(v as string),
    },
    {
      title: '操作类型',
      dataIndex: 'action',
      width: 140,
      valueType: 'select',
      fieldProps: { options: actionOptions, showSearch: true },
      render: (_, row) => <Tag>{actionLabel(row.action)}</Tag>,
    },
    {
      title: '操作对象',
      dataIndex: 'targetName',
      ellipsis: true,
      hideInSearch: true,
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          {(row.targetName as string) || '-'}
          {row.targetType ? (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {row.targetType}
              {row.targetId ? ` #${row.targetId}` : ''}
            </Typography.Text>
          ) : null}
        </Space>
      ),
    },
    {
      title: '结果',
      dataIndex: 'result',
      width: 90,
      hideInSearch: true,
      render: (v) => <Tag color={v === 'success' ? 'success' : 'error'}>{v === 'success' ? '成功' : '失败'}</Tag>,
    },
    {
      title: '说明',
      dataIndex: 'message',
      ellipsis: true,
      hideInSearch: true,
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          <span>{(row.message as string) || '-'}</span>
          {row.error && (
            <Typography.Text type="danger" style={{ fontSize: 12 }}>
              {row.error}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    { title: '操作人', dataIndex: 'actor', width: 100, hideInSearch: true },
    { title: 'IP', dataIndex: 'ip', width: 130, hideInSearch: true },
    {
      title: '关键词',
      dataIndex: 'keyword',
      hideInTable: true,
      fieldProps: { placeholder: '对象或说明' },
    },
    {
      title: '时间范围',
      dataIndex: 'dateRange',
      valueType: 'dateRange',
      hideInTable: true,
    },
  ];

  return (
    <PageContainer
      title="操作日志"
      subTitle="记录登录、代理变更、证书事件与配置加载结果；不记录密码、私钥与密钥"
      extra={[
        <Segmented
          key="result"
          options={[
            { label: '全部', value: '' },
            { label: '成功', value: 'success' },
            { label: '失败', value: 'failure' },
          ]}
          value={result}
          onChange={(v) => {
            setResult(v as string);
            actionRef.current?.reload();
          }}
        />,
      ]}
    >
      <ProTable<OperationLog>
        actionRef={actionRef}
        rowKey="id"
        columns={columns}
        cardBordered
        scroll={{ x: 1100 }}
        params={{ result }}
        request={async (params) => {
          try {
            const range = params.dateRange as [string, string] | undefined;
            const res = await systemApi.logs({
              page: params.current,
              pageSize: params.pageSize,
              action: params.action,
              result: params.result,
              keyword: params.keyword,
              from: range?.[0],
              to: range?.[1],
            });
            return { data: res.list, total: res.total, success: true };
          } catch (err) {
            message.error((err as Error).message);
            return { data: [], total: 0, success: false };
          }
        }}
        search={{ labelWidth: 'auto' }}
        options={{ density: false, setting: false, reload: true }}
        pagination={{ defaultPageSize: 20 }}
        locale={{ emptyText: '暂无操作记录' }}
      />

      <ProDescriptions
        style={{ marginTop: 16 }}
        column={1}
        size="small"
        dataSource={{
          note: '日志默认保留 30 天（可在系统设置中调整），到期自动清理。',
        }}
        columns={[{ title: '说明', dataIndex: 'note' }]}
      />
    </PageContainer>
  );
};

export default LogsPage;
