export type TLSMode = 'inherit' | 'off' | 'auto' | 'wildcard' | 'manual';
export type SubdomainMode = 'auto' | 'random' | 'manual';
export type SyncStatus = 'pending' | 'applied' | 'failed';
export type HealthStatus = 'unknown' | 'ok' | 'failed';
export type CertType = 'acme_single' | 'acme_wildcard' | 'manual';
export type CertStatus =
  | 'disabled'
  | 'pending'
  | 'issuing'
  | 'issued'
  | 'renewing'
  | 'failed'
  | 'expired'
  | 'awaiting_dns';
export type DNSStatus = 'unknown' | 'ok' | 'mismatch' | 'error';

export interface BaseDomain {
  id: number;
  domain: string;
  remark: string;
  enabled: boolean;
  isDefault: boolean;
  defaultTlsStrategy: 'off' | 'auto' | 'wildcard';
  dnsStatus: DNSStatus;
  dnsDetail: string;
  dnsCheckedAt?: string;
  createdAt: string;
  updatedAt: string;
  proxyCount: number;
}

export interface AdvancedConfig {
  httpRedirect?: boolean;
  hostHeader?: string;
  requestHeaders?: Record<string, string>;
  responseHeaders?: Record<string, string>;
  connectTimeout?: number;
  responseHeaderTimeout?: number;
  skipTlsVerify?: boolean;
}

export interface ProxyService {
  id: number;
  name: string;
  baseDomainId: number;
  subdomain: string;
  fullDomain: string;
  targetScheme: 'http' | 'https';
  targetHost: string;
  targetPort: number;
  enabled: boolean;
  tlsMode: TLSMode;
  certificateId?: number | null;
  syncStatus: SyncStatus;
  syncError: string;
  appliedTlsMode: TLSMode;
  healthStatus: HealthStatus;
  healthError: string;
  healthCheckedAt?: string;
  lastSyncedAt?: string;
  resolvedIps: string;
  subdomainMode: SubdomainMode;
  remark: string;
  createdAt: string;
  updatedAt: string;
  baseDomain?: BaseDomain;
  certificate?: Certificate | null;
  advanced?: AdvancedConfig;
}

export interface Certificate {
  id: number;
  name: string;
  type: CertType;
  primaryDomain: string;
  sans?: string[];
  issuer: string;
  serial: string;
  notBefore?: string;
  notAfter?: string;
  fingerprint: string;
  status: CertStatus;
  autoRenew: boolean;
  challengeMode: 'auto' | 'manual' | '';
  dnsRecordName: string;
  dnsRecordValue: string;
  awaitUntil?: string;
  baseDomainId?: number | null;
  dnsProviderId?: number | null;
  lastError: string;
  requestedAt?: string;
  issuedAt?: string;
  renewedAt?: string;
  remark: string;
  createdAt: string;
  updatedAt: string;
  proxyCount: number;
}

export interface DNSProvider {
  id: number;
  name: string;
  type: string;
  secretIdHint: string;
  enabled: boolean;
  lastCheckStatus: 'unknown' | 'ok' | 'failed';
  lastCheckError: string;
  lastCheckAt?: string;
  createdAt: string;
  updatedAt: string;
}

export interface EngineStatus {
  running: boolean;
  startedAt?: string;
  lastAppliedAt?: string;
  lastError: string;
  configVersion: number;
  publishedHosts: number;
  lastReason: string;
  storagePath: string;
  logPath: string;
  listenHttp: string[];
  listenHttps: string[];
}

export interface OperationLog {
  id: number;
  action: string;
  targetType: string;
  targetId: string;
  targetName: string;
  result: string;
  message: string;
  error: string;
  actor: string;
  ip: string;
  createdAt: string;
}

export interface DashboardStats {
  baseDomains: number;
  proxies: number;
  proxiesEnabled: number;
  proxiesDisabled: number;
  httpsEnabled: number;
  certificates: number;
  certExpiring: number;
  certFailed: number;
  abnormalProxies: number;
}

export interface Dashboard {
  stats: DashboardStats;
  engine: EngineStatus;
  recentProxies: ProxyService[];
  recentLogs: OperationLog[];
  warnings: string[];
  time: string;
}

export interface Settings {
  systemName: string;
  defaultBaseDomainId: number;
  randomSubdomainLength: number;
  reservedSubdomains: string[];
  defaultConnectTimeout: number;
  defaultResponseHeaderTimeout: number;
  logRetentionDays: number;
  defaultTlsStrategy: 'off' | 'auto' | 'wildcard';
  acmeProvider: 'letsencrypt' | 'zerossl';
  acmeEmail: string;
  acmeStaging: boolean;
  defaultDnsProviderId: number;
  certExpiryWarningDays: number;
  httpRedirectDefault: boolean;
  healthCheckInterval: number;
  allowPrivateTargets: boolean;
  extraBlockedCidrs: string[];
}

export interface SettingsResponse {
  settings: Settings;
  capabilities: {
    httpAddr: string;
    httpsAddr: string;
    adminAddr: string;
    acmePortsOk: boolean;
    dataDir: string;
    defaultDomain: number;
  };
  warning?: string;
}

export interface SystemStatus {
  version: Record<string, string>;
  startedAt: string;
  uptimeSeconds: number;
  engine: EngineStatus;
  engineSummary: string;
  database: { ok: boolean; path: string; sizeBytes: number };
  listeners: { http: string; https: string; admin: string };
  acme: { portsUsable: boolean; staging: boolean; provider: string; email: string };
  certificates: { total: number; issued: number; failed: number };
  storage: {
    dataDir: string;
    certificatesDir: string;
    logsDir: string;
    writable: boolean;
    masterKeySource: string;
  };
  time: string;
}

export interface PageResult<T> {
  list: T[];
  total: number;
  page: number;
  pageSize: number;
  warningDays?: number;
  actions?: string[];
}

export interface AuthStatus {
  initialized: boolean;
  systemName: string;
  version: string;
}

export interface CurrentUser {
  id: number;
  username: string;
  lastLoginAt?: string;
  systemName: string;
  version: string;
}
