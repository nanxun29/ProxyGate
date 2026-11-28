import React from 'react';
import { App as AntdApp, ConfigProvider, theme as antdTheme } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import dayjs from 'dayjs';
import 'dayjs/locale/zh-cn';
import { useThemeMode } from './theme';

dayjs.locale('zh-cn');

// 全局主题容器：深色模式与 antd 组件上下文。
const ThemeRoot: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const mode = useThemeMode();
  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        algorithm: mode === 'dark' ? antdTheme.darkAlgorithm : antdTheme.defaultAlgorithm,
        token: { colorPrimary: '#1677ff', borderRadius: 6 },
        components: { Layout: { headerBg: mode === 'dark' ? '#141414' : '#fff' } },
      }}
    >
      <AntdApp>{children}</AntdApp>
    </ConfigProvider>
  );
};

export function rootContainer(container: React.ReactNode) {
  return <ThemeRoot>{container}</ThemeRoot>;
}

export const request = {
  timeout: 30000,
  headers: { 'X-Requested-With': 'ProxyGate' },
};
