import { ProForm, ProFormText } from '@ant-design/pro-components';
import { history } from '@umijs/max';
import { Alert, App, Button, Card, Space, Typography } from 'antd';
import React, { useEffect, useState } from 'react';
import { AuthShell } from '@/components/AuthShell';
import { authApi } from '@/services/api';

/** 首次运行引导：创建管理员账号。 */
const SetupPage: React.FC = () => {
  const { message } = App.useApp();
  const [ready, setReady] = useState(false);
  const [systemName, setSystemName] = useState('ProxyGate');

  useEffect(() => {
    authApi
      .status()
      .then((s) => {
        setSystemName(s.systemName || 'ProxyGate');
        if (s.initialized) {
          history.replace('/user/login');
          return;
        }
        setReady(true);
      })
      .catch(() => message.error('无法连接后端服务，请确认服务已启动'));
  }, [message]);

  return (
    <AuthShell footer="系统不提供默认账号密码，请在此设置专属管理员">
      <Card title={`初始化 ${systemName}`} bordered>
        <Space direction="vertical" size={16} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            message="首次使用需要创建一个管理员账号"
            description="该账号用于登录管理面板。密码使用 bcrypt 加盐哈希存储，系统中不存在硬编码的默认密码。"
          />
          {ready && (
            <ProForm
              submitter={{
                searchConfig: { submitText: '创建并登录' },
                resetButtonProps: { style: { display: 'none' } },
                render: (props, dom) => <div style={{ textAlign: 'right' }}>{dom}</div>,
              }}
              onFinish={async (values) => {
                try {
                  await authApi.setup({
                    username: values.username as string,
                    password: values.password as string,
                  });
                  message.success('管理员已创建');
                  history.replace('/dashboard');
                  return true;
                } catch (err) {
                  message.error((err as Error).message);
                  return false;
                }
              }}
            >
              <ProFormText
                name="username"
                label="管理员账号"
                placeholder="3-32 位字母、数字或 _ - ."
                rules={[
                  { required: true, message: '请输入账号' },
                  { min: 3, max: 32, message: '长度需在 3-32 之间' },
                  { pattern: /^[A-Za-z0-9_.-]+$/, message: '只能包含字母、数字、下划线、连字符和点' },
                ]}
              />
              <ProFormText.Password
                name="password"
                label="密码"
                placeholder="至少 10 位，需包含字母和数字"
                rules={[
                  { required: true, message: '请输入密码' },
                  { min: 10, message: '至少 10 个字符' },
                  { pattern: /^(?=.*[A-Za-z])(?=.*\d).+$/, message: '需同时包含字母和数字' },
                ]}
              />
              <ProFormText.Password
                name="confirm"
                label="确认密码"
                dependencies={['password']}
                rules={[
                  { required: true, message: '请再次输入密码' },
                  ({ getFieldValue }) => ({
                    validator(_, value) {
                      if (!value || getFieldValue('password') === value) return Promise.resolve();
                      return Promise.reject(new Error('两次输入的密码不一致'));
                    },
                  }),
                ]}
              />
            </ProForm>
          )}
          <div style={{ fontSize: 12, opacity: 0.6 }}>
            <Typography.Text type="secondary">
              创建后可用该账号登录；忘记密码需清空数据库重新初始化。
            </Typography.Text>
          </div>
          <Button type="link" style={{ padding: 0 }} onClick={() => history.push('/user/login')}>
            已有账号，去登录
          </Button>
        </Space>
      </Card>
    </AuthShell>
  );
};

export default SetupPage;
