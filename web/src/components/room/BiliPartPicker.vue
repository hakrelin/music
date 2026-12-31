<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import AppDialog from '@/components/AppDialog.vue';
import { useRoomStore } from '@/stores/room';
import type { Track } from '@/types';
import { formatTime } from '@/utils/lyric';

const props = defineProps<{ video: Track | null; selected?: string; picked: Set<string> }>();
const emit = defineEmits<{ close: []; choose: [video: Track, part: Track] }>();
const room = useRoomStore();
const parts = ref<Track[]>([]);
const filter = ref('');
const loading = ref(false);
const error = ref('');
let cachedID = '';
let request = 0;

async function load() {
  const video = props.video;
  const token = ++request;
  filter.value = '';
  error.value = '';
  loading.value = false;
  if (!video || cachedID === video.id) return;
  loading.value = true;
  try {
    const result = await room.getPlaylist('parts:' + video.id, 'bili');
    if (token !== request) return;
    if (!result.tracks.length) throw new Error('没有找到分 P，请刷新收藏夹后重试。');
    cachedID = video.id;
    parts.value = result.tracks.map(({ id, partNumber, partTitle, duration }) => {
      const suffix = partTitle && partTitle !== video.name ? ' ' + partTitle : '';
      const name = video.name + ' (P' + partNumber + suffix + ')';
      return { ...video, id, partNumber, partTitle, duration, name };
    });
  } catch (e) {
    if (token === request) error.value = e instanceof Error ? e.message : '分 P 加载失败';
  } finally {
    if (token === request) loading.value = false;
  }
}
watch(() => props.video, load, { immediate: true });

const visible = computed(() => {
  const q = filter.value.trim().toLowerCase();
  if (!q) return parts.value;
  if (/^p?\d+$/.test(q)) return parts.value.filter(t => (t.partNumber || 1) === Number(q.replace('p', '')));
  return parts.value.filter(t => (t.partTitle || t.name).toLowerCase().includes(q));
});
</script>

<template>
  <AppDialog :open="!!video" title="选择分 P" @close="emit('close')">
    <template v-if="video">
      <h3>{{ video.name }}</h3>
      <p v-if="loading" role="status">正在读取分 P…</p>
      <div v-else-if="error" role="alert">
        <p>{{ error }}</p>
        <button type="button" class="btn btn-sm" @click="load">重新加载</button>
      </div>
      <template v-else>
        <p>共 {{ parts.length }} P，选好后回到收藏夹点歌。</p>
        <input v-if="parts.length > 8" v-model="filter" type="search" class="input"
          aria-label="查找分 P" placeholder="输入分 P 编号或标题" />
        <ul aria-label="视频分 P">
          <li v-for="part in visible" :key="part.id">
            <button type="button" :aria-pressed="part.id === selected" @click="emit('choose', video, part)">
              <b>P{{ part.partNumber || 1 }}</b>
              <span>{{ part.partTitle || part.name }}<small v-if="picked.has(part.id)">已加入</small></span>
              <time>{{ part.duration > 0 ? formatTime(part.duration) : '—' }}</time>
            </button>
          </li>
        </ul>
        <p v-if="!visible.length">没有匹配的分 P，试试其他编号或标题。</p>
      </template>
    </template>
  </AppDialog>
</template>

<style scoped>
h3 { font-size: 15px; overflow-wrap: anywhere; }
p { margin: 6px 0 12px; color: var(--ink-soft); font-size: 13px; }
.input { margin-bottom: 10px; font-size: 16px; }
ul { max-height: 46dvh; overflow: auto; overscroll-behavior: contain; }
li + li { margin-top: 4px; }
li button {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 10px;
  min-height: 48px;
  border-radius: 10px;
  text-align: left;
  font-size: 13px;
}
li button:hover { background: var(--paper-2); }
li button[aria-pressed="true"] { background: var(--sage); color: var(--green-2); font-weight: 600; }
li button:focus-visible { outline-offset: -3px; }
b { color: var(--green); font-family: var(--mono); }
span { overflow-wrap: anywhere; }
small { display: block; color: var(--green); }
time { margin-left: auto; color: var(--muted); font: 12px var(--mono); }
</style>
