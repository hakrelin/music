import { defineStore } from 'pinia';
import { markRaw } from 'vue';
import type { Track } from '@/types';
import { configureAudioSession, setMediaActions, updateMediaSession } from '@/utils/mediaSession';
import {
  fallbackMediaUrl,
  preferredMediaUrl,
  rememberMediaSuccess,
  forgetMediaUrl,
  streamFallbackUrl,
} from '@/utils/media';

let audio = new Audio();
audio.preload = 'auto';
const STORE_VOLUME = 'yue.volume';
let retryTimer = 0;
let loadVersion = 0;
let recovering = false;
let lastProgressAt = Date.now();
let lastProgressTime = 0;
let wantsPlayback = false;
let userPaused = false;
let nextTrack: (() => void) | null = null;
let lastSystemUpdate = 0;
type RefreshMedia = (track: Track, failedUrl: string, lower: boolean) => Promise<Track>;
let refreshMedia: RefreshMedia | null = null;
let sourceURL = '';
let prepared: {
  track: Track;
  media: HTMLAudioElement;
  timer: number;
  retries: number;
  refreshing: boolean;
  resolvedURL: string;
} | null = null;
const sameEntry = (a: Track | null, b: Track | null) =>
  !!a && !!b && (a.queueId ? a.queueId === b.queueId : a.source === b.source && a.id === b.id);

function clearPrepared() {
  const old = prepared;
  prepared = null;
  if (!old) return;
  window.clearTimeout(old.timer);
  old.media.pause();
  old.media.removeAttribute('src');
  old.media.load();
}

export const usePlayerStore = defineStore('player', {
  state: () => ({
    // The active element changes only when a prepared next track is promoted.
    media: markRaw(audio),
    track: null as Track | null,
    ready: false,
    playing: false,
    loading: false,
    time: 0,
    duration: 0,
    volume: (() => {
      try {
        const saved = localStorage.getItem(STORE_VOLUME);
        const raw = saved === null ? NaN : Number(saved);
        return Number.isFinite(raw) && raw >= 0 ? Math.min(1, raw) : 0.7;
      } catch {
        return 0.7;
      }
    })(),
    muted: false,
    interrupted: false,
    blocked: false,
    failed: false,
    trackId: '',
    startedAt: 0,
    offset: 0,
    _inited: false,
    _retries: 0,
  }),
  actions: {
    targetTime(): number {
      return this.startedAt ? Math.max(0, (Date.now() + this.offset - this.startedAt) / 1000) : 0;
    },
    setRefreshHandler(handler: RefreshMedia | null) {
      refreshMedia = handler;
    },
    configureSession() {
      setMediaActions({
        play: () => {
          this.seekToTarget(true);
          void this.play();
        },
        pause: () => this.pause(),
        stop: () => this.pause(),
        ...(nextTrack ? { nexttrack: () => nextTrack?.() } : {}),
      });
    },
    beginSession(onNext: () => void) {
      userPaused = false;
      nextTrack = onNext;
      this.interrupted = false;
      this.configureSession();
    },
    endSession() {
      this.load(null, 0, 0, false);
      nextTrack = null;
      setMediaActions({});
      updateMediaSession(null, false, 0, 0);
      configureAudioSession(false);
    },
    updateSystemState() {
      updateMediaSession(
        this.track,
        this.playing && !audio.paused,
        audio.currentTime,
        this.duration,
      );
    },
    resumePage() {
      // A delayed JS callback does not mean that native background audio stalled.
      lastProgressAt = Date.now();
      lastProgressTime = audio.currentTime;
      if (wantsPlayback && !userPaused && !audio.paused && !this.interrupted) this.seekToTarget();
      this.updateSystemState();
    },
    checkProgress() {
      const now = Date.now();
      if (Math.abs(audio.currentTime - lastProgressTime) > 0.05) {
        lastProgressAt = now;
        lastProgressTime = audio.currentTime;
      }
      if (document.hidden || this.interrupted || userPaused) return;
      if (
        wantsPlayback &&
        !this.blocked &&
        !this.failed &&
        !audio.ended &&
        audio.getAttribute('src') &&
        now - lastProgressAt >
          (audio.readyState < HTMLMediaElement.HAVE_CURRENT_DATA ? 5000 : 12000)
      )
        this.recover();
    },
    /** 把播放失败上报给服务端（只记日志，用于排查「没声音」这类问题）。 */
    reportError(kind: string, detail: Record<string, unknown> = {}) {
      const track = this.track;
      const src = audio?.currentSrc || audio?.getAttribute('src') || '';
      let host = '';
      try {
        host = src ? new URL(src).host : '';
      } catch {
        host = '';
      }
      const payload = {
        kind,
        code: audio?.error?.code ?? 0,
        message: audio?.error?.message ?? '',
        srcHost: host,
        srcHead: src.slice(0, 120),
        trackId: track?.id || '',
        source: track?.source || '',
        name: track?.name || '',
        retries: this._retries,
        blocked: this.blocked,
        at: Date.now(),
        ...detail,
      };
      try {
        void fetch('/api/playback/report', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
          keepalive: true,
          credentials: 'same-origin',
        });
      } catch {
        /* 上报失败不影响播放 */
      }
    },

    bindMedia(el: HTMLAudioElement) {
      const on = (name: string, handler: () => void) =>
        el.addEventListener(name, () => {
          if (el === audio) handler();
        });
      on('timeupdate', () => {
        this.time = el.currentTime;
        if (Math.abs(el.currentTime - lastProgressTime) > 0.05) {
          lastProgressAt = Date.now();
          lastProgressTime = el.currentTime;
        }
        if (Date.now() - lastSystemUpdate > 1000) {
          lastSystemUpdate = Date.now();
          this.updateSystemState();
        }
      });
      on('loadedmetadata', () => {
        this.duration = Number.isFinite(el.duration) ? el.duration : 0;
        this.seekToTarget(true);
        this.updateSystemState();
      });
      on('play', () => {
        if (!this.track || !el.getAttribute('src')) return;
        userPaused = false;
        wantsPlayback = true;
        this.interrupted = false;
        this.playing = true;
        this.blocked = false;
      });
      on('pause', () => {
        if (wantsPlayback && !userPaused && !this.loading && !el.ended && !el.error) {
          this.pause();
          this.interrupted = true;
        }
        this.playing = false;
        this.updateSystemState();
      });
      on('error', () => {
        this.reportError('media-error');
        if (wantsPlayback) this.recover();
      });
      on('waiting', () => {
        this.loading = true;
      });
      on('playing', () => {
        this.loading = false;
        this.failed = false;
        this.interrupted = false;
        this.updateSystemState();
      });
      on('canplay', () => {
        this.ready = true;
        this.loading = false;
        if (this.track) rememberMediaSuccess(this.track.url, el.getAttribute('src') || '');
      });
    },
    init() {
      if (this._inited) return;
      this._inited = true;
      this.bindMedia(audio);
      audio.volume = this.volume;
      audio.muted = this.muted;
      this.configureSession();
      window.setInterval(() => this.checkProgress(), 1000);
      document.addEventListener('visibilitychange', () => {
        if (!document.hidden) this.resumePage();
      });
      window.addEventListener('pageshow', () => this.resumePage());
    },
    prepareNext(track: Track | null) {
      this.init();
      if (sameEntry(prepared?.track || null, track) && prepared?.track.url === track?.url) return;
      clearPrepared();
      if (!track?.url || sameEntry(this.track, track)) return;
      const next = new Audio();
      next.preload = 'auto';
      this.bindMedia(next);
      const candidate = {
        track: { ...track },
        media: next,
        timer: 0,
        retries: 0,
        refreshing: false,
        resolvedURL: track.url,
      };
      prepared = candidate;
      const fallback = async () => {
        if (prepared !== candidate || next === audio || candidate.refreshing) return;
        window.clearTimeout(candidate.timer);
        if (candidate.retries >= 3) return;
        candidate.retries++;
        let url = fallbackMediaUrl(next.src);
        if (!url && refreshMedia && track.queueId) {
          candidate.refreshing = true;
          try {
            const fresh = await refreshMedia(track, candidate.resolvedURL, candidate.retries > 1);
            candidate.resolvedURL = fresh.url;
            url = fresh.url;
          } catch {
            /* Current playback can still request a fresh source later. */
          }
          candidate.refreshing = false;
        }
        // 预取也要有同源兜底，否则下一首开播时同样会卡在 403 节点上。
        if (candidate.retries >= 2 && (track.source !== 'bili' || !url))
          url = streamFallbackUrl(track, true) || url;
        if (prepared !== candidate || next === audio || !url) return;
        next.src = url;
        next.load();
        candidate.timer = window.setTimeout(() => {
          if (next.readyState < HTMLMediaElement.HAVE_FUTURE_DATA) void fallback();
        }, 3500);
      };
      next.addEventListener('error', () => {
        window.clearTimeout(candidate.timer);
        candidate.timer = window.setTimeout(() => void fallback(), candidate.retries ? 2200 : 0);
      });
      next.addEventListener('canplay', () => {
        window.clearTimeout(candidate.timer);
        rememberMediaSuccess(candidate.track.url, next.getAttribute('src') || '');
      });
      next.src = preferredMediaUrl(track.url);
      next.load();
      candidate.timer = window.setTimeout(() => {
        if (next.readyState < HTMLMediaElement.HAVE_FUTURE_DATA) fallback();
      }, 3500);
    },
    recover() {
      if (
        retryTimer ||
        recovering ||
        !wantsPlayback ||
        userPaused ||
        this.interrupted ||
        !audio.getAttribute('src')
      )
        return;
      if (this._retries >= 3) {
        this.failed = true;
        this.loading = false;
        this.reportError('retries-exhausted');
        return;
      }
      this._retries++;
      const attempt = this._retries;
      const version = loadVersion;
      const track = this.track;
      if (track) forgetMediaUrl(track.url);
      retryTimer = window.setTimeout(
        async () => {
          retryTimer = 0;
          if (version !== loadVersion || !wantsPlayback) return;
          recovering = true;
          let refreshed: Track | null = null;
          try {
            if (refreshMedia && track?.queueId)
              refreshed = await refreshMedia(track, sourceURL || track.url, attempt > 1);
          } catch {
            /* A local CDN fallback remains available when the API is temporarily unavailable. */
          }
          if (version !== loadVersion || !wantsPlayback) return;
          recovering = false;
          const oldUrl = audio.getAttribute('src') || '';
          let url = refreshed?.url || '';
          if (!url || url === oldUrl) url = fallbackMediaUrl(oldUrl) || url || oldUrl;
          // 最后一招：走同源 /api/stream。命中对象存储就直连 COS，没命中由服务端
          // 挑一个健康的 CDN 节点再 302，绕开节点 403 与签名过期。
          if (attempt >= 2 && (track?.source !== 'bili' || !refreshed)) {
            const proxied = streamFallbackUrl(track, true);
            if (proxied && proxied !== url) url = proxied;
          }
          if (refreshed) sourceURL = refreshed.url;
          lastProgressAt = Date.now();
          lastProgressTime = 0;
          this.loading = true;
          this.blocked = false;
          audio.src = url;
          audio.load();
          void this.play();
        },
        attempt === 1 ? 400 : 2200,
      );
    },
    load(track: Track | null, startedAt: number, offset: number, autoPlay = true) {
      this.init();
      const unchanged =
        sameEntry(this.track, track) &&
        this.startedAt === startedAt &&
        this.track?.url === track?.url;
      this.offset = offset;
      if (unchanged) return;
      window.clearTimeout(retryTimer);
      retryTimer = 0;
      recovering = false;
      loadVersion++;
      autoPlay = autoPlay && !userPaused;
      wantsPlayback = autoPlay;
      if (autoPlay) this.interrupted = false;
      lastProgressAt = Date.now();
      lastProgressTime = 0;
      const newPlayback = this.startedAt !== startedAt;
      this.startedAt = startedAt;
      this._retries = 0;
      this.failed = false;
      this.blocked = false;
      this.track = track ? { ...track } : null;
      sourceURL = track?.url || '';
      this.time = 0;
      this.duration = track?.duration || 0;
      this.trackId = track?.id || '';
      if (!track?.url) {
        wantsPlayback = false;
        if (!track) clearPrepared();
        audio.pause();
        audio.removeAttribute('src');
        audio.load();
        this.playing = false;
        this.loading = false;
        this.ready = false;
        return;
      }
      if (
        sameEntry(prepared?.track || null, track) &&
        prepared?.track.url === track.url &&
        !prepared.media.error &&
        !document.hidden
      ) {
        const old = audio;
        const next = prepared!;
        prepared = null;
        window.clearTimeout(next.timer);
        audio = next.media;
        sourceURL = next.resolvedURL;
        this.media = markRaw(audio);
        old.pause();
        old.removeAttribute('src');
        old.load();
        audio.volume = this.volume;
        audio.muted = this.muted;
        this.ready = audio.readyState >= HTMLMediaElement.HAVE_METADATA;
        this.loading = audio.readyState < HTMLMediaElement.HAVE_FUTURE_DATA;
        this.duration = Number.isFinite(audio.duration) ? audio.duration : track.duration;
        this.seekToTarget(true);
      } else {
        let playbackURL = preferredMediaUrl(track.url);
        if (
          sameEntry(prepared?.track || null, track) &&
          prepared?.track.url === track.url &&
          !prepared.media.error
        ) {
          playbackURL = prepared.media.getAttribute('src') || playbackURL;
          sourceURL = prepared.resolvedURL;
        }
        if (sameEntry(prepared?.track || null, track)) clearPrepared();
        if (audio.getAttribute('src') === playbackURL && !audio.error) {
          this.ready = audio.readyState >= HTMLMediaElement.HAVE_METADATA;
          this.loading = audio.readyState < HTMLMediaElement.HAVE_FUTURE_DATA;
          this.seekToTarget(true, newPlayback);
        } else {
          this.ready = false;
          this.loading = true;
          audio.src = playbackURL;
          audio.load();
        }
      }
      this.updateSystemState();
      if (autoPlay) void this.play();
    },
    async play(): Promise<void> {
      this.init();
      if (!wantsPlayback) lastProgressAt = Date.now();
      wantsPlayback = true;
      userPaused = false;
      this.interrupted = false;
      configureAudioSession(true);
      this.configureSession();
      if (!audio.getAttribute('src')) return;
      const version = loadVersion;
      try {
        await audio.play();
        if (version === loadVersion) this.blocked = false;
      } catch (e) {
        if (version !== loadVersion) return;
        const name = e instanceof Error ? e.name : '';
        if (name === 'AbortError') return;
        if (name === 'NotAllowedError') {
          this.blocked = true;
          this.loading = false;
          this.reportError('autoplay-blocked');
        } else this.recover();
      }
    },
    retry() {
      window.clearTimeout(retryTimer);
      retryTimer = 0;
      recovering = false;
      loadVersion++;
      this._retries = 0;
      this.failed = false;
      wantsPlayback = true;
      userPaused = false;
      this.interrupted = false;
      this.recover();
    },
    pause() {
      userPaused = true;
      wantsPlayback = false;
      loadVersion++;
      recovering = false;
      window.clearTimeout(retryTimer);
      retryTimer = 0;
      audio.pause();
      this.updateSystemState();
    },
    toggle() {
      if (this.playing) this.pause();
      else {
        this.seekToTarget(true);
        void this.play();
      }
    },
    setVolume(v: number) {
      this.volume = Math.max(0, Math.min(1, v));
      audio.volume = this.volume;
      try {
        localStorage.setItem(STORE_VOLUME, String(this.volume));
      } catch {
        // 禁用存储时，音量仍在当前页面生效。
      }
      if (this.volume > 0 && this.muted) this.toggleMute();
    },
    toggleMute() {
      this.muted = !this.muted;
      audio.muted = this.muted;
    },
    seekTo(sec: number) {
      if (!audio.getAttribute('src')) return;
      try {
        audio.currentTime = Math.max(0, Math.min(sec, audio.duration || sec));
      } catch {
        /* metadata not ready */
      }
    },
    seekToTarget(force = false, rewind = false) {
      if (
        !audio.getAttribute('src') ||
        !Number.isFinite(audio.duration) ||
        audio.duration <= 0 ||
        (audio.seeking && !rewind)
      )
        return;
      if (!force && audio.readyState < HTMLMediaElement.HAVE_FUTURE_DATA) return;
      const target = Math.min(this.targetTime(), audio.duration - 0.5);
      if (target < 0) return;
      if (!force) {
        let buffered = false;
        for (let i = 0; i < audio.buffered.length; i++)
          if (audio.buffered.start(i) <= target && target < audio.buffered.end(i)) buffered = true;
        if (!buffered) return;
      }
      if (force) {
        // 中途进房时会先按服务器时间轴跳到歌曲中段。部分网易云 CDN 对「非 0 起点的
        // Range 请求」直接 416/断流，表现就是进房后一直 00:00 且提示无法播放。
        // 所以强制模式也要先确认该位置真的可 seek，不可 seek 就从头播（先出声，再纠正）。
        let seekable = false;
        try {
          for (let i = 0; i < audio.seekable.length; i++) {
            if (audio.seekable.start(i) <= target && target <= audio.seekable.end(i)) {
              seekable = true;
              break;
            }
          }
        } catch {
          seekable = false;
        }
        if (!seekable) return;
      }
      const drift = target - audio.currentTime;
      if (drift > 1.5 || (rewind && drift < 0)) this.seekTo(target);
    },
    sync(offset: number) {
      this.offset = offset;
      this.seekToTarget();
    },
  },
});
