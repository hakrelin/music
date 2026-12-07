import { apiGet } from '@/api/http';

export interface Sticker {
  id: string;
  name: string;
  mime: string;
  size: number;
  created: number;
  /** 编译进二进制的内置表情：不允许删除 */
  builtin?: boolean;
}

interface StickerListResponse {
  items: Sticker[];
}

interface StickerUploadResponse {
  ok: boolean;
  item: Sticker;
  url: string;
  /** 上传凭证：凭它可以删掉自己传的这张（服务端只认 token 或管理员会话） */
  token?: string;
}

const TOKEN_KEY = 'tea-kompeito-sticker-tokens';

/** 读取本地保存的上传凭证表（id → token）。 */
function readTokens(): Record<string, string> {
  try {
    const raw = localStorage.getItem(TOKEN_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, string>;
    return parsed && typeof parsed === 'object' ? parsed : {};
  } catch {
    return {};
  }
}

function saveToken(id: string, token: string) {
  if (!id || !token) return;
  const tokens = readTokens();
  tokens[id] = token;
  try {
    localStorage.setItem(TOKEN_KEY, JSON.stringify(tokens));
  } catch {
    /* 隐私模式下写不进去就算了，只是少一个删除入口 */
  }
}

/** 本机是否保存了这张表情的删除凭证。 */
export function hasStickerToken(id: string): boolean {
  return Boolean(readTokens()[id]);
}

function forgetToken(id: string) {
  const tokens = readTokens();
  if (!(id in tokens)) return;
  delete tokens[id];
  try {
    localStorage.setItem(TOKEN_KEY, JSON.stringify(tokens));
  } catch {
    /* 忽略 */
  }
}

/** 表情包对外地址（服务端内容寻址，可长缓存）。 */
export function stickerUrl(id: string): string {
  return `/api/stickers/${id}`;
}

export async function listStickers(): Promise<Sticker[]> {
  // apiGet 内部会补上 /api 前缀，这里只能传相对路径
  const data = await apiGet<StickerListResponse>('/stickers');
  return data.items || [];
}

/**
 * 导入表情包：直接把 File 当请求体发（服务端嗅探真实类型并限制 2MB）。
 * 不用 FormData，省一层封装，也让进度/错误更直观。
 */
export async function uploadSticker(file: File, opts: { temp?: boolean } = {}): Promise<Sticker> {
  const query = new URLSearchParams({ name: file.name });
  if (opts.temp) query.set('temp', '1');
  const resp = await fetch(`/api/stickers?${query.toString()}`, {
    method: 'POST',
    headers: { 'Content-Type': file.type || 'application/octet-stream' },
    body: file,
    credentials: 'same-origin',
  });
  if (!resp.ok) {
    const text = await resp.text().catch(() => '');
    let message = '导入失败';
    try {
      const parsed = JSON.parse(text) as { error?: { message?: string } };
      if (parsed.error?.message) message = parsed.error.message;
    } catch {
      /* 非 JSON 响应就退回通用文案 */
    }
    throw new Error(message);
  }
  const data = (await resp.json()) as StickerUploadResponse;
  if (data.token) saveToken(data.item.id, data.token);
  return data.item;
}

export async function deleteSticker(id: string): Promise<void> {
  const token = readTokens()[id];
  const query = token ? `?token=${encodeURIComponent(token)}` : '';
  const resp = await fetch(`/api/stickers/${id}${query}`, {
    method: 'DELETE',
    credentials: 'same-origin',
  });
  if (!resp.ok) {
    const text = await resp.text().catch(() => '');
    let message = '删除失败（只能删自己上传的表情）';
    try {
      const parsed = JSON.parse(text) as { error?: { message?: string } };
      if (parsed.error?.message) message = parsed.error.message;
    } catch {
      /* 忽略 */
    }
    throw new Error(message);
  }
  forgetToken(id);
}
