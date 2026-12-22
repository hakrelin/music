<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import Icon from '@/components/Icon.vue';
import StickerPicker from '@/components/room/StickerPicker.vue';
import { uploadSticker } from '@/api/stickers';
import { useUiStore } from '@/stores/ui';
import { useRoomStore } from '@/stores/room';
const room = useRoomStore();
const ui = useUiStore();
const draft = ref('');
const box = ref<HTMLElement | null>(null);
const unread = ref(false);
const showStickers = ref(false);
const stickerRef = ref<InstanceType<typeof StickerPicker> | null>(null);
/** 输入框上方留出的高度：表情面板贴着它展开，避免盖住输入框 */
const stickerBottom = ref(96);
const composerRef = ref<HTMLElement | null>(null);
/** 直接发图片：选本地图片 → 上传 → 当作图片消息发出去（面板同时收起） */
const imageInput = ref<HTMLInputElement | null>(null);
const uploadingImage = ref(false);
function pickImage() {
  if (!room.joined || uploadingImage.value) return;
  imageInput.value?.click();
}
async function onImageChosen(ev: Event) {
  const input = ev.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  uploadingImage.value = true;
  try {
    const item = await uploadSticker(file, { temp: true });
    room.chatSendSticker(item.id);
    showStickers.value = false;
    void nextTick(bottom);
  } catch (e) {
    ui.error(e instanceof Error ? e.message : '发送图片失败');
  } finally {
    uploadingImage.value = false;
  }
}

function toggleStickers() {
  if (!showStickers.value) {
    // 面板底部 = 输入框高度 + 容器内边距(14) + 间隙(12)，保证不压住输入框
    const h = composerRef.value?.offsetHeight ?? 84;
    stickerBottom.value = h + 26;
  }
  showStickers.value = !showStickers.value;
}
function bottom() {
  if (box.value) {
    box.value.scrollTop = box.value.scrollHeight;
    unread.value = false;
  }
}
function sendSticker(id: string) {
  room.chatSendSticker(id);
  showStickers.value = false; // 发完就收起，别挡着聊天框
  void nextTick(bottom);
}

// 点面板以外的地方收起表情面板
function onDocPointerDown(ev: MouseEvent | TouchEvent) {
  if (!showStickers.value) return;
  const target = ev.target as HTMLElement | null;
  if (!target) return;
  if (target.closest('.sticker-pop') || target.closest('.sticker-btn') || target.closest('.image-btn')) {
    return;
  }
  showStickers.value = false;
}
watch(
  () => room.chat.length,
  async () => {
    const el = box.value;
    const stick = !el || el.scrollHeight - el.scrollTop - el.clientHeight < 70;
    await nextTick();
    if (stick) bottom();
    else unread.value = true;
  },
);
onMounted(() => {
  void nextTick(bottom);
  document.addEventListener('pointerdown', onDocPointerDown, true);
});
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocPointerDown, true);
});
function send() {
  if (!draft.value.trim()) return;
  room.chatSend(draft.value);
  draft.value = '';
  void nextTick(bottom);
}
function color(name: string) {
  return ['sage', 'rose', 'gold', 'blue'][
    Array.from(name).reduce((n, c) => n + c.charCodeAt(0), 0) % 4
  ];
}
</script>
<template>
  <section class="chat-panel" aria-label="房间聊天">
    <div class="members" aria-label="在线成员">
      <span class="m-label">在线 {{ room.members.length || room.online }} 人</span>
      <span v-for="m in room.members" :key="m.nick" class="m-chip" :class="m.role">{{ m.nick }}</span>
    </div>
    <header>
      <h2 class="panel-title"><Icon name="chat" :size="17" />一起聊聊</h2>
      <span><i class="online-dot" />{{ room.online }} 人在听</span>
    </header>
    <div
      ref="box"
      class="messages"
      tabindex="0"
      aria-label="聊天记录"
      @scroll="box && box.scrollHeight - box.scrollTop - box.clientHeight < 30 && (unread = false)"
    >
      <p v-if="!room.chat.length" class="empty">还没有人说话，打个招呼吧。</p>
      <template v-for="(m, i) in room.chat" :key="m.ts + '-' + i"
        ><p v-if="m.type === 'notice' || m.type === 'system'" class="notice">{{ m.content }}</p>
        <div
          v-else
          class="message"
          :class="{ self: m.session ? m.session === room.self?.session : m.nick === room.nick }"
        >
          <span class="chat-avatar" :class="color(m.nick)">{{ m.nick.slice(0, 1) }}</span>
          <div class="message-main">
            <div class="message-meta">
              <b>{{ m.nick }}</b
              ><time>{{
                new Date(m.ts).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
              }}</time>
            </div>
            <p v-if="m.content" class="bubble">{{ m.content }}</p>
            <a
              v-for="(img, k) in m.images || []"
              :key="k"
              :href="img"
              target="_blank"
              rel="noreferrer"
              ><img
                :src="img"
                :alt="m.content ? '聊天图片' : '表情包'"
                class="chat-image"
                :class="{ sticker: !m.content }"
                loading="lazy"
            /></a>
          </div></div
      ></template>
    </div>
    <button v-if="unread" class="unread" @click="bottom">
      有新消息 <Icon name="down" :size="12" />
    </button>
    <form ref="composerRef" class="composer" @submit.prevent="send">
      <label class="visually-hidden" for="chat-draft">聊天消息</label
      ><textarea
        id="chat-draft"
        v-model="draft"
        maxlength="200"
        placeholder="聊点什么？"
        :disabled="!room.joined"
        rows="2"
        @keydown.enter.exact.prevent="send"
      />
      <div class="composer-bottom">
        <button
          class="sticker-btn"
          type="button"
          :disabled="!room.joined"
          :aria-expanded="showStickers"
          aria-label="表情包"
          @click="toggleStickers"
        >
          <Icon name="smile" :size="15" />
        </button>
        <button
          class="image-btn"
          type="button"
          :disabled="!room.joined || uploadingImage"
          :aria-label="uploadingImage ? '图片发送中' : '发送图片'"
          @click="pickImage"
        >
          <Icon name="image" :size="15" />
        </button>
        <input
          ref="imageInput"
          class="hidden-file"
          type="file"
          accept="image/png,image/jpeg,image/gif,image/webp"
          @change="onImageChosen"
        />
        <span class="hint-text">Enter 发送 · Shift + Enter 换行</span
        ><button :disabled="!room.joined || !draft.trim()" aria-label="发送消息">
          <Icon name="arrow" :size="16" />
        </button>
      </div>
    </form>
    <StickerPicker
      v-if="showStickers"
      ref="stickerRef"
      :style="{ '--sticker-bottom': stickerBottom + 'px' }"
      @pick="sendSticker"
      @close="showStickers = false"
    />
  </section>
</template>
<style scoped>
.chat-panel {
  height: 100%;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  min-height: 0;
  position: relative;
}
header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 0;
  gap: 10px;
}
header h2 {
  font-size: 14px;
}
header > span {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  color: var(--muted);
}
header .online-dot {
  width: 4px;
  height: 4px;
  box-shadow: none;
}
.messages {
  flex: 1;
  min-height: 0;
  overflow: auto;
  display: flex;
  flex-direction: column;
  gap: 20px;
  padding-right: 3px;
}
.notice {
  text-align: center;
  font-size: 11px;
  color: #676d60;
  padding: 0 10px;
  overflow-wrap: anywhere;
}
.message {
  display: flex;
  align-items: flex-start;
  gap: 9px;
}
.chat-avatar {
  width: 29px;
  height: 29px;
  display: grid;
  place-items: center;
  border-radius: 10px;
  font-size: 13px;
  flex: none;
  background: #eaf0df;
  color: #5e704f;
}
.rose {
  background: #f5e4df;
  color: #8a6058;
}
.gold {
  background: #f5ecd7;
  color: #7b683a;
}
.blue {
  background: #e5edf0;
  color: #566c75;
}
.message-main {
  min-width: 0;
  flex: 1;
}
.message-meta {
  display: flex;
  align-items: center;
  gap: 9px;
  margin-bottom: 5px;
  min-width: 0;
}
.message-meta b {
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-soft);
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.message-meta time {
  font-size: 10px;
  color: #686c64;
  flex: none;
}
.bubble {
  display: inline-block;
  padding: 9px 11px;
  background: #f2f4ed;
  border-radius: 0 10px 10px 10px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-soft);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.self .bubble {
  background: #eaf2e5;
}
.chat-image {
  margin-top: 7px;
  max-width: 100%;
  max-height: 250px;
  object-fit: contain;
  border-radius: 8px;
}
/* 纯表情消息：不加气泡边距，缩到 150px 高，一屏能看下好几张 */
.chat-image.sticker {
  margin-top: 0;
  max-height: 150px;
  max-width: 150px;
  background: transparent;
}
.composer {
  margin-top: 20px;
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 11px;
  background: #fafbf8;
  flex: none;
}
.composer:focus-within {
  border-color: #abc2a1;
}
.composer textarea {
  width: 100%;
  border: 0;
  outline: none;
  background: none;
  resize: none;
  font-size: 13px;
  line-height: 1.8;
  min-height: 43px;
}
.composer textarea::placeholder {
  color: #686c61;
}
.composer-bottom {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 5px;
  margin-top: 3px;
}
.composer-bottom span {
  font-size: 10px;
  color: #646b60;
}
.composer-bottom .hint-text {
  flex: 1;
  text-align: center;
}
/* 表情包 / 图片按钮：和发送按钮同一尺寸，但用浅色区分主次动作 */
.composer-bottom .sticker-btn,
.composer-bottom .image-btn {
  background: #eef1ea;
  color: #4d5648;
  width: 28px;
}
.composer-bottom .image-btn:disabled {
  opacity: 0.55;
}
/* 隐藏的本地文件选择器 */
.hidden-file {
  display: none;
}
.composer-bottom .sticker-btn[aria-expanded='true'] {
  background: #dfeacd;
  color: #507448;
}
.composer-bottom button {
  height: 27px;
  width: 30px;
  display: grid;
  place-items: center;
  border-radius: 7px;
  background: #dfeacd;
  color: #507448;
}
.composer-bottom button:disabled {
  opacity: 0.5;
}
.unread {
  position: absolute;
  bottom: 132px;
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 5px 11px;
  border-radius: 20px;
  background: var(--green);
  color: #fff;
  font-size: 12px;
  box-shadow: var(--shadow-card);
}
@media (max-width: 900px) {
  .bubble {
    font-size: 13px;
  }
  .message-meta b {
    font-size: 13px;
  }
  .message-meta time {
    font-size: 11px;
  }
  .composer textarea {
    font-size: 13px;
  }
  .composer-bottom span {
    font-size: 11px;
  }
  .chat-avatar {
    width: 32px;
    height: 32px;
    font-size: 14px;
  }
  .notice {
    font-size: 12px;
  }
}
.members { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; padding: 6px 0; border-bottom: 1px solid #e6e3da; max-height: 76px; overflow: auto; flex: none; }
.m-label { font-size: 11px; color: #8b8f86; }
.m-chip { font-size: 11px; padding: 1px 7px; border-radius: 9px; background: #eef1ea; color: #4d5648; }
.m-chip.admin, .m-chip.root { background: #e3f0e6; color: #1d6b3a; font-weight: 600; }
@media (max-height: 500px) {
  .chat-panel { padding: 6px 12px; }
  .members { max-height: 30px; padding: 2px 0; }
  header { padding: 4px 0; }
  .composer { margin-top: 6px; padding: 5px 8px; }
  .composer textarea { height: 26px; min-height: 26px; line-height: 1.4; }
}
</style>
