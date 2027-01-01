import type { Track } from '@/types';

export type Field = 'name' | 'artist' | 'album';
export interface Destination {
  web: string;
  app?: string;
  platform: string;
  search?: boolean;
}
const numeric = (id?: string) => !!id && /^[1-9]\d{0,18}$/.test(id);
const types = { name: 'song', artist: 'artist', album: 'album' };

export function destination(t: Track, field: Field, artist?: { name: string; id: string }): Destination | undefined {
  const id = (field === 'name' ? t.id : field === 'album' ? t.albumId : artist?.id) || '';
  const label = artist?.name || t[field];
  if (!label) return;
  const query = encodeURIComponent(label);
  // Never navigate to a URL supplied by the queue, including the signed audio URL.
  switch (t.source) {
    case 'wy': {
      const platform = '网易云音乐';
      const type = types[field];
      if (numeric(id)) return { platform, web: 'https://music.163.com/' + type + '?id=' + id,
        app: 'orpheus://' + type + '/' + id };
      const category = { name: 1, artist: 100, album: 10 }[field];
      return { platform, web: 'https://music.163.com/#/search/m/?s=' + query + '&type=' + category, search: true };
    }
    case 'bili': {
      const platform = '哔哩哔哩';
      if (field === 'artist') {
        if (numeric(id)) return { platform, web: 'https://space.bilibili.com/' + id, app: 'bilibili://space/' + id };
        return { platform, web: 'https://search.bilibili.com/upuser?keyword=' + query, search: true };
      }
      if (field === 'album' && /^ml[1-9]\d{0,18}$/.test(id))
        return { platform, web: 'https://www.bilibili.com/list/' + id };
      const match = /^(BV[a-zA-Z0-9]{10})(?:_p([1-9]\d{0,5}))?$/.exec(t.id);
      if (!match) return;
      const part = match[2] ? '?p=' + match[2] : '';
      // Ordinary Bilibili entries use the category as album, so link back to the video.
      return { platform, web: 'https://www.bilibili.com/video/' + match[1] + '/' + part,
        app: 'bilibili://video/' + match[1] + (match[2] ? '?page=' + match[2] : '') };
    }
    case 'kg': {
      const platform = '酷狗音乐';
      let web = '';
      if (field === 'name' && /^[a-f0-9]{32}$/i.test(id)) {
        web = 'https://www.kugou.com/song/#hash=' + id.toUpperCase() +
          (numeric(t.albumId) ? '&album_id=' + t.albumId : '');
      } else if (field === 'artist' && numeric(id)) web = 'https://www.kugou.com/yy/singer/home/' + id + '.html';
      else if (field === 'album' && numeric(id)) web = 'https://www.kugou.com/yy/album/single/' + id + '.html';
      if (!web) return { platform, web: 'https://www.kugou.com/yy/html/search.html#searchKeyWord=' + query, search: true };
      return { platform, web, app: 'kugou://start.weixin?' + encodeURIComponent(JSON.stringify({
        cmd: 303, jsonStr: { title: '', url: web.slice('https://'.length) },
      })) };
    }
  }
}

export function openPreferred(event: MouseEvent, link: Destination) {
  if (!link.app || event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey ||
      event.shiftKey || event.altKey) return;
  // The Windows client registers orpheus: but opens its home screen for mobile
  // detail links. Let the native target="_blank" anchor go straight to the item.
  if (link.app.startsWith('orpheus://') && /Windows NT/i.test(navigator.userAgent)) return;

  // Android Chromium supports a built-in fallback when no app handles the intent.
  if (/Android/.test(navigator.userAgent) && /Chrome\//.test(navigator.userAgent) && !/;\s*wv\)/.test(navigator.userAgent)) {
    const [scheme, path] = link.app.split('://');
    const packages: Record<string, string> = {
      orpheus: 'com.netease.cloudmusic', bilibili: 'tv.danmaku.bili', kugou: 'com.kugou.android',
    };
    const anchor = event.currentTarget as HTMLAnchorElement;
    const url = anchor.href;
    anchor.href = 'intent://' + path + '#Intent;scheme=' + scheme + ';package=' + packages[scheme] +
      ';S.browser_fallback_url=' + encodeURIComponent(link.web) + ';end';
    setTimeout(() => { if (anchor.href.startsWith('intent:')) anchor.href = url; }, 0);
    return;
  }

  // Open synchronously so the fallback is not a delayed popup and cannot unload the room.
  const tab = window.open('about:blank', '_blank');
  if (!tab) return;
  event.preventDefault();
  tab.opener = null;
  const doc = tab.document;
  doc.title = '打开' + link.platform;
  doc.documentElement.lang = 'zh-CN';
  const viewport = doc.createElement('meta');
  viewport.name = 'viewport';
  viewport.content = 'width=device-width,initial-scale=1';
  doc.head.appendChild(viewport);
  doc.body.style.cssText = 'margin:0;display:grid;place-content:center;text-align:center;min-height:100vh;background:#f7f9f6;color:#243c34;font:16px system-ui,sans-serif';
  const message = doc.createElement('p');
  message.textContent = '正在尝试打开' + link.platform + '…';
  const web = doc.createElement('a');
  web.href = link.web;
  web.textContent = '直接打开网页版';
  web.style.cssText = 'color:#32755d;padding:12px';
  web.rel = 'noreferrer';
  doc.body.append(message, web);
  let away = false;
  const fallback = () => {
    if (!tab.closed && !away) web.click();
  };
  const timer = tab.setTimeout(fallback, 1900);
  const left = () => {
    away = true;
    tab.clearTimeout(timer);
    message.textContent = '如果客户端没有打开，可以继续访问网页。';
  };
  doc.addEventListener('visibilitychange', () => { if (doc.hidden) left(); });
  tab.addEventListener('pagehide', left, { once: true });
  tab.addEventListener('blur', () => {
    // A browser permission prompt can also briefly take focus.
    tab.setTimeout(() => { if (!doc.hasFocus()) left(); }, 350);
  });
  try { tab.location.href = link.app; }
  catch { tab.clearTimeout(timer); fallback(); }
}
