import {
  ApiOutlined,
  DashboardOutlined,
  GlobalOutlined,
  HistoryOutlined,
  KeyOutlined,
  LogoutOutlined,
  MoonOutlined,
  SafetyCertificateOutlined,
  SettingOutlined,
  SunOutlined,
} from '@ant-design/icons';
import { ProLayout } from '@ant-design/pro-components';
import { Link, Outlet, history, useLocation } from '@umijs/max';
import {
  App,
  Button,
  Dropdown,
  Form,
  Input,
  Modal,
  Space,
  Spin,
  Tooltip,
  Typography,
} from 'antd';
import React, { useEffect, useState } from 'react';
import { authApi } from '@/services/api';
import type { CurrentUser } from '@/services/types';
import { toggleThemeMode, useThemeMode } from '@/theme';

const menu = [
  { path: '/dashboard', name: '仪表盘', icon: <DashboardOutlined /> },
  { path: '/proxies', name: '代理管理', icon: <ApiOutlined /> },
  { path: '/domains', name: '基础域名', icon: <GlobalOutlined /> },
  { path: '/certificates', name: '证书管理', icon: <SafetyCertificateOutlined /> },
  { path: '/logs', name: '操作日志', icon: <HistoryOutlined /> },
  { path: '/settings', name: '系统设置', icon: <SettingOutlined /> },
];

const BasicLayout: React.FC = () => {
  const location = useLocation();
  const mode = useThemeMode();
  const { message } = App.useApp();
  const [user, setUser] = useState<CurrentUser>();
  const [loading, setLoading] = useState(true);
  const [pwdOpen, setPwdOpen] = useState(false);
  const [form] = Form.useForm();
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let alive = true;
    authApi
      .me()
      .then((me) => {
        if (!alive) return;
        setUser(me);
        document.title = `${me.systemName} · 管理面板`;
      })
      .catch(() => {
        if (alive) history.replace('/user/login');
      })
      .finally(() => alive && setLoading(false));
    return () => {
      alive = false;
    };
  }, []);

  const handleLogout = async () => {
    try {
      await authApi.logout();
    } catch {
      // 忽略退出失败，直接回到登录页
    }
    history.replace('/user/login');
  };

  const submitPassword = async () => {
    const values = await form.validateFields();
    setSaving(true);
    try {
      await authApi.changePassword({
        oldPassword: values.oldPassword,
        newPassword: values.newPassword,
      });
      message.success('密码已更新，其他会话已被注销');
      setPwdOpen(false);
      form.resetFields();
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSaving(false);
    }
  };

  if (loading) {
    return (
      <div style={{ display: 'flex', height: '100vh', alignItems: 'center', justifyContent: 'center' }}>
        <Spin size="large" tip="正在校验会话…">
          <div style={{ width: 120, height: 60 }} />
        </Spin>
      </div>
    );
  }

  return (
    <ProLayout
      title={user?.systemName || 'ProxyGate'}
      logo={false}
      layout="mix"
      fixedHeader
      fixSiderbar
      siderWidth={208}
      navTheme={mode === 'dark' ? 'realDark' : 'light'}
      location={{ pathname: location.pathname }}
      route={{ path: '/', routes: menu }}
      menuItemRender={(item, dom) => <Link to={item.path || '/'}>{dom}</Link>}
      actionsRender={() => [
        <Tooltip title={mode === 'dark' ? '切换到浅色模式' : '切换到深色模式'} key="theme">
          <Button
            type="text"
            icon={mode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
            onClick={toggleThemeMode}
          />
        </Tooltip>,
        <Dropdown
          key="user"
          menu={{
            items: [
              { key: 'pwd', icon: <KeyOutlined />, label: '修改密码' },
              { type: 'divider' },
              { key: 'logout', icon: <LogoutOutlined />, label: '退出登录', danger: true },
            ],
            onClick: ({ key }) => {
              if (key === 'pwd') setPwdOpen(true);
              if (key === 'logout') handleLogout();
            },
          }}
        >
          <Space style={{ cursor: 'pointer', paddingInline: 8 }}>
            <Typography.Text>{user?.username || '管理员'}</Typography.Text>
          </Space>
        </Dropdown>,
      ]}
      footerRender={() => (
        <div style={{ textAlign: 'center', padding: '12px 0', opacity: 0.55, fontSize: 12 }}>
          ProxyGate {user?.version || ''} · 一体化子域名反向代理管理平台
        </div>
      )}
    >
      <div style={{ padding: 16 }}>
        <Outlet />
      </div>

      <Modal
        title="修改密码"
        open={pwdOpen}
        onCancel={() => setPwdOpen(false)}
        onOk={submitPassword}
        confirmLoading={saving}
        destroyOnClose
        okText="保存"
        cancelText="取消"
      >
        <Form form={form} layout="vertical" preserve={false}>
          <Form.Item
            name="oldPassword"
            label="当前密码"
            rules={[{ required: true, message: '请输入当前密码' }]}
          >
            <Input.Password autoComplete="current-password" />
          </Form.Item>
          <Form.Item
            name="newPassword"
            label="新密码"
            rules={[
              { required: true, message: '请输入新密码' },
              { min: 10, message: '至少 10 个字符' },
              {
                pattern: /^(?=.*[A-Za-z])(?=.*\d).+$/,
                message: '需同时包含字母和数字',
              },
            ]}
          >
            <Input.Password autoComplete="new-password" />
          </Form.Item>
          <Form.Item
            name="confirm"
            label="确认新密码"
            dependencies={['newPassword']}
            rules={[
              { required: true, message: '请再次输入新密码' },
              ({ getFieldValue }) => ({
                validator(_, value) {
                  if (!value || getFieldValue('newPassword') === value) return Promise.resolve();
                  return Promise.reject(new Error('两次输入的密码不一致'));
                },
              }),
            ]}
          >
            <Input.Password autoComplete="new-password" />
          </Form.Item>
        </Form>
      </Modal>
    </ProLayout>
  );
};

export default BasicLayout;
