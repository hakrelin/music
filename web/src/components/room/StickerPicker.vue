<script setup lang="ts">
/**
 * 表情包选择器：点一下就发出去，右上角可以批量导入本地图片。
 *
 * 设计要点：
 *  - 列表来自 /api/stickers，导入时直接把 File 当请求体，2MB 以内、
 *    PNG/JPEG/GIF/WebP 有效（服务端还会再嗅探一次类型）。
 *  - 删除只对管理员开放（服务端 requireAdmin 校验），失败的提示原样透出。
 */
import { onMounted, ref } from 'vue';
import Icon from '@/components/Icon.vue';
import {
  deleteSticker,
  hasStickerToken,
  listStickers,
  uploadSticker,
  type Sticker,
} from '@/api/stickers';
import { pruneStickers, vSticker } from './stickerCache';
import { useUiStore } from '@/stores/ui';
import { useRoomStore } from '@/stores/room';

const emit = defineEmits<{ pick: [id: string]; close: [] }>();
const ui = useUiStore();
const room = useRoomStore();
const items = ref<Sticker[]>([]);
const loading = ref(false);
const uploading = ref(false);
const fileInput = ref<HTMLInputElement | null>(null);

async function load() {
  loading.value = true;
  try {
    items.value = await listStickers();
    void pruneStickers(items.value).catch(() => {});
  } catch (e) {
    ui.error(e instanceof Error ? e.message : '表情包加载失败');
  } finally {
    loading.value = false;
  }
}

function openPicker() {
  fileInput.value?.click();
}

async function onFiles(ev: Event) {
  const input = ev.target as HTMLInputElement;
  const files = Array.from(input.files || []);
  input.value = '';
  if (!files.length) return;
  uploading.value = true;
  let ok = 0;
  for (const f of files) {
    try {
      await uploadSticker(f);
      ok += 1;
    } catch (e) {
      ui.error(`${f.name}：${e instanceof Error ? e.message : '导入失败'}`);
    }
  }
  uploading.value = false;
  if (ok) {
    ui.ok(`已导入 ${ok} 张表情`);
    await load();
  }
}

/** 只有「自己传的」（本机有 token）或房间管理员才显示删除按钮。 */
function canDelete(item: Sticker): boolean {
  if (item.builtin) return false;
  return hasStickerToken(item.id) || room.isAdmin;
}

async function remove(item: Sticker, ev: Event) {
  ev.stopPropagation();
  if (!confirm(`删除表情「${item.name}」？`)) return;
  try {
    // 本机有上传凭证就走 HTTP（不依赖房间身份）；否则走房间管理员删除
    if (hasStickerToken(item.id)) await deleteSticker(item.id);
    else await room.deleteStickerAsAdmin(item.id);
    items.value = items.value.filter((it) => it.id !== item.id);
    void pruneStickers(items.value).catch(() => {});
  } catch (e) {
    ui.error(e instanceof Error ? e.message : '删除失败');
  }
}

onMounted(() => {
  void load();
});

defineExpose({ load });
</script>

<template>
  <div class="sticker-pop" role="dialog" aria-label="表情包">
    <div class="pop-head">
      <b>表情包</b>
      <div class="pop-actions">
        <button class="ghost" type="button" :disabled="uploading" @click="openPicker">
          <Icon name="plus" :size="13" />{{ uploading ? '导入中…' : '导入' }}
        </button>
        <button class="ghost" type="button" aria-label="关闭" @click="emit('close')">
          <Icon name="close" :size="13" />
        </button>
      </div>
    </div>
    <input
      ref="fileInput"
      class="hidden-input"
      type="file"
      accept="image/png,image/jpeg,image/gif,image/webp"
      multiple
      @change="onFiles"
    />
    <p v-if="loading" class="hint">加载中…</p>
    <p v-else-if="!items.length" class="hint">
      还没有表情，点「导入」选几张本地图片（PNG/JPG/GIF/WebP，单张 ≤ 2MB）
    </p>
    <div v-else class="grid">
      <button
        v-for="it in items"
        :key="it.id"
        class="cell"
        type="button"
        :title="it.name"
        @click="emit('pick', it.id)"
      >
        <img v-sticker="it.id" :alt="it.name" decoding="async" />
        <span
          v-if="canDelete(it)"
          class="del"
          role="button"
          :aria-label="hasStickerToken(it.id) ? '删除这张表情' : '删除（只能删自己上传的）'"
          @click="remove(it, $event)"
        >
          <Icon name="close" :size="10" />
        </span>
      </button>
    </div>
  </div>
</template>

<style scoped>
.sticker-pop {
  position: absolute;
  right: 12px;
  bottom: var(--sticker-bottom);
  /* 比之前宽一点、高一点：62px 的格子看不清表情细节 */
  width: 344px;
  /* 聊天区会裁剪溢出内容，扣掉输入框和顶部间距后只让表情列表滚动。 */
  --picker-limit: min(420px, 56vh);
  max-height: min(var(--picker-limit), 100% - var(--sticker-bottom) - 4px);
  display: flex;
  flex-direction: column;
  background: var(--card, #fff);
  border: 1px solid var(--line, #e6e3da);
  border-radius: 12px;
  box-shadow: 0 12px 32px rgba(40, 44, 34, 0.14);
  padding: 10px;
  z-index: 30;
}
.pop-head {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--line, #e6e3da);
}
.pop-head b {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-soft, #4d5648);
}
.pop-actions {
  display: flex;
  gap: 4px;
}
.ghost {
  height: 24px;
  padding: 0 7px;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  border-radius: 7px;
  background: #eef1ea;
  color: #4d5648;
  font-size: 11px;
}
.ghost:disabled {
  opacity: 0.55;
}
.hidden-input {
  display: none;
}
.hint {
  font-size: 11px;
  line-height: 1.7;
  color: #7d8177;
  padding: 10px 4px;
}
.grid {
  min-height: 0;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  /* 固定行高而不是 aspect-ratio：老浏览器/WebView 里 aspect-ratio + 百分比高度会失效，
     导致图片按原始尺寸撑破格子（表现为表情互相叠在一起）。 */
  grid-auto-rows: 76px;
  gap: 7px;
  padding: 8px 2px 2px;
  overflow-y: auto;
  overflow-x: hidden;
}
.cell {
  position: relative;
  height: 100%;
  min-height: 0;
  padding: 2px;
  border-radius: 8px;
  background: #f5f6f2;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}
.cell:hover {
  background: #eaf2e5;
}
.cell img {
  display: block;
  width: auto;
  height: auto;
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}
.del {
  position: absolute;
  top: 2px;
  right: 2px;
  width: 16px;
  height: 16px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: rgba(0, 0, 0, 0.45);
  color: #fff;
}
@media (max-width: 900px) {
  /* 手机上贴着输入框上方展开，宽度跟着屏幕走，别挡住发送按钮 */
  .sticker-pop {
    width: min(320px, calc(100% - 16px));
    right: 8px;
    --picker-limit: min(360px, 46vh);
    padding: 8px;
  }
  .grid {
    grid-auto-rows: 64px;
    gap: 6px;
  }
}
</style>
