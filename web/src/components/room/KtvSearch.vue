<script setup lang="ts">
import { computed, ref } from 'vue';
import AppDialog from '@/components/AppDialog.vue';
import BiliPartPicker from './BiliPartPicker.vue';
import { useRoomStore } from '@/stores/room';
import { useRoomsStore } from '@/stores/rooms';
import type { Track } from '@/types';
import { formatTime } from '@/utils/lyric';
import { backingLabel, backingQuery, directLink, isVocal, rankBackings, songTitle } from '@/utils/ktvLyrics';

const props = defineProps<{ mode: 'backing' | 'lyrics'; initial: string; seconds: number; suggestions: Track[] }>();
const emit = defineEmits<{ close: []; choose: [track: Track, query?: string, originals?: Track[]] }>();
const room = useRoomStore();
const sources = (useRoomsStore().config?.sources || []).filter(s =>
  s.id === 'wy' || (s.id === 'bili' && props.mode === 'backing'));
const source = ref(sources.find(s => s.id === 'wy')?.id || sources[0]?.id);
const query = ref(props.initial);
const auto = ref(true);
const page = ref(1);
const size = 20;
const tracks = ref<Track[]>(props.mode === 'lyrics' ? props.suggestions : []);
let originals: Track[] | undefined;
const total = ref(0);
const loading = ref(false);
const message = ref('');
const video = ref<Track | null>(null);
const resolved = computed(() => props.mode === 'backing' && auto.value ? backingQuery(query.value.trim()) : query.value.trim());
function reset() {
  originals = undefined;
  message.value = '';
  tracks.value = [];
  total.value = 0;
}
function choose(track: Track) {
  emit('choose', track, query.value.trim(), originals);
}
function difference(track: Track) {
  const diff = Math.round(Math.abs(track.duration - props.seconds));
  return diff ? '相差 ' + formatTime(diff) : '时长相同';
}
async function search(n = 1) {
  if (!source.value || loading.value || !query.value.trim()) return;
  reset();
  loading.value = true;
  try {
    const result = await room.search(resolved.value, n, size, source.value);
    page.value = n;
    if (props.mode === 'lyrics') {
      tracks.value = [...result.tracks].sort((a, b) => Number(isVocal(b)) - Number(isVocal(a)));
    } else if (auto.value && !directLink.test(resolved.value) && result.tracks.length) {
      // Fetch metadata only. Reuse it when the selected track has the same title.
      const title = songTitle(query.value.trim());
      try {
        originals = (await room.search(title, 1, size, 'wy')).tracks;
      } catch {
        // Still allow Bilibili search when NetEase is unavailable.
      }
      tracks.value = rankBackings(result.tracks, query.value.trim(), originals || []);
    } else {
      tracks.value = result.tracks;
    }
    total.value = result.total;
    if (!tracks.value.length) message.value = '没有找到匹配的结果，换个关键词试试。';
  } catch (e) {
    message.value = e instanceof Error ? e.message : '搜索失败，请稍后再试。';
  } finally { loading.value = false; }
}
</script>

<template>
  <AppDialog open :title="mode === 'backing' ? '搜索伴奏' : '搜索歌词'" @close="emit('close')">
    <p v-if="!sources.length">当前没有可用的音源。</p>
    <template v-else>
      <div class="row" v-if="mode === 'backing'">
        <button v-for="s in sources" :key="s.id" class="btn btn-sm"
          :class="source === s.id ? 'btn-primary' : 'btn-ghost'" :aria-pressed="source === s.id"
          :disabled="loading" @click="source = s.id; reset()">{{ s.label }}</button>
      </div>
      <p v-else>伴奏时长 {{ formatTime(seconds) }}，请核对歌手和版本。也可以在网易云搜索原唱。</p>
      <form class="row" @submit.prevent="search()">
        <input v-model="query" class="input" type="search" aria-label="搜索关键词" :disabled="loading"
          :placeholder="source === 'bili' ? '歌名、歌手或 BV 号' : '歌名或歌手'" maxlength="120" @input="reset" />
        <button class="btn btn-primary" :disabled="loading || !query.trim()">{{ loading ? '搜索中' : '搜索' }}</button>
      </form>
      <label v-if="mode === 'backing'"><input type="checkbox" v-model="auto" :disabled="loading" @change="reset" /> 自动补充「伴奏」并优先显示匹配版本</label>
      <p v-if="message" role="status">{{ message }}</p>
      <ul>
        <li v-for="t in tracks" :key="t.id" class="row">
          <div><b>{{ t.name }}</b><small>{{ t.artist }} · {{ formatTime(t.duration) }}</small>
            <small v-if="mode === 'lyrics' && t.duration" :class="{ close: Math.abs(t.duration - seconds) <= 5 }">{{ difference(t) }}</small>
            <small v-else-if="mode === 'backing'" :class="{ close: backingLabel(t) === '伴奏' }">{{ backingLabel(t) }}</small>
          </div>
          <button v-if="t.source === 'bili' && !t.partNumber" class="btn btn-ghost btn-sm" @click="video = t">选分 P</button>
          <button class="btn btn-ghost btn-sm" @click="choose(t)">选用</button>
        </li>
      </ul>
      <div class="row pager" v-if="total > size || page > 1">
        <button :disabled="page === 1" @click="search(page - 1)">上一页</button>
        第 {{ page }} 页
        <button :disabled="page * size >= total" @click="search(page + 1)">下一页</button>
      </div>
    </template>
  </AppDialog>
  <BiliPartPicker v-if="video" :video="video" :picked="new Set<string>()" @close="video = null"
    @choose="(_,part) => choose(part)" />
</template>

<style scoped>
.row {display:flex; align-items:center; gap:8px; margin-bottom:12px}
form .input, li div {flex:1; min-width:0}
li.row {padding:12px 0; border-bottom:1px solid var(--line); margin:0}
b,small {display:block; overflow-wrap:anywhere}
b {font-size:14px}
.close {color:var(--green);font-weight:600}
p,small,label,.pager {font-size:13px; color:var(--muted)}
label input {accent-color:var(--green)}
p {margin:10px 0; overflow-wrap:anywhere}
.pager {justify-content:space-between; margin:14px 0 0}
.pager button {color:var(--green); padding:7px}
</style>
