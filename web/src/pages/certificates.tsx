import {
  CheckCircleOutlined,
  CloudDownloadOutlined,
  CopyOutlined,
  DeleteOutlined,
  PlusOutlined,
  ReloadOutlined,
  SwapOutlined,
} from '@ant-design/icons';
import {
  ModalForm,
  PageContainer,
  ProDescriptions,
  ProFormDependency,
  ProFormRadio,
  ProFormSelect,
  ProFormText,
  ProFormTextArea,
  ProTable,
} from '@ant-design/pro-components';
import type { ActionType, ProColumns } from '@ant-design/pro-components';
import {
  App,
  Alert,
  Button,
  Drawer,
  Modal,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import React, { useEffect, useRef, useState } from 'react';
import { certApi, dnsApi, domainApi, proxyApi } from '@/services/api';
import type { BaseDomain, Certificate, DNSProvider, ProxyService } from '@/services/types';
import { CertStatusTag, TLSModeTag } from '@/components/StatusTag';
import { daysLeft, formatTime } from '@/utils/format';

const typeLabels: Record<string, { color: string; text: string }> = {
  acme_single: { color: 'blue', text: 'ACME 独立域名' },
  acme_wildcard: { color: 'purple', text: 'ACME 泛域名' },
  manual: { color: 'cyan', text: '手动导入' },
};

const CertificatesPage: React.FC = () => {
  const { message, modal } = App.useApp();
  const actionRef = useRef<ActionType>();
  const [domains, setDomains] = useState<BaseDomain[]>([]);
  const [providers, setProviders] = useState<DNSProvider[]>([]);
  const [proxies, setProxies] = useState<ProxyService[]>([]);
  const [warningDays, setWarningDays] = useState(30);
  const [requestOpen, setRequestOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [replacing, setReplacing] = useState<Certificate>();
  const [detail, setDetail] = useState<Certificate>();
  const [pem, setPem] = useState<string>();
  const [related, setRelated] = useState<ProxyService[]>([]);
  const [hasPending, setHasPending] = useState(false);
  const [manualCert, setManualCert] = useState<Certificate>();
  const [confirming, setConfirming] = useState(false);

  const loadMeta = async () => {
    try {
      const [d, p, px] = await Promise.all([
        domainApi.list(),
        dnsApi.list(),
        proxyApi.list({ page: 1, pageSize: 200 }),
      ]);
      setDomains(d.list);
      setProviders(p.list);
      setProxies(px.list);
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  useEffect(() => {
    loadMeta();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const openDetail = async (row: Certificate) => {
    setDetail(row);
    setPem(undefined);
    setRelated([]);
    try {
      const [p, r] = await Promise.all([certApi.pem(row.id), certApi.proxies(row.id)]);
      setPem(p.pem);
      setRelated(r.list);
    } catch {
      // 证书文件可能尚未落盘（申请中），不阻塞详情展示
    }
  };

  const retry = async (row: Certificate) => {
    try {
      await certApi.retry(row.id);
      message.success('已重新提交申请，签发由内置引擎异步完成');
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const renew = async (row: Certificate) => {
    try {
      await certApi.renew(row.id);
      message.success('已发起续期，请按提示添加新的 TXT 记录');
      actionRef.current?.reload();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const remove = (row: Certificate) => {
    modal.confirm({
      title: '删除证书',
      content: `确认删除「${row.name}」？仍被代理引用时无法删除。`,
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        try {
          await certApi.remove(row.id);
          message.success('已删除');
          actionRef.current?.reload();
        } catch (err) {
          message.error((err as Error).message);
        }
      },
    });
  };

  const columns: ProColumns<Certificate>[] = [
    {
      title: '证书',
      dataIndex: 'name',
      width: 270,
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          <Typography.Text strong ellipsis style={{ maxWidth: 220 }}>
            {row.name}
          </Typography.Text>
          <Typography.Text type="secondary" copyable={{ text: row.primaryDomain }} style={{ fontSize: 12 }}>
            {row.primaryDomain}
          </Typography.Text>
          {(() => {
            const list = row.sans || [];
            const extra = list.filter((s) => s !== row.primaryDomain);
            if (!extra.length) return null;
            return (
              <Typography.Text type="secondary" style={{ fontSize: 12 }} ellipsis={{ tooltip: extra.join('、') }}>
                覆盖 {list.length} 个域名
              </Typography.Text>
            );
          })()}
        </Space>
      ),
    },
    {
      title: '类型',
      dataIndex: 'type',
      width: 110,
      valueType: 'select',
      valueEnum: { acme_single: 'ACME 独立', acme_wildcard: 'ACME 泛域名', manual: '手动导入' },
      render: (_, row) => {
        const item = typeLabels[row.type] || { color: 'default', text: row.type };
        return <Tag color={item.color}>{item.text}</Tag>;
      },
    },
    {
      title: '到期时间',
      dataIndex: 'notAfter',
      hideInSearch: true,
      width: 175,
      render: (_, row) => {
        const left = daysLeft(row.notAfter);
        if (!row.notAfter) return '-';
        const danger = left !== null && left <= warningDays;
        return (
          <Space direction="vertical" size={0}>
            <span>{formatTime(row.notAfter)}</span>
            <Typography.Text type={danger ? 'danger' : 'secondary'} style={{ fontSize: 12 }}>
              {left === null ? '' : left < 0 ? `已过期 ${-left} 天` : `剩余 ${left} 天`}
            </Typography.Text>
          </Space>
        );
      },
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 200,
      valueType: 'select',
      valueEnum: {
        issued: '已签发',
        pending: '等待申请',
        issuing: '正在申请',
        renewing: '正在续期',
        failed: '申请失败',
        expired: '已过期',
        awaiting_dns: '等待添加解析',
        disabled: '未启用',
      },
      render: (_, row) => (
        <Space direction="vertical" size={2}>
          <CertStatusTag status={row.status} error={row.lastError} />
          {!row.autoRenew && row.challengeMode === 'manual' && ['issued', 'expired'].includes(row.status) && (
            <Tooltip title="90 天有效期，到期前需手动点「续期」并重新添加一次 TXT 记录">
              <Tag color="warning" style={{ marginInlineEnd: 0 }}>
                需手动续期
              </Tag>
            </Tooltip>
          )}
          {row.autoRenew && <Tag color="success">自动续期</Tag>}
        </Space>
      ),
    },
    {
      title: '关键词',
      dataIndex: 'keyword',
      hideInTable: true,
      fieldProps: { placeholder: '名称 / 域名' },
    },
    {
      title: '操作',
      valueType: 'option',
      width: 200,
      fixed: 'right',
      render: (_, row) => [
        <Button key="detail" type="link" size="small" onClick={() => openDetail(row)}>
          详情
        </Button>,
        row.status === 'awaiting_dns' && (
          <Tooltip key="dns" title="去添加/确认 TXT 记录">
            <Button type="link" size="small" icon={<CheckCircleOutlined />} onClick={() => setManualCert(row)} />
          </Tooltip>
        ),
        row.challengeMode === 'manual' && ['issued', 'expired'].includes(row.status) && (
          <Tooltip key="renew" title="重新签发，旧证书在签发成功前继续使用">
            <Button type="link" size="small" icon={<ReloadOutlined />} onClick={() => renew(row)} />
          </Tooltip>
        ),
        row.status === 'failed' && (
          <Tooltip key="retry" title="重试申请">
            <Button type="link" size="small" icon={<ReloadOutlined />} onClick={() => retry(row)} />
          </Tooltip>
        ),
        row.type === 'manual' && (
          <Tooltip key="replace" title="替换证书内容">
            <Button
              type="link"
              size="small"
              icon={<SwapOutlined />}
              onClick={() => {
                setReplacing(row);
                setImportOpen(true);
              }}
            />
          </Tooltip>
        ),
        <Tooltip key="delete" title="删除">
          <Button type="link" size="small" danger icon={<DeleteOutlined />} onClick={() => remove(row)} />
        </Tooltip>,
      ],
    },
  ];

  return (
    <PageContainer
      title="证书管理"
      subTitle="自动证书由引擎申请与续期；手动添加 TXT 方式需在到期前点「续期」；手动导入证书需自行替换"
      extra={[
        <Button key="import" icon={<CloudDownloadOutlined />} onClick={() => { setReplacing(undefined); setImportOpen(true); }}>
          导入证书
        </Button>,
        <Button key="request" type="primary" icon={<PlusOutlined />} onClick={() => setRequestOpen(true)}>
          申请证书
        </Button>,
      ]}
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="关于两种验证方式"
        description={
          <Space direction="vertical" size={2}>
            <span>独立域名证书使用 HTTP-01：域名需解析到本机，且公网 80 端口可达，无需 DNS API 密钥。</span>
            <span>泛域名证书（*.a.domain.com）只能使用 DNS-01：可用 DNS Provider 全自动，或选择「手动添加 TXT 记录」自己加一条解析。</span>
            <span>注意：*.a.domain.com 不覆盖 a.domain.com 本身，也不覆盖更深层级（如 x.y.a.domain.com）。</span>
          </Space>
        }
      />

      <ProTable<Certificate>
        actionRef={actionRef}
        rowKey="id"
        columns={columns}
        cardBordered
        scroll={{ x: 980 }}
        polling={hasPending ? 5000 : undefined}
        request={async (params) => {
          try {
            const res = await certApi.list({
              page: params.current,
              pageSize: params.pageSize,
              type: params.type,
              status: params.status,
              keyword: params.keyword,
            });
            setWarningDays(res.warningDays ?? 30);
            const pending = res.list.some((c) =>
              ['pending', 'issuing', 'renewing', 'awaiting_dns'].includes(c.status),
            );
            setHasPending(pending);
            return { data: res.list, total: res.total, success: true };
          } catch (err) {
            message.error((err as Error).message);
            return { data: [], total: 0, success: false };
          }
        }}
        search={{ labelWidth: 'auto' }}
        options={{ density: false, setting: false }}
        pagination={{ defaultPageSize: 20 }}
        locale={{ emptyText: '还没有证书' }}
      />

      {/* 申请证书 */}
      <ModalForm
        title="申请证书"
        open={requestOpen}
        onOpenChange={setRequestOpen}
        modalProps={{ destroyOnClose: true, width: 620 }}
        initialValues={{ type: 'acme_wildcard', challengeMode: 'auto' }}
        submitter={{ searchConfig: { submitText: '提交申请' } }}
        onFinish={async (values) => {
          try {
            const created = await certApi.request({
              type: values.type,
              challengeMode: values.challengeMode === 'manual' ? 'manual' : 'auto',
              domain: values.domain,
              baseDomainId: values.baseDomainId,
              dnsProviderId: values.dnsProviderId,
              name: values.name,
              remark: values.remark,
            });
            setRequestOpen(false);
            actionRef.current?.reload();
            if (values.challengeMode === 'manual') {
              setManualCert(created);
              message.info('请按提示添加 DNS 解析记录，然后点击「开始验证」');
            } else {
              message.success('申请已提交，签发完成后状态会自动更新');
            }
            return true;
          } catch (err) {
            message.error((err as Error).message);
            return false;
          }
        }}
      >
        <ProFormRadio.Group
          name="type"
          label="证书类型"
          radioType="button"
          options={[
            { label: '泛域名证书（DNS-01）', value: 'acme_wildcard' },
            { label: '独立域名证书（HTTP-01）', value: 'acme_single' },
          ]}
        />
        <ProFormRadio.Group
          name="challengeMode"
          label="验证方式"
          radioType="button"
          options={[
            { label: '自动（HTTP-01 / DNS API）', value: 'auto' },
            { label: '手动添加 TXT 记录', value: 'manual' },
          ]}
          extra="手动方式不需要 DNS API 密钥，任何域名商都可用：系统给出 TXT 记录，你添加后点击开始验证"
        />
        <ProFormDependency name={['type', 'challengeMode']}>
          {({ type, challengeMode }) =>
            type === 'acme_wildcard' ? (
              <>
                <ProFormSelect
                  name="baseDomainId"
                  label="基础域名"
                  options={domains.map((d) => ({ label: `${d.domain} → *.${d.domain}`, value: d.id }))}
                  rules={[{ required: true, message: '请选择基础域名' }]}
                />
                {challengeMode === 'manual' ? (
                  <Alert
                    type="info"
                    showIcon
                    style={{ marginBottom: 16 }}
                    message="提交后会给出需要添加的 TXT 记录（_acme-challenge.*.域名）"
                    description="泛域名只能使用 DNS 验证。添加记录后回到本页点击「验证」即可；同一张泛域名证书可供该基础域名下所有代理共用。"
                  />
                ) : (
                  <ProFormSelect
                    name="dnsProviderId"
                    label="DNS Provider"
                    options={providers.map((p) => ({ label: `${p.name}（${p.type}）`, value: p.id }))}
                    extra={
                      providers.length
                        ? '用于 DNS-01 验证，凭据已加密存储'
                        : '尚未配置 DNS Provider，可改用「手动添加 TXT 记录」，或先到「系统设置 → DNS Provider」添加腾讯云凭据'
                    }
                    rules={providers.length ? [{ required: true, message: '请选择 DNS Provider' }] : []}
                  />
                )}
              </>
            ) : (
              <ProFormSelect
                name="domain"
                label="代理域名"
                options={proxies
                  .filter((p) => p.enabled)
                  .map((p) => ({ label: `${p.fullDomain}（${p.name}）`, value: p.fullDomain }))}
                extra={
                  challengeMode === 'manual'
                    ? '手动方式下，即使 80 端口不可达也能签发'
                    : '只有已注册且 HTTPS 策略为「自动申请」的域名才能申请独立证书'
                }
                rules={[{ required: true, message: '请选择要申请证书的域名' }]}
              />
            )
          }
        </ProFormDependency>
        <ProFormText name="name" label="证书名称（可选）" placeholder="留空自动使用域名" />
        <ProFormTextArea name="remark" label="备注" placeholder="可选" />
      </ModalForm>

      {/* 导入 / 替换证书 */}
      <ModalForm
        title={replacing ? `替换证书内容 · ${replacing.name}` : '导入手动证书'}
        open={importOpen}
        onOpenChange={(v) => {
          setImportOpen(v);
          if (!v) setReplacing(undefined);
        }}
        modalProps={{ destroyOnClose: true, width: 720 }}
        submitter={{ searchConfig: { submitText: replacing ? '替换并生效' : '导入并生效' } }}
        onFinish={async (values) => {
          try {
            if (replacing) {
              await certApi.replace(replacing.id, {
                certPem: values.certPem,
                keyPem: values.keyPem,
                remark: values.remark,
              });
              message.success('证书已替换并重新加载');
            } else {
              await certApi.import({
                name: values.name,
                certPem: values.certPem,
                keyPem: values.keyPem,
                remark: values.remark,
              });
              message.success('证书已导入');
            }
            setImportOpen(false);
            setReplacing(undefined);
            actionRef.current?.reload();
            return true;
          } catch (err) {
            message.error((err as Error).message);
            return false;
          }
        }}
      >
        {!replacing && <ProFormText name="name" label="证书名称" placeholder="例如 通配符-主站" rules={[{ required: true, message: '请输入证书名称' }]} />}
        <ProFormTextArea
          name="certPem"
          label="PEM 证书链"
          placeholder={'-----BEGIN CERTIFICATE-----\n（站点证书在前，中间证书在后）\n-----END CERTIFICATE-----'}
          fieldProps={{ rows: 7 }}
          rules={[{ required: true, message: '请粘贴证书内容' }]}
        />
        <ProFormTextArea
          name="keyPem"
          label="PEM 私钥"
          placeholder={'-----BEGIN PRIVATE KEY-----'}
          fieldProps={{ rows: 6 }}
          extra="私钥仅用于写入本地受保护文件，接口与日志都不会返回或记录"
          rules={[{ required: true, message: '请粘贴私钥内容' }]}
        />
        <ProFormTextArea name="remark" label="备注" placeholder="可选" />
      </ModalForm>

      {/* 手动 DNS 验证：展示需要添加的 TXT 记录 */}
      <Modal
        title="添加 DNS 解析记录"
        open={!!manualCert}
        onCancel={() => setManualCert(undefined)}
        confirmLoading={confirming}
        okText="我已添加，开始验证"
        cancelText="稍后处理"
        width={680}
        destroyOnClose
        onOk={async () => {
          if (!manualCert) return;
          setConfirming(true);
          try {
            await certApi.confirmDNS(manualCert.id);
            message.success('已提交验证，正在向 CA 申请证书，请稍候');
            setManualCert(undefined);
            actionRef.current?.reload();
          } catch (err) {
            message.error((err as Error).message);
          } finally {
            setConfirming(false);
          }
        }}
      >
        <Space direction="vertical" size={16} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            message="在域名服务商处为下面的名称添加一条 TXT 记录"
            description="添加后通常 1 分钟内生效；若域名商要求只填「主机记录」，请去掉域名后缀部分。验证通过后这条记录可以删除。"
          />
          <ProDescriptions
            column={1}
            bordered
            size="small"
            dataSource={manualCert || {}}
            columns={[
              { title: '记录类型', render: () => <Tag color="blue">TXT</Tag> },
              {
                title: '主机记录',
                dataIndex: 'dnsRecordName',
                render: (v) => <Typography.Text copyable code>{String(v || '-')}</Typography.Text>,
              },
              {
                title: '记录值',
                dataIndex: 'dnsRecordValue',
                render: (v) => (
                  <Typography.Paragraph copyable code style={{ marginBottom: 0, wordBreak: 'break-all' }}>
                    {String(v || '正在生成…')}
                  </Typography.Paragraph>
                ),
              },
              {
                title: '等待截止',
                dataIndex: 'awaitUntil',
                render: (v) => (v ? `${formatTime(v as string)} 前完成添加` : '-'),
              },
            ]}
          />
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            点击「我已添加，开始验证」后，CA 会立即校验这条记录；若提示失败，多为记录尚未生效，可稍后用「重试」重新发起。
          </Typography.Text>
        </Space>
      </Modal>

      {/* 详情抽屉 */}
      <Drawer width={680} open={!!detail} onClose={() => setDetail(undefined)} title={detail?.name || '证书详情'}>
        {detail && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            <ProDescriptions<Certificate>
              column={1}
              bordered
              size="small"
              dataSource={detail}
              columns={[
                { title: '主域名', dataIndex: 'primaryDomain' },
                { title: '类型', dataIndex: 'type', render: (_, r) => typeLabels[r.type]?.text || r.type },
                {
                  title: '验证方式',
                  dataIndex: 'challengeMode',
                  render: (v) => (v === 'manual' ? '手动添加 TXT 记录' : '自动（引擎完成）'),
                },
                {
                  title: '待添加的 TXT',
                  dataIndex: 'dnsRecordName',
                  render: (v, r) =>
                    v ? (
                      <Space direction="vertical" size={2}>
                        <Typography.Text copyable code>{String(v)}</Typography.Text>
                        <Typography.Text copyable code style={{ wordBreak: 'break-all' }}>
                          {r.dnsRecordValue || '-'}
                        </Typography.Text>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          添加后回到列表点「验证」
                        </Typography.Text>
                      </Space>
                    ) : (
                      '-'
                    ),
                },
                {
                  title: '验证方式',
                  dataIndex: 'challengeMode',
                  render: (v) => (v === 'manual' ? '手动添加 TXT 记录' : '自动（引擎完成）'),
                },
                {
                  title: '待添加的 TXT',
                  dataIndex: 'dnsRecordName',
                  render: (v, r) =>
                    v ? (
                      <Space direction="vertical" size={2}>
                        <Typography.Text copyable code>{String(v)}</Typography.Text>
                        <Typography.Text copyable code style={{ wordBreak: 'break-all' }}>
                          {r.dnsRecordValue || '-'}
                        </Typography.Text>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          添加后回到列表点「验证」
                        </Typography.Text>
                      </Space>
                    ) : (
                      '-'
                    ),
                },
                { title: '状态', dataIndex: 'status', render: (_, r) => <CertStatusTag status={r.status} error={r.lastError} /> },
                { title: '签发机构', dataIndex: 'issuer', render: (v) => (v as string) || '-' },
                { title: '序列号', dataIndex: 'serial', copyable: true, render: (v) => (v as string) || '-' },
                { title: '签发时间', dataIndex: 'notBefore', render: (v) => formatTime(v as string) },
                { title: '到期时间', dataIndex: 'notAfter', render: (v) => formatTime(v as string) },
                { title: '最近续期', dataIndex: 'renewedAt', render: (v) => formatTime(v as string) },
                { title: 'SHA-256', dataIndex: 'fingerprint', copyable: true, ellipsis: true },
                { title: '失败原因', dataIndex: 'lastError', render: (v) => (v as string) || '-' },
              ]}
            />

            <div>
              <Space style={{ marginBottom: 8 }}>
                <Typography.Text strong>证书公钥内容</Typography.Text>
                <Tooltip title="复制完整 PEM 证书链">
                  <Button
                    size="small"
                    icon={<CopyOutlined />}
                    disabled={!pem}
                    onClick={() => {
                      navigator.clipboard?.writeText(pem || '').then(() => message.success('已复制'));
                    }}
                  >
                    复制
                  </Button>
                </Tooltip>
              </Space>
              <Typography.Paragraph
                code
                style={{ maxHeight: 220, overflow: 'auto', whiteSpace: 'pre-wrap', marginBottom: 0 }}
              >
                {pem || '（证书文件尚未生成）'}
              </Typography.Paragraph>
            </div>

            <div>
              <Typography.Text strong>关联代理（{related.length}）</Typography.Text>
              <ProTable<ProxyService>
                style={{ marginTop: 8 }}
                rowKey="id"
                search={false}
                options={false}
                pagination={false}
                size="small"
                dataSource={related}
                locale={{ emptyText: '暂无代理引用该证书' }}
                columns={[
                  { title: '域名', dataIndex: 'fullDomain' },
                  { title: 'HTTPS 策略', dataIndex: 'tlsMode', render: (_, r) => <TLSModeTag mode={r.tlsMode} /> },
                ]}
              />
            </div>
          </Space>
        )}
      </Drawer>
    </PageContainer>
  );
};

export default CertificatesPage;
