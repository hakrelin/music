import { defineStore } from 'pinia';

export type ToastKind = 'info' | 'ok' | 'warn' | 'error';

export interface Toast {
  id: number;
  text: string;
  kind: ToastKind;
}

let seq = 0;
const GUIDE_KEY = 'yue.guideSeen';

function hasSeenGuide() {
  try {
    return localStorage.getItem(GUIDE_KEY) === '1';
  } catch {
    return false;
  }
}

type RoomDisplay = 'coverVisible' | 'queueVisible' | 'chatVisible';
const DEFAULT_DISPLAY: Record<RoomDisplay, boolean> = {
  coverVisible: false,
  queueVisible: true,
  chatVisible: true,
};

function savedDisplay(key: RoomDisplay): boolean {
  try {
    const saved = localStorage.getItem(`yue.${key}`);
    if (saved === null) return DEFAULT_DISPLAY[key];
    return saved === 'true';
  } catch {
    return DEFAULT_DISPLAY[key];
  }
}

export const useUiStore = defineStore('ui', {
  state: () => ({
    toasts: [] as Toast[],
    guideSeen: hasSeenGuide(),
    coverVisible: savedDisplay('coverVisible'),
    queueVisible: savedDisplay('queueVisible'),
    chatVisible: savedDisplay('chatVisible'),
  }),
  actions: {
    dismissGuide() {
      this.guideSeen = true;
      try {
        localStorage.setItem(GUIDE_KEY, '1');
      } catch {
        // 禁用本地存储时，仍可在本次浏览期间记住选择。
      }
    },
    toggleRoomDisplay(key: RoomDisplay) {
      this[key] = !this[key];
      try {
        localStorage.setItem(`yue.${key}`, String(this[key]));
      } catch {
        // 当前页面仍可切换；浏览器不允许存储时不影响听歌。
      }
    },
    toast(text: string, kind: ToastKind = 'info', ms = 2800) {
      const id = ++seq;
      this.toasts.push({ id, text, kind });
      window.setTimeout(() => this.dismiss(id), ms);
      return id;
    },
    ok(text: string) {
      return this.toast(text, 'ok');
    },
    warn(text: string) {
      return this.toast(text, 'warn', 3400);
    },
    error(text: string) {
      return this.toast(text, 'error', 4000);
    },
    dismiss(id: number) {
      this.toasts = this.toasts.filter((t) => t.id !== id);
    }
  }
});
