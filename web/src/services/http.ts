import { request } from '@umijs/max';

export interface ApiEnvelope<T> {
  code: number;
  message: string;
  data: T;
}

export class ApiError extends Error {
  status?: number;
  code?: number;

  constructor(message: string, status?: number, code?: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

interface Options {
  method?: 'GET' | 'POST' | 'PUT' | 'DELETE';
  data?: unknown;
  params?: Record<string, unknown>;
}

/**
 * 统一请求封装：
 * - 自动携带 CSRF 校验头（同源 + 自定义头）
 * - 统一解包 {code,message,data}
 * - 401 自动跳转登录页
 */
export async function api<T>(url: string, options: Options = {}): Promise<T> {
  try {
    const res = await request<ApiEnvelope<T>>(url, {
      method: options.method || 'GET',
      data: options.data,
      params: options.params,
      headers: { 'X-Requested-With': 'ProxyGate' },
      credentials: 'include',
      skipErrorHandler: true,
    });
    if (!res || typeof res.code !== 'number') {
      throw new ApiError('响应格式不正确');
    }
    if (res.code !== 0) {
      throw new ApiError(res.message || '请求失败', undefined, res.code);
    }
    return res.data;
  } catch (raw) {
    const err = raw as {
      response?: { status?: number; data?: { message?: string; code?: number } };
      message?: string;
    };
    const status = err?.response?.status;
    const message = err?.response?.data?.message || err?.message || '网络请求失败';
    if (status === 401 && !window.location.pathname.startsWith('/user/')) {
      window.location.href = '/user/login';
    }
    throw new ApiError(message, status, err?.response?.data?.code);
  }
}

export const http = {
  get: <T>(url: string, params?: Record<string, unknown>) => api<T>(url, { params }),
  post: <T>(url: string, data?: unknown) => api<T>(url, { method: 'POST', data }),
  put: <T>(url: string, data?: unknown) => api<T>(url, { method: 'PUT', data }),
  del: <T>(url: string, data?: unknown) => api<T>(url, { method: 'DELETE', data }),
};

/** 把 "Key: Value" 多行文本解析为对象。 */
export function parseHeaderLines(text?: string): Record<string, string> {
  const out: Record<string, string> = {};
  (text || '')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .forEach((line) => {
      const idx = line.indexOf(':');
      if (idx > 0) {
        const key = line.slice(0, idx).trim();
        const value = line.slice(idx + 1).trim();
        if (key) out[key] = value;
      }
    });
  return out;
}

/** 把对象还原为 "Key: Value" 多行文本。 */
export function stringifyHeaders(headers?: Record<string, string>): string {
  if (!headers) return '';
  return Object.entries(headers)
    .map(([k, v]) => `${k}: ${v}`)
    .join('\n');
}
