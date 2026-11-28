import { defineConfig } from '@umijs/max';
import routes from './routes';

// 管理端口默认 8080（可通过环境变量覆盖开发代理目标）。
const ADMIN_TARGET = process.env.PROXYGATE_ADMIN_TARGET || 'http://127.0.0.1:8080';

export default defineConfig({
  title: 'ProxyGate',
  favicons: ['/favicon.ico'],
  antd: {},
  model: {},
  initialState: {},
  request: {},
  layout: false,
  locale: false,
  hash: true,
  history: { type: 'browser' },
  routes,
  npmClient: 'pnpm',
  esbuildMinifyIIFE: true,
  // 生产构建产物由 Makefile 复制到 internal/web/dist，随 Go 二进制内嵌。
  outputPath: 'dist',
  publicPath: '/',
  proxy: {
    '/api': {
      target: ADMIN_TARGET,
      changeOrigin: false,
    },
  },
  theme: {
    token: {
      colorPrimary: '#1677ff',
      borderRadius: 6,
    },
  },
});
