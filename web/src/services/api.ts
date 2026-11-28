import { http } from './http';
import type {
  AuthStatus,
  BaseDomain,
  Certificate,
  CurrentUser,
  DNSProvider,
  Dashboard,
  PageResult,
  ProxyService,
  Settings,
  SettingsResponse,
  SystemStatus,
  OperationLog,
  CertType,
  SubdomainMode,
  TLSMode,
} from './types';

const V1 = '/api/v1';

export const authApi = {
  status: () => http.get<AuthStatus>(`${V1}/auth/status`),
  setup: (data: { username: string; password: string }) =>
    http.post<{ id: number; username: string }>(`${V1}/auth/setup`, data),
  login: (data: { username: string; password: string }) =>
    http.post<{ id: number; username: string }>(`${V1}/auth/login`, data),
  logout: () => http.post<{ ok: boolean }>(`${V1}/auth/logout`),
  me: () => http.get<CurrentUser>(`${V1}/auth/me`),
  changePassword: (data: { oldPassword: string; newPassword: string }) =>
    http.put<{ ok: boolean }>(`${V1}/auth/password`, data),
};

export interface DomainInput {
  domain: string;
  remark?: string;
  enabled: boolean;
  defaultTlsStrategy: 'off' | 'auto' | 'wildcard';
  isDefault?: boolean;
}

export const domainApi = {
  list: () => http.get<{ list: BaseDomain[]; defaultId: number }>(`${V1}/domains`),
  create: (data: DomainInput) => http.post<BaseDomain>(`${V1}/domains`, data),
  update: (id: number, data: DomainInput) => http.put<BaseDomain>(`${V1}/domains/${id}`, data),
  remove: (id: number) => http.del<{ ok: boolean }>(`${V1}/domains/${id}`),
  check: (id: number) => http.post<BaseDomain>(`${V1}/domains/${id}/check`),
  setDefault: (id: number) => http.post<{ ok: boolean }>(`${V1}/domains/${id}/default`),
};

export interface ProxyInput {
  name: string;
  baseDomainId: number;
  subdomainMode: SubdomainMode;
  subdomain?: string;
  targetScheme: 'http' | 'https';
  targetHost: string;
  targetPort: number;
  tlsMode: TLSMode;
  certificateId?: number | null;
  enabled: boolean;
  remark?: string;
  advanced?: {
    httpRedirect?: boolean;
    hostHeader?: string;
    requestHeaders?: Record<string, string>;
    responseHeaders?: Record<string, string>;
    connectTimeout?: number;
    responseHeaderTimeout?: number;
    skipTlsVerify?: boolean;
  };
}

export const proxyApi = {
  list: (params: Record<string, unknown>) =>
    http.get<PageResult<ProxyService>>(`${V1}/proxies`, params),
  get: (id: number) => http.get<ProxyService>(`${V1}/proxies/${id}`),
  create: (data: ProxyInput) => http.post<ProxyService>(`${V1}/proxies`, data),
  update: (id: number, data: ProxyInput) => http.put<ProxyService>(`${V1}/proxies/${id}`, data),
  remove: (id: number) => http.del<{ ok: boolean }>(`${V1}/proxies/${id}`),
  enable: (id: number) => http.post<ProxyService>(`${V1}/proxies/${id}/enable`),
  disable: (id: number) => http.post<ProxyService>(`${V1}/proxies/${id}/disable`),
  test: (id: number) => http.post<ProxyService>(`${V1}/proxies/${id}/test`),
  batch: (ids: number[], op: 'enable' | 'disable' | 'delete') =>
    http.post<{ affected: number }>(`${V1}/proxies/batch`, { ids, op }),
  reload: () => http.post<unknown>(`${V1}/proxies/reload`),
  generate: (data: { baseDomainId?: number; mode: SubdomainMode; name?: string }) =>
    http.post<{ subdomain: string; fullDomain: string }>(`${V1}/proxies/generate-subdomain`, data),
  certificate: (id: number) =>
    http.get<{ tlsMode: TLSMode; certificate: Certificate | null }>(
      `${V1}/proxies/${id}/certificate`,
    ),
};

export const certApi = {
  list: (params: Record<string, unknown>) =>
    http.get<PageResult<Certificate>>(`${V1}/certificates`, params),
  get: (id: number) => http.get<Certificate>(`${V1}/certificates/${id}`),
  request: (data: {
    type: CertType;
    challengeMode?: 'auto' | 'manual';
    domain?: string;
    baseDomainId?: number;
    dnsProviderId?: number;
    name?: string;
    remark?: string;
  }) => http.post<Certificate>(`${V1}/certificates/request`, data),
  confirmDNS: (id: number) => http.post<Certificate>(`${V1}/certificates/${id}/confirm-dns`),
  renew: (id: number) => http.post<Certificate>(`${V1}/certificates/${id}/renew`),
  import: (data: { name?: string; certPem: string; keyPem: string; remark?: string }) =>
    http.post<Certificate>(`${V1}/certificates/import`, data),
  replace: (id: number, data: { certPem: string; keyPem: string; remark?: string }) =>
    http.put<Certificate>(`${V1}/certificates/${id}`, data),
  remove: (id: number) => http.del<{ ok: boolean }>(`${V1}/certificates/${id}`),
  retry: (id: number) => http.post<Certificate>(`${V1}/certificates/${id}/retry`),
  proxies: (id: number) => http.get<{ list: ProxyService[] }>(`${V1}/certificates/${id}/proxies`),
  pem: (id: number) => http.get<{ pem: string }>(`${V1}/certificates/${id}/pem`),
};

export const dnsApi = {
  list: () => http.get<{ list: DNSProvider[] }>(`${V1}/dns-providers`),
  create: (data: { name: string; type?: string; secretId: string; secretKey: string; enabled: boolean }) =>
    http.post<DNSProvider>(`${V1}/dns-providers`, data),
  update: (
    id: number,
    data: { name: string; secretId?: string; secretKey?: string; enabled: boolean },
  ) => http.put<DNSProvider>(`${V1}/dns-providers/${id}`, data),
  remove: (id: number) => http.del<{ ok: boolean }>(`${V1}/dns-providers/${id}`),
  test: (id: number, domain?: string) =>
    http.post<{ recordCount: number }>(`${V1}/dns-providers/${id}/test`, { domain }),
};

export const systemApi = {
  dashboard: () => http.get<Dashboard>(`${V1}/dashboard`),
  settings: () => http.get<SettingsResponse>(`${V1}/settings`),
  saveSettings: (data: Settings) => http.put<{ settings: Settings; warning?: string }>(`${V1}/settings`, data),
  status: () => http.get<SystemStatus>(`${V1}/system/status`),
  logs: (params: Record<string, unknown>) =>
    http.get<PageResult<OperationLog> & { actions: string[] }>(`${V1}/logs`, params),
};
