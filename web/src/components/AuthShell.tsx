import React from 'react';
import { useThemeMode } from '@/theme';

/** 登录/初始化页面的统一外壳：简洁居中，不使用装饰性渐变卡片。 */
export const AuthShell: React.FC<{ children: React.ReactNode; footer?: React.ReactNode }> = ({
  children,
  footer,
}) => {
  const mode = useThemeMode();
  return (
    <div
      style={{
        minHeight: '100vh',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        padding: 24,
        background: mode === 'dark' ? '#000' : '#f5f5f5',
      }}
    >
      <div style={{ width: '100%', maxWidth: 400 }}>
        {children}
        <div style={{ textAlign: 'center', marginTop: 16, opacity: 0.55, fontSize: 12 }}>{footer}</div>
      </div>
    </div>
  );
};
