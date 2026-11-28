import {
  CheckCircleOutlined,
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import {
  ModalForm,
  PageContainer,
  ProCard,
  ProDescriptions,
  ProForm,
  ProFormDigit,
  ProFormSelect,
  ProFormSwitch,
  ProFormText,
  ProTable,
} from '@ant-design/pro-components';
import type { ActionType, ProColumns } from '@ant-design/pro-components';
import {
  App,
  Alert,
  Button,
  Descriptions,
  Space,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import React, { useEffect, useRef, useState } from 'react';
import { dnsApi, domainApi, proxyApi, systemApi } from '@/services/api';
import type {
  BaseDomain,
  DNSProvider,
  Settings,
  SettingsResponse,
  SystemStatus,
} from '@/services/types';
import { formatBytes, formatTime, formatUptime } from '@/utils/format';

const SettingsPage: React.FC = () => {
  const { message, modal } = App.useApp();
  const dnsActionRef = useRef<ActionType>();
  const [data, setData] = useState<SettingsResponse>();
  const [domains, setDomains] = useState<BaseDomain[]>([]);
  const [providers, setProviders] = useState<DNSProvider[]>([]);
  const [status, setStatus] = useState<SystemStatus>();
  const [saving, setSaving] = useState(false);
  const [dnsOpen, setDnsOpen] = useState(false);
  const [editingDns, setEditingDns] = useState<DNSProvider>();
  const [testing, setTesting] = useState<number>();

  const refresh = async () => {
    try {
      const [s, d, p, st] = await Promise.all([
        systemApi.settings(),
        domainApi.list(),
        dnsApi.list(),
        systemApi.status(),
      ]);
      setData(s);
      setDomains(d.list);
      setProviders(p.list);
      setStatus(st);
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  useEffect(() => {
    refresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const save = async (patch: Partial<Settings>) => {
    if (!data) return false;
    setSaving(true);
    try {
      const res = await systemApi.saveSettings({ ...data.settings, ...patch });
      message.success('设置已保存，代理配置已重新加载');
      if (res.warning) message.warning(res.warning);
      await refresh();
      return true;
    } catch (err) {
      message.error((err as Error).message);
      return false;
    } finally {
      setSaving(false);
    }
  };

  const saveDns = async (values: {
    name: string;
    secretId?: string;
    secretKey?: string;
    enabled: boolean;
  }) => {
    try {
      if (editingDns) {
        await dnsApi.update(editingDns.id, values);
        message.success('DNS Provider 已更新');
      } else {
        await dnsApi.create({
          name: values.name,
          type: 'tencentcloud',
          secretId: values.secretId || '',
          secretKey: values.secretKey || '',
          enabled: values.enabled,
        });
        message.success('DNS Provider 已添加，凭据已加密存储');
      }
      setDnsOpen(false);
      setEditingDns(undefined);
      await refresh();
      dnsActionRef.current?.reload();
      return true;
    } catch (err) {
      message.error((err as Error).message);
      return false;
    }
  };

  const testDns = async (row: DNSProvider) => {
    setTesting(row.id);
    try {
      const res = await dnsApi.test(row.id);
      message.success(`凭据可用，读取到 ${res.recordCount} 条解析记录`);
      await refresh();
    } catch (err) {
      message.error((err as Error).message);
      await refresh();
    } finally {
      setTesting(undefined);
    }
  };

  const removeDns = (row: DNSProvider) => {
    modal.confirm({
      title: '删除 DNS Provider',
      content: `确认删除「${row.name}」？仍被泛域名证书引用时无法删除。`,
      okButtonProps: { danger: true },
      okText: '删除',
      cancelText: '取消',
      onOk: async () => {
        try {
          await dnsApi.remove(row.id);
          message.success('已删除');
          await refresh();
          dnsActionRef.current?.reload();
        } catch (err) {
          message.error((err as Error).message);
        }
      },
    });
  };

  const reloadEngine = async () => {
    try {
      await proxyApi.reload();
      message.success('代理配置已重新加载');
      await refresh();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const settings = data?.settings;
  const caps = data?.capabilities;

  const dnsColumns: ProColumns<DNSProvider>[] = [
    { title: '名称', dataIndex: 'name' },
    { title: '类型', dataIndex: 'type', render: () => <Tag color="blue">腾讯云 DNSPod</Tag> },
    { title: 'SecretId', dataIndex: 'secretIdHint', render: (v) => <Typography.Text code>{v as string}</Typography.Text> },
    {
      title: '启用',
      dataIndex: 'enabled',
      render: (v) => (v ? <Tag color="success">已启用</Tag> : <Tag>已停用</Tag>),
    },
    {
      title: '最近检测',
      dataIndex: 'lastCheckStatus',
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          <Tag color={row.lastCheckStatus === 'ok' ? 'success' : row.lastCheckStatus === 'failed' ? 'error' : 'default'}>
            {row.lastCheckStatus === 'ok' ? '可用' : row.lastCheckStatus === 'failed' ? '失败' : '未检测'}
          </Tag>
          {row.lastCheckError && (
            <Typography.Text type="danger" style={{ fontSize: 12 }}>
              {row.lastCheckError}
            </Typography.Text>
          )}
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {formatTime(row.lastCheckAt)}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '操作',
      valueType: 'option',
      width: 200,
      render: (_, row) => [
        <Button
          key="test"
          type="link"
          size="small"
          icon={<CheckCircleOutlined />}
          loading={testing === row.id}
          onClick={() => testDns(row)}
        >
          检测
        </Button>,
        <Button
          key="edit"
          type="link"
          size="small"
          icon={<EditOutlined />}
          onClick={() => {
            setEditingDns(row);
            setDnsOpen(true);
          }}
        >
          编辑
        </Button>,
        <Button key="del" type="link" size="small" danger icon={<DeleteOutlined />} onClick={() => removeDns(row)} />,
      ],
    },
  ];

  return (
    <PageContainer title="系统设置" subTitle="监听地址、管理端口与数据目录属于启动级配置，不在此处修改">
      <Tabs
        defaultActiveKey="basic"
        items={[
          {
            key: 'basic',
            label: '基础设置',
            children: (
              <ProCard bordered>
                <ProForm
                  key={`basic-${JSON.stringify(settings)}`}
                  loading={!settings}
                  initialValues={{
                    systemName: settings?.systemName,
                    defaultBaseDomainId: settings?.defaultBaseDomainId,
                    randomSubdomainLength: settings?.randomSubdomainLength,
                    reservedSubdomains: settings?.reservedSubdomains,
                    defaultConnectTimeout: settings?.defaultConnectTimeout,
                    defaultResponseHeaderTimeout: settings?.defaultResponseHeaderTimeout,
                    logRetentionDays: settings?.logRetentionDays,
                    healthCheckInterval: settings?.healthCheckInterval,
                    allowPrivateTargets: settings?.allowPrivateTargets,
                  }}
                  submitter={{ searchConfig: { submitText: '保存设置' }, resetButtonProps: false }}
                  onFinish={async (values) => save(values as Partial<Settings>)}
                  loading={saving}
                >
                  <ProForm.Group>
                    <ProFormText
                      name="systemName"
                      label="系统名称"
                      width="sm"
                      rules={[{ required: true, message: '请输入系统名称' }, { max: 32 }]}
                    />
                    <ProFormSelect
                      name="defaultBaseDomainId"
                      label="默认基础域名"
                      width="sm"
                      options={domains.map((d) => ({ label: d.domain, value: d.id }))}
                      extra="新增代理时默认选中"
                    />
                  </ProForm.Group>
                  <ProForm.Group>
                    <ProFormDigit
                      name="randomSubdomainLength"
                      label="随机子域名长度"
                      width="xs"
                      min={4}
                      max={32}
                      extra="4-32 位"
                    />
                    <ProFormDigit
                      name="defaultConnectTimeout"
                      label="默认连接超时（秒）"
                      width="xs"
                      min={1}
                      max={300}
                    />
                    <ProFormDigit
                      name="defaultResponseHeaderTimeout"
                      label="默认响应头超时（秒）"
                      width="xs"
                      min={1}
                      max={600}
                    />
                  </ProForm.Group>
                  <ProForm.Group>
                    <ProFormDigit
                      name="logRetentionDays"
                      label="日志保留天数"
                      width="xs"
                      min={1}
                      max={3650}
                    />
                    <ProFormDigit
                      name="healthCheckInterval"
                      label="健康检查间隔（秒）"
                      width="xs"
                      min={15}
                      max={3600}
                      extra="仅对已启用的代理定时探测"
                    />
                    <ProFormSwitch name="allowPrivateTargets" label="允许代理内网地址" />
                  </ProForm.Group>
                  <ProFormSelect
                    name="reservedSubdomains"
                    label="保留子域名"
                    mode="tags"
                    fieldProps={{ tokenSeparators: [',', ' '] }}
                    extra="这些前缀不允许分配给代理，避免与常见服务或管理入口冲突。输入后回车添加。"
                  />
                </ProForm>
              </ProCard>
            ),
          },
          {
            key: 'https',
            label: 'HTTPS 与 ACME',
            children: (
              <ProCard bordered>
                <Alert
                  type="info"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message="证书申请由内置代理引擎（Caddy）完成"
                  description={
                    <Space direction="vertical" size={2}>
                      <span>独立域名使用 HTTP-01：需要域名解析到本机且公网 80 端口可达。</span>
                      <span>泛域名只能使用 DNS-01：需要配置 DNS Provider；泛域名证书不覆盖主域名本身。</span>
                      <span>
                        当前监听：HTTP {caps?.httpAddr}、HTTPS {caps?.httpsAddr}
                        {caps?.acmePortsOk ? '（满足 80/443）' : '（非 80/443，真实签发不可用）'}
                      </span>
                    </Space>
                  }
                />
                <ProForm
                  key={`https-${JSON.stringify(settings)}`}
                  loading={!settings}
                  initialValues={{
                    defaultTlsStrategy: settings?.defaultTlsStrategy,
                    acmeProvider: settings?.acmeProvider,
                    acmeEmail: settings?.acmeEmail,
                    acmeStaging: settings?.acmeStaging,
                    defaultDnsProviderId: settings?.defaultDnsProviderId,
                    certExpiryWarningDays: settings?.certExpiryWarningDays,
                    httpRedirectDefault: settings?.httpRedirectDefault,
                    extraBlockedCidrs: settings?.extraBlockedCidrs,
                  }}
                  submitter={{ searchConfig: { submitText: '保存设置' }, resetButtonProps: false }}
                  onFinish={async (values) => save(values as Partial<Settings>)}
                >
                  <ProForm.Group>
                    <ProFormSelect
                      name="defaultTlsStrategy"
                      label="默认 HTTPS 策略"
                      width="sm"
                      options={[
                        { label: '自动申请独立证书', value: 'auto' },
                        { label: '使用泛域名证书', value: 'wildcard' },
                        { label: '仅 HTTP', value: 'off' },
                      ]}
                      extra="基础域名未单独设置时使用"
                    />
                    <ProFormSelect
                      name="acmeProvider"
                      label="ACME 服务商"
                      width="xs"
                      options={[
                        { label: "Let's Encrypt", value: 'letsencrypt' },
                        { label: 'ZeroSSL', value: 'zerossl' },
                      ]}
                    />
                    <ProFormDigit
                      name="certExpiryWarningDays"
                      label="证书过期提醒（天）"
                      width="xs"
                      min={1}
                      max={365}
                    />
                  </ProForm.Group>
                  <ProForm.Group>
                    <ProFormText
                      name="acmeEmail"
                      label="ACME 联系邮箱"
                      width="sm"
                      placeholder="admin@example.com"
                      rules={[{ type: 'email', message: '邮箱格式不正确' }]}
                      extra="CA 用于到期通知与账户找回，建议填写"
                    />
                    <ProFormSwitch
                      name="acmeStaging"
                      label="使用 ACME 测试环境"
                      tooltip="开启后仅使用 Let's Encrypt 测试环境，签发的证书不被浏览器信任，可避免触发生产频率限制"
                    />
                    <ProFormSwitch name="httpRedirectDefault" label="默认 HTTP 跳转 HTTPS" />
                  </ProForm.Group>
                  <ProFormSelect
                    name="defaultDnsProviderId"
                    label="默认 DNS Provider"
                    options={providers.map((p) => ({ label: p.name, value: p.id }))}
                    extra="申请泛域名证书时的默认选择"
                  />
                  <ProFormSelect
                    name="extraBlockedCidrs"
                    label="额外禁止的目标地址段"
                    mode="tags"
                    fieldProps={{ tokenSeparators: [',', ' '] }}
                    extra="在内置的云元数据等敏感地址之外，追加禁止代理的 CIDR，例如 10.0.0.5/32"
                  />
                </ProForm>
              </ProCard>
            ),
          },
          {
            key: 'dns',
            label: 'DNS Provider',
            children: (
              <ProCard
                bordered
                title="腾讯云 DNSPod"
                extra={
                  <Button
                    type="primary"
                    icon={<PlusOutlined />}
                    onClick={() => {
                      setEditingDns(undefined);
                      setDnsOpen(true);
                    }}
                  >
                    添加 Provider
                  </Button>
                }
              >
                <Alert
                  type="warning"
                  showIcon
                  style={{ marginBottom: 16 }}
                  message="凭据仅用于 ACME DNS-01 验证"
                  description="SecretId / SecretKey 使用 AES-256-GCM 加密后存入数据库，主密钥保存在独立文件中；接口只返回脱敏后的 SecretId，日志不记录密钥。"
                />
                <ProTable<DNSProvider>
                  actionRef={dnsActionRef}
                  rowKey="id"
                  search={false}
                  options={false}
                  pagination={false}
                  dataSource={providers}
                  columns={dnsColumns}
                  locale={{ emptyText: '尚未配置 DNS Provider，泛域名证书需要先添加' }}
                />
              </ProCard>
            ),
          },
          {
            key: 'status',
            label: '系统状态',
            children: (
              <Space direction="vertical" size={16} style={{ width: '100%' }}>
                <ProCard
                  bordered
                  title="运行状态"
                  extra={
                    <Space>
                      <Button icon={<ReloadOutlined />} onClick={reloadEngine}>
                        重新加载代理配置
                      </Button>
                      <Button onClick={refresh}>刷新</Button>
                    </Space>
                  }
                >
                  <ProDescriptions column={{ xs: 1, sm: 2, md: 3 }} dataSource={status || {}} emptyText="-">
                    <ProDescriptions.Item label="程序版本">
                      {status?.version.version} ({status?.version.commit})
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="运行时间">
                      {status ? formatUptime(status.uptimeSeconds) : '-'}
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="启动时间">
                      {formatTime(status?.startedAt)}
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="代理引擎">
                      <Tag color={status?.engine.running ? 'success' : 'error'}>
                        {status?.engine.running ? '运行中' : '未运行'}
                      </Tag>
                      {status?.engine.lastError ? (
                        <Typography.Text type="danger" style={{ fontSize: 12 }}>
                          {status.engine.lastError}
                        </Typography.Text>
                      ) : null}
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="配置版本">
                      {status?.engine.configVersion ?? 0}
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="已发布域名">
                      {status?.engine.publishedHosts ?? 0}
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="数据库">
                      <Tag color={status?.database.ok ? 'success' : 'error'}>
                        {status?.database.ok ? '正常' : '异常'}
                      </Tag>
                      {status ? formatBytes(status.database.sizeBytes) : ''}
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="证书统计">
                      共 {status?.certificates.total ?? 0}，有效 {status?.certificates.issued ?? 0}，失败{' '}
                      {status?.certificates.failed ?? 0}
                    </ProDescriptions.Item>
                    <ProDescriptions.Item label="持久化目录">
                      <Tag color={status?.storage.writable ? 'success' : 'error'}>
                        {status?.storage.writable ? '可写' : '不可写'}
                      </Tag>
                      {status?.storage.dataDir}
                    </ProDescriptions.Item>
                  </ProDescriptions>
                </ProCard>

                <ProCard bordered title="监听与访问">
                  <Descriptions column={{ xs: 1, sm: 2 }} size="small" bordered>
                    <Descriptions.Item label="HTTP 代理">{status?.listeners.http}</Descriptions.Item>
                    <Descriptions.Item label="HTTPS 代理">{status?.listeners.https}</Descriptions.Item>
                    <Descriptions.Item label="管理面板">{status?.listeners.admin}</Descriptions.Item>
                    <Descriptions.Item label="ACME 环境">
                      {status?.acme.staging ? '测试环境（staging）' : '生产环境'}
                    </Descriptions.Item>
                    <Descriptions.Item label="证书存储">{status?.storage.certificatesDir}</Descriptions.Item>
                    <Descriptions.Item label="日志目录">{status?.storage.logsDir}</Descriptions.Item>
                    <Descriptions.Item label="主密钥来源">{status?.storage.masterKeySource}</Descriptions.Item>
                    <Descriptions.Item label="Caddy Admin API">已关闭（不监听 2019）</Descriptions.Item>
                  </Descriptions>
                </ProCard>
              </Space>
            ),
          },
        ]}
      />

      <ModalForm
        title={editingDns ? `编辑 DNS Provider · ${editingDns.name}` : '添加 DNS Provider'}
        open={dnsOpen}
        onOpenChange={(v) => {
          setDnsOpen(v);
          if (!v) setEditingDns(undefined);
        }}
        modalProps={{ destroyOnClose: true, width: 520 }}
        initialValues={
          editingDns
            ? { name: editingDns.name, secretId: '', secretKey: '', enabled: editingDns.enabled }
            : { enabled: true }
        }
        onFinish={saveDns}
        submitter={{ searchConfig: { submitText: editingDns ? '保存' : '添加' } }}
      >
        <ProFormText
          name="name"
          label="名称"
          placeholder="例如 腾讯云主账号"
          rules={[{ required: true, message: '请输入名称' }]}
        />
        <ProFormText
          name="secretId"
          label="SecretId"
          placeholder={editingDns ? `留空保持不变（当前 ${editingDns.secretIdHint}）` : 'AKID...'}
          rules={editingDns ? [] : [{ required: true, message: '请输入 SecretId' }]}
        />
        <ProFormText.Password
          name="secretKey"
          label="SecretKey"
          placeholder={editingDns ? '留空保持不变' : '请输入 SecretKey'}
          rules={editingDns ? [] : [{ required: true, message: '请输入 SecretKey' }]}
        />
        <ProFormSwitch name="enabled" label="启用" />
        <Alert
          type="info"
          showIcon
          message="建议使用仅具备 DNSPod 解析权限的子账号密钥"
          description="凭据加密存储，仅用于 ACME DNS-01 验证时创建/清理 TXT 记录，不会用于创建业务解析记录。"
        />
      </ModalForm>
    </PageContainer>
  );
};

export default SettingsPage;
