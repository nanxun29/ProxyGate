import {
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  ExportOutlined,
  PlusOutlined,
  ReloadOutlined,
  SyncOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import {
  ModalForm,
  PageContainer,
  ProDescriptions,
  ProForm,
  ProFormDependency,
  ProFormDigit,
  ProFormRadio,
  ProFormSelect,
  ProFormSwitch,
  ProFormText,
  ProFormTextArea,
  ProTable,
} from '@ant-design/pro-components';
import type { ActionType, ProColumns } from '@ant-design/pro-components';
import { App, Alert, Button, Collapse, Drawer, Dropdown, Form, Space, Switch, Tag, Tooltip, Typography } from 'antd';
import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  certApi,
  domainApi,
  proxyApi,
  type ProxyInput,
} from '@/services/api';
import type { BaseDomain, Certificate, ProxyService } from '@/services/types';
import { CertStatusTag, HealthTag, SyncTag, TLSModeTag } from '@/components/StatusTag';
import { formatTime } from '@/utils/format';
import { parseHeaderLines, stringifyHeaders } from '@/services/http';

const tlsOptions = [
  { label: '继承基础域名默认策略', value: 'inherit' },
  { label: '关闭 HTTPS（仅 HTTP）', value: 'off' },
  { label: '自动申请独立证书（HTTP-01）', value: 'auto' },
  { label: '使用泛域名证书', value: 'wildcard' },
  { label: '使用手动导入的证书', value: 'manual' },
];

interface FormValues extends ProxyInput {
  requestHeadersText?: string;
  responseHeadersText?: string;
}

const ProxiesPage: React.FC = () => {
  const { message, modal } = App.useApp();
  const actionRef = useRef<ActionType>();
  const [formRef] = Form.useForm();
  const [domains, setDomains] = useState<BaseDomain[]>([]);
  const [certs, setCerts] = useState<Certificate[]>([]);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<ProxyService>();
  const [detail, setDetail] = useState<ProxyService>();
  const [preview, setPreview] = useState<{ fullDomain?: string; target?: string; note?: string }>({});
  // 预览请求序号：丢弃过期响应，避免慢请求覆盖新输入
  const previewSeq = useRef(0);
  const [selectedRows, setSelectedRows] = useState<ProxyService[]>([]);
  const [reloading, setReloading] = useState(false);

  const loadMeta = async () => {
    try {
      const [d, c] = await Promise.all([
        domainApi.list(),
        certApi.list({ page: 1, pageSize: 200 }),
      ]);
      setDomains(d.list);
      setCerts(c.list);
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  useEffect(() => {
    loadMeta();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const manualCerts = useMemo(
    () => certs.filter((c) => c.type === 'manual' && c.status !== 'expired'),
    [certs],
  );

  const openCreate = () => {
    setEditing(undefined);
    setPreview({});
    setOpen(true);
  };

  const openEdit = (row: ProxyService) => {
    setEditing(row);
    setPreview({
      fullDomain: row.fullDomain,
      target: `${row.targetScheme}://${row.targetHost}:${row.targetPort}`,
    });
    setOpen(true);
  };

  // 实时计算访问地址预览（服务端生成规则，含随机串与冲突处理）。
  const refreshPreview = async (values: FormValues) => {
    const baseDomainId = values.baseDomainId || domains.find((d) => d.isDefault)?.id;
    if (!baseDomainId) {
      setPreview({});
      return;
    }
    const base = domains.find((d) => d.id === Number(baseDomainId))?.domain;
    const target = values.targetHost
      ? `${values.targetScheme || 'http'}://${values.targetHost}:${values.targetPort || ''}`
      : undefined;
    const mode = values.subdomainMode || 'auto';

    // 编辑已有代理：子域名不会随编辑变化，直接用当前值，不请求服务端
    if (editing) {
      setPreview({ fullDomain: editing.fullDomain, target });
      return;
    }

    if (mode === 'manual' && values.subdomain) {
      const sub = String(values.subdomain).trim();
      setPreview({
        fullDomain: base ? (sub === '@' ? base : `${sub}.${base}`) : undefined,
        target,
      });
      return;
    }

    // 目标部分是纯本地计算，先即时更新，避免等接口期间预览停滞
    setPreview((prev) => ({ ...prev, target }));
    const seq = ++previewSeq.current;
    try {
      const res = await proxyApi.generate({
        baseDomainId: Number(baseDomainId),
        mode,
        name: values.name,
      });
      if (seq !== previewSeq.current) return; // 已有更新的输入，丢弃这次结果
      const wanted = String(values.name || '').toLowerCase().trim();
      const note =
        mode === 'auto' && wanted && res.subdomain !== wanted
          ? `「${values.name}」不能直接作为子域名（属于保留名或含不可用字符），已自动改用 ${res.subdomain}`
          : undefined;
      setPreview({ fullDomain: res.fullDomain, target, note });
    } catch {
      if (seq !== previewSeq.current) return;
      setPreview({ target });
    }
  };

  const submit = async (values: FormValues) => {
    const payload: ProxyInput = {
      name: values.name,
      baseDomainId: Number(values.baseDomainId),
      subdomainMode: values.subdomainMode || 'auto',
      subdomain: values.subdomainMode === 'manual' ? values.subdomain : undefined,
      targetScheme: values.targetScheme || 'http',
      targetHost: values.targetHost,
      targetPort: Number(values.targetPort),
      tlsMode: values.tlsMode || 'inherit',
      certificateId: values.tlsMode === 'manual' ? values.certificateId : null,
      enabled: values.enabled !== false,
      remark: values.remark,
      advanced: {
        httpRedirect: values.advanced?.httpRedirect,
        hostHeader: values.advanced?.hostHeader || undefined,
        requestHeaders: parseHeaderLines(
          (values.advanced as { requestHeadersText?: string })?.requestHeadersText,
        ),
        responseHeaders: parseHeaderLines(
          (values.advanced as { responseHeadersText?: string })?.responseHeadersText,
        ),
        connectTimeout: values.advanced?.connectTimeout,
        responseHeaderTimeout: values.advanced?.responseHeaderTimeout,
        skipTlsVerify: values.advanced?.skipTlsVerify,
      },
    };
    try {
      if (editing) {
        await proxyApi.update(editing.id, payload);
        message.success('代理已更新，配置已动态生效');
      } else {
        await proxyApi.create(payload);
        message.success('代理已创建，无需重启即可访问');
      }
      setOpen(false);
      actionRef.current?.reload();
      return true;
    } catch (err) {
      message.error((err as Error).message);
      return false;
    }
  };

  const toggle = async (row: ProxyService) => {
    try {
      if (row.enabled) {
        await proxyApi.disable(row.id);
        message.success('已禁用，访问立即中断');
      } else {
        await proxyApi.enable(row.id);
        message.success('已启用');
      }
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const testUpstream = async (row: ProxyService) => {
    try {
      const res = await proxyApi.test(row.id);
      if (res.healthStatus === 'ok') {
        message.success(res.healthError || '上游连通正常');
      } else {
        message.error(res.healthError || '上游不可达');
      }
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const remove = (row: ProxyService) => {
    modal.confirm({
      title: '删除代理服务',
      content: `确认删除 ${row.fullDomain}？删除后该域名将立即停止转发。`,
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        await proxyApi.remove(row.id);
        message.success('已删除');
        actionRef.current?.reload();
      },
    });
  };

  const batch = (op: 'enable' | 'disable' | 'delete') => {
    const ids = selectedRows.map((r) => r.id);
    if (!ids.length) {
      message.warning('请先选择代理服务');
      return;
    }
    const labels = { enable: '启用', disable: '禁用', delete: '删除' } as const;
    const run = async () => {
      try {
        const res = await proxyApi.batch(ids, op);
        message.success(`已${labels[op]} ${res.affected} 条`);
        setSelectedRows([]);
        actionRef.current?.reload();
      } catch (err) {
        message.error((err as Error).message);
      }
    };
    if (op === 'delete') {
      modal.confirm({
        title: '批量删除',
        content: `确认删除选中的 ${ids.length} 个代理服务？`,
        okButtonProps: { danger: true },
        onOk: run,
      });
      return;
    }
    run();
  };

  const reloadConfig = async () => {
    setReloading(true);
    try {
      await proxyApi.reload();
      message.success('代理配置已重新加载');
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setReloading(false);
    }
  };

  const columns: ProColumns<ProxyService>[] = [
    {
      title: '应用名称',
      dataIndex: 'name',
      width: 130,
      ellipsis: true,
    },
    {
      title: '访问域名',
      dataIndex: 'fullDomain',
      copyable: true,
      width: 240,
      render: (_, row) => (
        <Space size={4}>
          <Typography.Text strong>{row.fullDomain}</Typography.Text>
          <Tooltip title="打开">
            <Button
              type="link"
              size="small"
              icon={<ExportOutlined />}
              href={`${row.appliedTlsMode === 'off' ? 'http' : 'https'}://${row.fullDomain}`}
              target="_blank"
            />
          </Tooltip>
          <Tooltip title="复制访问地址">
            <Button
              type="link"
              size="small"
              icon={<CopyOutlined />}
              onClick={() => {
                navigator.clipboard
                  ?.writeText(`${row.appliedTlsMode === 'off' ? 'http' : 'https'}://${row.fullDomain}`)
                  .then(() => message.success('已复制'))
                  .catch(() => message.error('复制失败，请手动选择'));
              }}
            />
          </Tooltip>
        </Space>
      ),
    },
    {
      title: '代理目标',
      dataIndex: 'targetHost',
      hideInSearch: true,
      width: 180,
      render: (_, row) => (
        <Typography.Text code>
          {row.targetScheme}://{row.targetHost}:{row.targetPort}
        </Typography.Text>
      ),
    },
    {
      title: 'HTTPS',
      dataIndex: 'tlsMode',
      width: 140,
      valueType: 'select',
      valueEnum: {
        inherit: '继承',
        off: '仅 HTTP',
        auto: '自动申请',
        wildcard: '泛域名',
        manual: '手动证书',
      },
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          <TLSModeTag mode={row.appliedTlsMode || row.tlsMode} />
          {row.appliedTlsMode && row.appliedTlsMode !== row.tlsMode && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              配置：{row.tlsMode}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: '启用状态',
      dataIndex: 'enabled',
      width: 100,
      valueType: 'select',
      valueEnum: { true: '已启用', false: '已禁用' },
      render: (_, row) => (
        <Switch checked={row.enabled} size="small" onChange={() => toggle(row)} />
      ),
    },
    {
      title: '配置状态',
      dataIndex: 'syncStatus',
      width: 110,
      valueType: 'select',
      valueEnum: { applied: '已生效', pending: '待应用', failed: '应用失败' },
      render: (_, row) => <SyncTag status={row.syncStatus} error={row.syncError} />,
    },
    {
      title: '上游健康',
      dataIndex: 'healthStatus',
      width: 110,
      valueType: 'select',
      valueEnum: { ok: '正常', failed: '不可达', unknown: '未检测' },
      render: (_, row) => <HealthTag status={row.healthStatus} error={row.healthError} />,
    },
    {
      title: '基础域名',
      dataIndex: 'baseDomainId',
      hideInTable: true,
      valueType: 'select',
      fieldProps: {
        options: domains.map((d) => ({ label: d.domain, value: d.id })),
      },
    },
    {
      title: '关键词',
      dataIndex: 'keyword',
      hideInTable: true,
      fieldProps: { placeholder: '名称 / 域名 / 目标地址' },
    },
    {
      title: '创建时间',
      dataIndex: 'createdAt',
      hideInSearch: true,
      width: 160,
      render: (v) => formatTime(v as string),
    },
    {
      title: '操作',
      valueType: 'option',
      width: 150,
      fixed: 'right',
      render: (_, row) => [
        <Button key="detail" type="link" size="small" onClick={() => setDetail(row)}>
          详情
        </Button>,
        <Button key="edit" type="link" size="small" icon={<EditOutlined />} onClick={() => openEdit(row)}>
          编辑
        </Button>,
        <Dropdown
          key="more"
          menu={{
            items: [
              { key: 'test', icon: <ThunderboltOutlined />, label: '检测目标连通性' },
              { key: 'toggle', icon: <SyncOutlined />, label: row.enabled ? '禁用' : '启用' },
              { type: 'divider' },
              { key: 'delete', icon: <DeleteOutlined />, label: '删除', danger: true },
            ],
            onClick: ({ key }) => {
              if (key === 'test') testUpstream(row);
              if (key === 'toggle') toggle(row);
              if (key === 'delete') remove(row);
            },
          }}
        >
          <Button type="link" size="small">
            更多
          </Button>
        </Dropdown>,
      ],
    },
  ];

  return (
    <PageContainer
      title="代理管理"
      subTitle="子域名分配、反向代理与 HTTPS 全部在此完成，变更即时生效"
      extra={[
        <Button key="reload" icon={<ReloadOutlined />} loading={reloading} onClick={reloadConfig}>
          重新加载配置
        </Button>,
        <Button key="create" type="primary" icon={<PlusOutlined />} onClick={openCreate}>
          新增代理
        </Button>,
      ]}
    >
      <ProTable<ProxyService>
        actionRef={actionRef}
        rowKey="id"
        columns={columns}
        cardBordered
        scroll={{ x: 1200 }}
        request={async (params, sort) => {
          try {
            const res = await proxyApi.list({
              page: params.current,
              pageSize: params.pageSize,
              keyword: params.keyword,
              baseDomainId: params.baseDomainId,
              enabled: params.enabled,
              tlsMode: params.tlsMode,
              syncStatus: params.syncStatus,
              healthStatus: params.healthStatus,
              sortBy: Object.keys(sort || {})[0],
              sortOrder: Object.values(sort || {})[0],
            });
            return { data: res.list, total: res.total, success: true };
          } catch (err) {
            message.error((err as Error).message);
            return { data: [], total: 0, success: false };
          }
        }}
        pagination={{ defaultPageSize: 20, showSizeChanger: true }}
        search={{ labelWidth: 'auto' }}
        options={{ density: false, setting: false }}
        rowSelection={{
          selectedRowKeys: selectedRows.map((r) => r.id),
          onChange: (_, rows) => setSelectedRows(rows),
        }}
        tableAlertRender={({ selectedRowKeys }) => `已选择 ${selectedRowKeys.length} 项`}
        tableAlertOptionRender={() => (
          <Space>
            <Button size="small" onClick={() => batch('enable')}>
              批量启用
            </Button>
            <Button size="small" onClick={() => batch('disable')}>
              批量禁用
            </Button>
            <Button size="small" danger onClick={() => batch('delete')}>
              批量删除
            </Button>
          </Space>
        )}
        locale={{ emptyText: '还没有代理服务，点击右上角「新增代理」开始' }}
      />

      <ModalFormWrapper
        open={open}
        editing={editing}
        domains={domains}
        manualCerts={manualCerts}
        preview={preview}
        formRef={formRef}
        onValuesChange={refreshPreview}
        onOpenChange={setOpen}
        onFinish={submit}
      />

      <Drawer
        width={620}
        open={!!detail}
        onClose={() => setDetail(undefined)}
        title={detail?.fullDomain || '代理详情'}
        extra={
          detail && (
            <Space>
              <Button icon={<ThunderboltOutlined />} onClick={() => testUpstream(detail)}>
                检测
              </Button>
              <Button
                type="primary"
                icon={<EditOutlined />}
                onClick={() => {
                  setDetail(undefined);
                  openEdit(detail);
                }}
              >
                编辑
              </Button>
            </Space>
          )
        }
      >
        {detail && (
          <ProDescriptions<ProxyService>
            column={1}
            bordered
            size="small"
            dataSource={detail}
            columns={[
              { title: '应用名称', dataIndex: 'name' },
              {
                title: '访问地址',
                dataIndex: 'fullDomain',
                render: (_, row) => (
                  <Typography.Text copyable>
                    {`${row.appliedTlsMode === 'off' ? 'http' : 'https'}://${row.fullDomain}`}
                  </Typography.Text>
                ),
              },
              {
                title: '代理目标',
                dataIndex: 'targetHost',
                render: (_, row) => (
                  <Typography.Text code>
                    {row.targetScheme}://{row.targetHost}:{row.targetPort}
                  </Typography.Text>
                ),
              },
              { title: '解析 IP', dataIndex: 'resolvedIps', render: (v) => (v as string) || '-' },
              { title: 'HTTPS 策略（配置）', dataIndex: 'tlsMode', render: (_, row) => <TLSModeTag mode={row.tlsMode} /> },
              {
                title: 'HTTPS 策略（生效）',
                dataIndex: 'appliedTlsMode',
                render: (_, row) => <TLSModeTag mode={row.appliedTlsMode} />,
              },
              {
                title: '关联证书',
                dataIndex: 'certificate',
                render: (_, row) =>
                  row.certificate ? (
                    <Space>
                      <span>{row.certificate.name}</span>
                      <CertStatusTag status={row.certificate.status} />
                    </Space>
                  ) : (
                    '-'
                  ),
              },
              { title: '配置状态', dataIndex: 'syncStatus', render: (_, row) => <SyncTag status={row.syncStatus} error={row.syncError} /> },
              { title: '上游健康', dataIndex: 'healthStatus', render: (_, row) => <HealthTag status={row.healthStatus} error={row.healthError} /> },
              { title: '最近应用', dataIndex: 'lastSyncedAt', render: (v) => formatTime(v as string) },
              { title: '备注', dataIndex: 'remark', render: (v) => (v as string) || '-' },
              { title: '创建时间', dataIndex: 'createdAt', render: (v) => formatTime(v as string) },
              { title: '更新时间', dataIndex: 'updatedAt', render: (v) => formatTime(v as string) },
              {
                title: '高级设置',
                dataIndex: 'advanced',
                render: (_, row) => {
                  const ac = row.advanced;
                  if (!ac) return '-';
                  return (
                    <Space direction="vertical" size={2}>
                      <span>HTTP 跳转 HTTPS：{ac.httpRedirect === undefined ? '跟随系统默认' : ac.httpRedirect ? '开启' : '关闭'}</span>
                      {ac.hostHeader && <span>Host 请求头：{ac.hostHeader}</span>}
                      {ac.connectTimeout ? <span>连接超时：{ac.connectTimeout}s</span> : null}
                      {ac.responseHeaderTimeout ? <span>响应头超时：{ac.responseHeaderTimeout}s</span> : null}
                      {ac.skipTlsVerify ? <Tag color="warning">已跳过上游 TLS 校验</Tag> : null}
                      {!!Object.keys(ac.requestHeaders || {}).length && (
                        <span>自定义请求头：{Object.keys(ac.requestHeaders || {}).join('、')}</span>
                      )}
                      {!!Object.keys(ac.responseHeaders || {}).length && (
                        <span>自定义响应头：{Object.keys(ac.responseHeaders || {}).join('、')}</span>
                      )}
                    </Space>
                  );
                },
              },
            ]}
          />
        )}
      </Drawer>
    </PageContainer>
  );
};

/** 新增/编辑表单。独立组件以便使用 Form 实例与依赖渲染。 */
const ModalFormWrapper: React.FC<{
  open: boolean;
  editing?: ProxyService;
  domains: BaseDomain[];
  manualCerts: Certificate[];
  preview: { fullDomain?: string; target?: string; note?: string };
  formRef: ReturnType<typeof Form.useForm>[0];
  onValuesChange: (values: FormValues) => void;
  onOpenChange: (open: boolean) => void;
  onFinish: (values: FormValues) => Promise<boolean>;
}> = ({ open, editing, domains, manualCerts, preview, formRef, onValuesChange, onOpenChange, onFinish }) => {
  const initialValues = useMemo(() => {
    if (editing) {
      return {
        name: editing.name,
        baseDomainId: editing.baseDomainId,
        subdomainMode: editing.subdomainMode || 'auto',
        subdomain: editing.subdomain,
        targetScheme: editing.targetScheme,
        targetHost: editing.targetHost,
        targetPort: editing.targetPort,
        tlsMode: editing.tlsMode,
        certificateId: editing.certificateId || undefined,
        enabled: editing.enabled,
        remark: editing.remark,
        advanced: {
          ...editing.advanced,
          requestHeadersText: stringifyHeaders(editing.advanced?.requestHeaders),
          responseHeadersText: stringifyHeaders(editing.advanced?.responseHeaders),
        },
      };
    }
    const def = domains.find((d) => d.isDefault) || domains[0];
    return {
      baseDomainId: def?.id,
      subdomainMode: 'auto',
      targetScheme: 'http',
      targetPort: 8080,
      tlsMode: 'inherit',
      enabled: true,
      advanced: { httpRedirect: true, skipTlsVerify: false },
    };
  }, [editing, domains, open]);

  // antd 的 preserve 默认开启，字段值会留在 form store 里，
  // initialValues 只对“还没有值”的字段生效，导致编辑时带入上一次新增的残留值。
  useEffect(() => {
    if (!open) return;
    formRef.resetFields();
    formRef.setFieldsValue(initialValues as never);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editing?.id]);

  return (
    <ModalForm
      form={formRef}
      title={editing ? `编辑代理 · ${editing.fullDomain}` : '新增代理'}
      open={open}
      onOpenChange={onOpenChange}
      initialValues={initialValues}
      onValuesChange={(_, all) => onValuesChange(all as FormValues)}
      onFinish={onFinish}
      submitter={{
        searchConfig: { submitText: editing ? '保存并生效' : '创建并启用' },
        resetButtonProps: { style: { display: 'none' } },
      }}
      modalProps={{ destroyOnClose: true, width: 760, maskClosable: false }}
      layout="vertical"
    >
      {!domains.length && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          message="还没有基础域名"
          description="请先在「基础域名」中添加域名，例如 a.domain.com，并在域名服务商配置 *.a.domain.com 的解析。"
        />
      )}

      <ProForm.Group>
        <ProFormText
          name="name"
          label="应用名称"
          width="sm"
          placeholder="例如 blog"
          tooltip="会作为默认子域名来源，无法转换为合法标签时自动使用随机串"
          rules={[{ required: true, message: '请输入应用名称' }]}
        />
        <ProFormSelect
          name="baseDomainId"
          label="基础域名"
          width="sm"
          options={domains.map((d) => ({
            label: `${d.domain}${d.isDefault ? '（默认）' : ''}${d.enabled ? '' : '（已禁用）'}`,
            value: d.id,
          }))}
          rules={[{ required: true, message: '请选择基础域名' }]}
        />
      </ProForm.Group>

      <ProFormRadio.Group
        name="subdomainMode"
        label="子域名分配方式"
        radioType="button"
        options={[
          { label: '按应用名称自动生成', value: 'auto' },
          { label: '随机生成', value: 'random' },
          { label: '手动指定', value: 'manual' },
        ]}
      />

      <ProFormDependency name={['subdomainMode']}>
        {({ subdomainMode }) =>
          subdomainMode === 'manual' ? (
            <ProFormText
              name="subdomain"
              label="子域名前缀"
              placeholder="例如 blog；填 @ 表示基础域名本身"
              extra="填 @ 表示把站点绑到根域（如 r.nxsir.cn）。注意泛域名证书不覆盖根域，需要为根域单独申请一张独立域名证书。"
              rules={[
                { required: true, message: '请输入子域名前缀' },
                {
                  pattern: /^(@|[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)$/,
                  message: '只能包含小写字母、数字与连字符，或以 @ 表示根域',
                },
              ]}
            />
          ) : null
        }
      </ProFormDependency>

      <ProForm.Group>
        <ProFormSelect
          name="targetScheme"
          label="目标协议"
          width="xs"
          options={[
            { label: 'HTTP', value: 'http' },
            { label: 'HTTPS', value: 'https' },
          ]}
        />
        <ProFormText
          name="targetHost"
          label="目标 IP 或主机名"
          width="sm"
          placeholder="192.168.1.10"
          rules={[{ required: true, message: '请输入目标地址' }]}
        />
        <ProFormDigit
          name="targetPort"
          label="目标端口"
          width="xs"
          min={1}
          max={65535}
          fieldProps={{ precision: 0 }}
          rules={[{ required: true, message: '请输入端口' }]}
        />
      </ProForm.Group>

      <ProFormSelect name="tlsMode" label="HTTPS 策略" options={tlsOptions} />

      <ProFormDependency name={['tlsMode']}>
        {({ tlsMode }) =>
          tlsMode === 'manual' ? (
            <ProFormSelect
              name="certificateId"
              label="选择证书"
              options={manualCerts.map((c) => ({
                label: `${c.name}（${c.primaryDomain} · 到期 ${c.notAfter?.slice(0, 10) || '-'}）`,
                value: c.id,
              }))}
              rules={[{ required: true, message: '请选择手动导入的证书' }]}
              extra="仅列出手动导入且未过期的证书；如需使用泛域名证书，请选择「使用泛域名证书」策略。"
            />
          ) : null
        }
      </ProFormDependency>

      {preview.fullDomain && (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            flexWrap: 'wrap',
            gap: 8,
            padding: '8px 12px',
            marginBottom: 16,
            borderRadius: 6,
            background: 'rgba(22, 119, 255, 0.06)',
            border: '1px solid rgba(22, 119, 255, 0.2)',
            fontSize: 13,
          }}
        >
          <Typography.Text code copyable>
            {`${editing?.appliedTlsMode === 'off' || formRef.getFieldValue('tlsMode') === 'off' ? 'http' : 'https'}://${preview.fullDomain}`}
          </Typography.Text>
          <span style={{ opacity: 0.45 }}>→</span>
          <Typography.Text code>{preview.target || '（尚未填写目标）'}</Typography.Text>
        </div>
      )}
      {preview.note && (
        <div style={{ fontSize: 12, color: '#d46b08', marginTop: -8, marginBottom: 16 }}>{preview.note}</div>
      )}

      <ProForm.Group>
        <ProFormSwitch name="enabled" label="启用该代理" />
        <ProFormText name="remark" label="备注" width="md" placeholder="可选" />
      </ProForm.Group>

      <Collapse
        ghost
        items={[
          {
            key: 'advanced',
            label: '高级设置（默认折叠）',
            children: (
              <>
                <ProForm.Group>
                  <ProFormSwitch
                    name={['advanced', 'httpRedirect']}
                    label="HTTP 自动跳转 HTTPS"
                    tooltip="仅在 HTTPS 生效时起作用"
                  />
                  <ProFormSwitch
                    name={['advanced', 'skipTlsVerify']}
                    label="跳过上游 TLS 校验"
                    tooltip="默认必须校验上游证书。仅在自签证书的内网环境中开启，存在中间人风险。"
                  />
                </ProForm.Group>
                <ProFormText
                  name={['advanced', 'hostHeader']}
                  label="自定义 Host 请求头"
                  placeholder="留空表示保留原始 Host"
                />
                <ProForm.Group>
                  <ProFormDigit
                    name={['advanced', 'connectTimeout']}
                    label="连接超时（秒）"
                    width="xs"
                    min={1}
                    max={300}
                    placeholder="使用系统默认"
                  />
                  <ProFormDigit
                    name={['advanced', 'responseHeaderTimeout']}
                    label="响应头超时（秒）"
                    width="xs"
                    min={1}
                    max={600}
                    placeholder="使用系统默认"
                  />
                </ProForm.Group>
                <ProFormTextArea
                  name={['advanced', 'requestHeadersText']}
                  label="自定义请求头"
                  placeholder={'每行一个，例如：\nX-Real-IP: $remote_addr'}
                  fieldProps={{ rows: 3 }}
                />
                <ProFormTextArea
                  name={['advanced', 'responseHeadersText']}
                  label="自定义响应头"
                  placeholder={'每行一个，例如：\nX-Frame-Options: SAMEORIGIN'}
                  fieldProps={{ rows: 3 }}
                />
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  WebSocket、SSE、流式响应与大文件上传默认支持，无需额外配置。
                </Typography.Text>
              </>
            ),
          },
        ]}
      />
    </ModalForm>
  );
};

export default ProxiesPage;
