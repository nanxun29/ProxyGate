// 路由表。布局与菜单在 src/layouts/BasicLayout.tsx 中按此结构渲染。
export default [
  {
    path: '/user',
    routes: [
      { path: '/user', redirect: '/user/login' },
      { path: '/user/login', component: './login' },
      { path: '/user/setup', component: './setup' },
    ],
  },
  {
    path: '/',
    component: '@/layouts/BasicLayout',
    routes: [
      { path: '/', redirect: '/dashboard' },
      { path: '/dashboard', component: './dashboard' },
      { path: '/proxies', component: './proxies' },
      { path: '/domains', component: './domains' },
      { path: '/certificates', component: './certificates' },
      { path: '/logs', component: './logs' },
      { path: '/settings', component: './settings' },
      { path: '*', redirect: '/dashboard' },
    ],
  },
];
