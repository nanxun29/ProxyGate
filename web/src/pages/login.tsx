import { LoginForm, ProFormText } from '@ant-design/pro-components';
import { history } from '@umijs/max';
import { App } from 'antd';
import { LockOutlined, UserOutlined } from '@ant-design/icons';
import React, { useEffect, useState } from 'react';
import { AuthShell } from '@/components/AuthShell';
import { authApi } from '@/services/api';

const LoginPage: React.FC = () => {
  const { message } = App.useApp();
  const [systemName, setSystemName] = useState('ProxyGate');
  const [version, setVersion] = useState('');

  useEffect(() => {
    authApi
      .status()
      .then((s) => {
        setSystemName(s.systemName || 'ProxyGate');
        setVersion(s.version || '');
        if (!s.initialized) {
          history.replace('/user/setup');
        }
      })
      .catch(() => message.error('无法连接后端服务，请确认服务已启动'));
  }, [message]);

  return (
    <AuthShell footer={`${systemName} ${version}`}>
      <LoginForm
        title={systemName}
        subTitle="子域名反向代理与证书管理"
        logo={false}
        onFinish={async (values) => {
          try {
            await authApi.login({
              username: values.username as string,
              password: values.password as string,
            });
            message.success('登录成功');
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
          fieldProps={{ size: 'large', prefix: <UserOutlined />, autoComplete: 'username' }}
          placeholder="管理员账号"
          rules={[{ required: true, message: '请输入账号' }]}
        />
        <ProFormText.Password
          name="password"
          fieldProps={{ size: 'large', prefix: <LockOutlined />, autoComplete: 'current-password' }}
          placeholder="密码"
          rules={[{ required: true, message: '请输入密码' }]}
        />
      </LoginForm>
    </AuthShell>
  );
};

export default LoginPage;
