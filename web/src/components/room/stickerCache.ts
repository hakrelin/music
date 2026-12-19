import type { ObjectDirective } from 'vue';
import { stickerUrl, type Sticker } from '@/api/stickers';

// 只缓存表情库中的图片，聊天里直接发送的临时图片不进入这里。
const cacheName = 'music-stickers-v1';
const pending = new Map<string, Promise<Blob>>();

async function readImage(url: string): Promise<Blob> {
  const cache = await window.caches?.open(cacheName).catch(() => undefined);
  const hit = await cache?.match(url).catch(() => undefined);
  if (hit) return hit.blob();
  const response = await fetch(url, { cache: 'force-cache' });
  if (!response.ok || !response.headers.get('Content-Type')?.startsWith('image/')) {
    throw new Error('表情加载失败');
  }
  // 存储已满或隐私模式下仍能正常显示。
  if (cache) await cache.put(url, response.clone()).catch(() => {});
  return response.blob();
}

export async function pruneStickers(items: Sticker[]) {
  const cache = await window.caches?.open(cacheName);
  if (!cache) return;
  const sizes = new Map(items.map(item => [stickerUrl(item.id), item.size]));
  let remaining = 32 * 1024 * 1024;
  // 按写入顺序保留较新的表情，清掉已删除和超出预算的条目。
  for (const key of [...await cache.keys()].reverse()) {
    const size = sizes.get(new URL(key.url).pathname);
    if (size === undefined || size > remaining) await cache.delete(key);
    else remaining -= size;
  }
}

// 每个表情按钮以 id 为 key，移出面板时释放图片引用。
const cleanup = new WeakMap<HTMLImageElement, () => void>();
export const vSticker: ObjectDirective<HTMLImageElement, string> = {
  mounted(img, { value: id }) {
    const url = stickerUrl(id);
    let localUrl: string | undefined;
    let observer: IntersectionObserver | undefined;
    cleanup.set(img, () => {
      observer?.disconnect();
      if (localUrl) URL.revokeObjectURL(localUrl);
    });
    async function load() {
      observer?.disconnect();
      let task = pending.get(url);
      if (!task) {
        task = readImage(url).finally(() => pending.delete(url));
        pending.set(url, task);
      }
      try {
        const blob = await task;
        if (cleanup.has(img)) img.src = localUrl = URL.createObjectURL(blob);
      } catch {
        if (cleanup.has(img)) img.src = url;
      }
    }
    if (!window.IntersectionObserver) return void load();
    observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) void load();
    }, { root: img.closest('.grid'), rootMargin: '80px 0px' });
    observer.observe(img.parentElement!);
  },
  unmounted(img) {
    cleanup.get(img)?.();
    cleanup.delete(img);
  },
};
