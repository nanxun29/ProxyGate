import {
  CheckCircleOutlined,
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  StarOutlined,
} from '@ant-design/icons';
import {
  ModalForm,
  PageContainer,
  ProFormSelect,
  ProFormSwitch,
  ProFormText,
  ProFormTextArea,
  ProTable,
} from '@ant-design/pro-components';
import type { ActionType, ProColumns } from '@ant-design/pro-components';
import { App, Alert, Button, Space, Switch, Tag, Tooltip, Typography } from 'antd';
import React, { useRef, useState } from 'react';
import { domainApi, type DomainInput } from '@/services/api';
import type { BaseDomain } from '@/services/types';
import { DNSTag } from '@/components/StatusTag';
import { formatTime } from '@/utils/format';

const strategyLabels: Record<string, string> = {
  off: '仅 HTTP',
  auto: '自动申请证书',
  wildcard: '泛域名证书',
};

const DomainsPage: React.FC = () => {
  const { message, modal } = App.useApp();
  const actionRef = useRef<ActionType>();
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<BaseDomain>();
  const [checking, setChecking] = useState<number>();

  const submit = async (values: DomainInput) => {
    try {
      if (editing) {
        await domainApi.update(editing.id, values);
        message.success('基础域名已更新');
      } else {
        await domainApi.create(values);
        message.success('基础域名已添加，可在域名服务商配置泛域名解析');
      }
      setOpen(false);
      actionRef.current?.reload();
      return true;
    } catch (err) {
      message.error((err as Error).message);
      return false;
    }
  };

  const check = async (row: BaseDomain) => {
    setChecking(row.id);
    try {
      const res = await domainApi.check(row.id);
      if (res.dnsStatus === 'ok') {
        message.success(res.dnsDetail || '解析正常');
      } else {
        message.warning(res.dnsDetail || '解析异常');
      }
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setChecking(undefined);
    }
  };

  const setDefault = async (row: BaseDomain) => {
    try {
      await domainApi.setDefault(row.id);
      message.success(`已将 ${row.domain} 设为默认基础域名`);
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const toggleEnabled = async (row: BaseDomain, enabled: boolean) => {
    try {
      await domainApi.update(row.id, {
        domain: row.domain,
        remark: row.remark,
        enabled,
        defaultTlsStrategy: row.defaultTlsStrategy,
        isDefault: row.isDefault,
      });
      message.success(enabled ? '已启用' : '已禁用，该域名下的代理将不再发布');
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const remove = (row: BaseDomain) => {
    modal.confirm({
      title: '删除基础域名',
      content: `确认删除 ${row.domain}？存在关联代理或泛域名证书时无法删除。`,
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        try {
          await domainApi.remove(row.id);
          message.success('已删除');
          actionRef.current?.reload();
        } catch (err) {
          message.error((err as Error).message);
        }
      },
    });
  };

  const columns: ProColumns<BaseDomain>[] = [
    {
      title: '基础域名',
      dataIndex: 'domain',
      width: 280,
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          <Space size={6}>
            <Typography.Text strong copyable={{ text: row.domain }} style={{ whiteSpace: 'nowrap' }}>
              {row.domain}
            </Typography.Text>
            {row.isDefault && <Tag color="blue">默认</Tag>}
            {!row.enabled && <Tag>已禁用</Tag>}
          </Space>
          <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
            泛域名：*.{row.domain}
          </Typography.Text>
          {row.remark && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis>
              {row.remark}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      width: 80,
      hideInSearch: true,
      render: (_, row) => (
        <Switch checked={row.enabled} size="small" onChange={(v) => toggleEnabled(row, v)} />
      ),
    },
    {
      title: '默认 HTTPS 策略',
      dataIndex: 'defaultTlsStrategy',
      width: 140,
      hideInSearch: true,
      render: (v) => strategyLabels[v as string] || (v as string),
    },
    {
      title: '子域名数量',
      dataIndex: 'proxyCount',
      width: 100,
      hideInSearch: true,
      responsive: ['xl'],
      render: (v) => <Tag>{v as number}</Tag>,
    },
    {
      title: 'DNS 解析',
      dataIndex: 'dnsStatus',
      width: 110,
      hideInSearch: true,
      render: (_, row) => <DNSTag status={row.dnsStatus} detail={row.dnsDetail} />,
    },
    {
      title: '检测时间',
      dataIndex: 'dnsCheckedAt',
      width: 160,
      hideInSearch: true,
      responsive: ['xl'],
      render: (v) => formatTime(v as string),
    },
    {
      title: '操作',
      valueType: 'option',
      width: 150,
      fixed: 'right',
      render: (_, row) => [
        <Tooltip key="check" title="检测 DNS 解析">
          <Button
            type="link"
            size="small"
            icon={<CheckCircleOutlined />}
            loading={checking === row.id}
            onClick={() => check(row)}
          />
        </Tooltip>,
        <Tooltip key="default" title={row.isDefault ? '已是默认基础域名' : '设为默认'}>
          <Button
            type="link"
            size="small"
            icon={<StarOutlined />}
            disabled={row.isDefault}
            onClick={() => setDefault(row)}
          />
        </Tooltip>,
        <Tooltip key="edit" title="编辑">
          <Button
            type="link"
            size="small"
            icon={<EditOutlined />}
            onClick={() => {
              setEditing(row);
              setOpen(true);
            }}
          />
        </Tooltip>,
        <Tooltip key="delete" title="删除">
          <Button type="link" size="small" danger icon={<DeleteOutlined />} onClick={() => remove(row)} />
        </Tooltip>,
      ],
    },
  ];

  return (
    <PageContainer
      title="基础域名"
      subTitle="在域名服务商处为每个基础域名配置一次泛域名解析，此后无需再改 DNS"
      extra={[
        <Button
          key="create"
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => {
            setEditing(undefined);
            setOpen(true);
          }}
        >
          新增基础域名
        </Button>,
      ]}
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="泛域名解析配置方式"
        description={
          <Space direction="vertical" size={2}>
            <span>1. 在域名服务商添加一条 A 记录：主机记录 <Typography.Text code>*</Typography.Text>，记录值填写服务器公网 IP。</span>
            <span>2. 若基础域名本身也需要访问，额外添加主机记录 <Typography.Text code>@</Typography.Text> 或具体前缀的记录。</span>
            <span>3. 添加后回到本页点击「检测」，系统会用随机测试子域验证解析是否生效（受递归 DNS 缓存影响，仅作辅助判断）。</span>
          </Space>
        }
      />

      <ProTable<BaseDomain>
        actionRef={actionRef}
        rowKey="id"
        columns={columns}
        cardBordered
        scroll={{ x: 950 }}
        tableLayout="fixed"
        search={false}
        options={{ density: false, setting: false }}
        request={async () => {
          try {
            const res = await domainApi.list();
            return { data: res.list, success: true, total: res.list.length };
          } catch (err) {
            message.error((err as Error).message);
            return { data: [], success: false, total: 0 };
          }
        }}
        pagination={false}
        locale={{ emptyText: '还没有基础域名，请先添加一个，例如 a.domain.com' }}
      />

      <ModalForm
        title={editing ? `编辑基础域名 · ${editing.domain}` : '新增基础域名'}
        open={open}
        onOpenChange={setOpen}
        initialValues={
          editing
            ? {
                domain: editing.domain,
                remark: editing.remark,
                enabled: editing.enabled,
                defaultTlsStrategy: editing.defaultTlsStrategy,
                isDefault: editing.isDefault,
              }
            : { enabled: true, defaultTlsStrategy: 'auto', isDefault: false }
        }
        modalProps={{ destroyOnClose: true, width: 560 }}
        onFinish={submit}
        submitter={{ searchConfig: { submitText: editing ? '保存' : '添加' } }}
      >
        <ProFormText
          name="domain"
          label="基础域名"
          placeholder="a.domain.com"
          disabled={!!editing && editing.proxyCount > 0}
          extra={
            editing && editing.proxyCount > 0
              ? '该域名下已分配子域名，域名本身不可修改'
              : '填写主域名或子域，例如 a.domain.com、app.example.com'
          }
          rules={[
            { required: true, message: '请输入基础域名' },
            {
              pattern: /^(?=.{4,253}$)([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,}$/,
              message: '请输入合法域名，不要包含协议、端口或通配符',
            },
          ]}
        />
        <ProFormSelect
          name="defaultTlsStrategy"
          label="默认 HTTPS 策略"
          options={[
            { label: '自动申请独立证书（HTTP-01）', value: 'auto' },
            { label: '使用泛域名证书（DNS-01）', value: 'wildcard' },
            { label: '仅 HTTP（不申请证书）', value: 'off' },
          ]}
          extra="新建代理时的默认值，可在代理中单独覆盖"
        />
        <ProFormTextArea name="remark" label="备注" placeholder="可选，例如用途说明" />
        <ProFormSwitch name="enabled" label="启用该基础域名" />
        <ProFormSwitch
          name="isDefault"
          label="设为默认基础域名"
          tooltip="新增代理时默认选中该域名"
        />
      </ModalForm>
    </PageContainer>
  );
};

export default DomainsPage;
