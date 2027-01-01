import { ApiError } from '@/api/http';
import type { FeedbackEntry } from '@/api/feedback';
import type {
  AdminConfigSnapshot,
  AdminSessionInfo,
  BiliAccountStatus,
  NeteaseAccountStatus,
  QRCreateResp,
  QRPollResp,
} from '@/types';

async function adminFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`/api/admin${path}`, {
    credentials: 'same-origin',
    headers: {
      Accept: 'application/json',
      ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
    },
    ...init,
  });
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (!res.ok) {
    const err = (data as { error?: { code?: string; message?: string } } | null)?.error;
    throw new ApiError(
      err?.message || `请求失败（HTTP ${res.status}）`,
      err?.code || 'http_error',
      res.status,
    );
  }
  return data as T;
}

export interface SaveStorageAccountBody {
  existingIndex?: number;
  label: string;
  bucket: string;
  publicBase: string;
  accessKey?: string;
  secretKey?: string;
}

export const adminApi = {
  feedback: (offset = 0) =>
    adminFetch<{ items: FeedbackEntry[]; total: number }>(`/feedback?offset=${offset}`),
  deleteFeedback: (id: string) =>
    adminFetch<{ ok: true }>(`/feedback/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  session: () => adminFetch<AdminSessionInfo>('/session'),
  login: (password: string) =>
    adminFetch<{ ok: boolean }>('/login', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  logout: () =>
    adminFetch<{ ok: boolean }>('/logout', {
      method: 'POST',
      body: '{}',
    }),
  config: () => adminFetch<AdminConfigSnapshot>('/config'),
  saveKtv: (enabled: boolean) =>
    adminFetch<{ enabled: boolean }>('/config/ktv', {
      method: 'POST',
      body: JSON.stringify({ enabled }),
    }),

  saveAuth: (body: { rootPassword?: string; adminPassword?: string }) =>
    adminFetch<{ ok: boolean; config: AdminConfigSnapshot }>('/config/auth', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  saveNetease: (body: { cookie?: string; clear?: boolean }) =>
    adminFetch<{ ok: boolean; config: AdminConfigSnapshot }>('/config/netease', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  saveBilibili: (body: {
    enabled?: boolean;
    useLogin?: boolean;
    cookie?: string;
    clearCookie?: boolean;
  }) =>
    adminFetch<{ ok: boolean; config: AdminConfigSnapshot }>('/config/bilibili', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  saveStorage: (body: {
    enabled: boolean;
    maxMBPerAccount: number;
    evictAfterDays: number;
    minHits: number;
    accounts: SaveStorageAccountBody[];
  }) =>
    adminFetch<{ ok: boolean; config: AdminConfigSnapshot }>('/config/storage', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  saveKeys: (body: { set?: Record<string, string>; delete?: string[] }) =>
    adminFetch<{ ok: boolean; config: AdminConfigSnapshot }>('/config/keys', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  neteaseStatus: () => adminFetch<NeteaseAccountStatus>('/netease/status'),
  neteaseRenewal: (enabled?: boolean) =>
    adminFetch<AdminConfigSnapshot['netease']['renewal']>(
      '/netease/renewal',
      enabled === undefined ? {} : { method: 'POST', body: JSON.stringify({ enabled }) },
    ),
  neteaseQRCreate: (signal: AbortSignal) =>
    adminFetch<QRCreateResp>('/netease/qr/create', { method: 'POST', body: '{}', signal }),
  neteaseQRPoll: (key: string, signal: AbortSignal) =>
    adminFetch<QRPollResp>('/netease/qr/poll', {
      method: 'POST',
      body: JSON.stringify({ key }),
      signal,
    }),

  biliStatus: () => adminFetch<BiliAccountStatus>('/bilibili/status'),
  biliQRCreate: (signal: AbortSignal) =>
    adminFetch<QRCreateResp>('/bilibili/qr/create', { method: 'POST', body: '{}', signal }),
  biliQRPoll: (key: string, signal: AbortSignal) =>
    adminFetch<QRPollResp>('/bilibili/qr/poll', {
      method: 'POST',
      body: JSON.stringify({ key }),
      signal,
    }),

  kugouStatus: (refresh = false) => adminFetch<KugouStatus>(refresh ? '/kugou/status?refresh=1' : '/kugou/status'),
  kugouQRCreate: (signal: AbortSignal) =>
    adminFetch<QRCreateResp>('/kugou/qr/create', { method: 'POST', body: '{}', signal }),
  kugouQRPoll: (key: string, signal: AbortSignal) =>
    adminFetch<KugouQRPollResp>('/kugou/qr/poll', {
      method: 'POST',
      body: JSON.stringify({ key }),
      signal,
    }),
};

/** 酷狗登录态（后台展示用）。 */
export interface KugouStatus {
  nickname?: string;
  avatar?: string;
  configured: boolean;
  enabled: boolean;
  loggedIn: boolean;
  quality?: string;
  memberships: { name: string; expires?: string }[] | null;
  userId?: string;
  mid?: string;
  message?: string;
}

/** 酷狗扫码状态：0 过期 / 1 等待 / 2 已扫待确认 / 4 成功。 */
export interface KugouQRPollResp {
  status: number;
  userId?: string;
  nickname?: string;
  saved?: boolean;
  config?: AdminConfigSnapshot;
}
