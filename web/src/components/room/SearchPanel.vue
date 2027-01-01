<script setup lang="ts">
import { computed, nextTick, ref } from 'vue';
import Icon from '@/components/Icon.vue';
import BiliPartPicker from './BiliPartPicker.vue';
import { useRoomStore } from '@/stores/room';
import { useRoomsStore } from '@/stores/rooms';
import { useUiStore } from '@/stores/ui';
import { formatTime } from '@/utils/lyric';
import type { Playlist, Track, MusicUser } from '@/types';

const room = useRoomStore();
const rooms = useRoomsStore();
const ui = useUiStore();

type Tab = 'search' | 'playlist' | 'radio';
const tab = ref<Tab>('search');

/* ——— 搜索点歌 ——— */
const availableSources = computed(() => rooms.config?.sources || []);
const selectedSource = ref('');
const activeSource = computed(() => {
  if (selectedSource.value && availableSources.value.some((s) => s.id === selectedSource.value)) {
    return selectedSource.value;
  }
  return availableSources.value[0]?.id || '';
});
const isBiliSource = computed(() => activeSource.value === 'bili');

const keyword = ref('');
const searching = ref(false);
const results = ref<Track[]>([]);
const total = ref(0);
const page = ref(1);
const pageSize = 8;
const searched = ref(false);
const pending = ref(new Set<string>());

function selectSource(id: string) {
  if (activeSource.value === id || sourceBusy.value) return;
  selectedSource.value = id;
  results.value = [];
  total.value = 0;
  page.value = 1;
  searched.value = false;
  const unsupported = (id === 'bili' && plMode.value === 'search') || (id === 'kg' && plMode.value === 'user');
  changeMode(unsupported ? 'id' : plMode.value);
  picked.value.clear();
}

async function doSearch(reset = true) {
  if (searching.value) return;
  const q = keyword.value.trim();
  if (!q) return ui.warn(isBiliSource.value ? '先输入 B 站搜索词或 BV 号' : '先输入歌名或歌手');
  if (reset) page.value = 1;
  searching.value = true;
  try {
    const res = await room.search(q, page.value, pageSize, activeSource.value || undefined);
    results.value = res.tracks;
    total.value = res.total;
    searched.value = true;
  } catch (e) {
    ui.error(e instanceof Error ? e.message : '搜索失败');
  } finally {
    searching.value = false;
  }
}

function turnPage(delta: number) {
  const max = Math.max(1, Math.ceil(total.value / pageSize));
  const next = Math.min(max, Math.max(1, page.value + delta));
  if (next === page.value) return;
  page.value = next;
  void doSearch(false);
}

async function pick(track: Track) {
  if (pending.value.has(track.id)) return;
  pending.value.add(track.id);
  try {
    await room.pick({
      id: track.id,
      source: track.source,
      name: track.name,
      artist: track.artist,
      artists: track.artists,
      albumId: track.albumId,
      album: track.album,
      cover: track.cover,
      duration: track.duration,
      fee: track.fee,
    });
    ui.ok(`点歌成功：${track.name}`);
  } catch (e) {
    ui.error(e instanceof Error ? e.message : '点歌失败');
  } finally {
    pending.value.delete(track.id);
  }
}

/* ——— 导入歌单 ——— */
const plKeyword = ref('');
const playlistInput = ref<HTMLInputElement>();
async function showFavorites() {
  tab.value = 'playlist';
  await nextTick();
  playlistInput.value?.focus();
}
const plMode = ref<'search' | 'id' | 'user'>(isBiliSource.value ? 'id' : 'search');
const plLoading = ref(false);
const plError = ref('');
const users = ref<MusicUser[]>([]);
const userPage = ref(1);
const userTotal = ref(0);
const selectedUser = ref<MusicUser | null>(null);
const biliUserMode = computed(() => isBiliSource.value && plMode.value === 'user');
async function openUser(u: MusicUser) {
  if (playlistBusy.value) return;
  plError.value = '';
  plLoading.value = true;
  selectedUser.value = u;
  plList.value = [];
  try {
    plList.value = await room.userPlaylists(u.id, activeSource.value);
    plPage.value = 1;
  } catch (e) {
    plError.value = e instanceof Error ? e.message : '用户歌单加载失败';
  } finally {
    plLoading.value = false;
  }
}
function changeMode(mode: 'search' | 'id' | 'user') {
  if (playlistBusy.value) return;
  selectedParts.value.clear();
  plMode.value = mode;
  plError.value = '';
  users.value = [];
  plList.value = [];
  current.value = null;
  selectedUser.value = null;
  plSearched.value = false;
  userPage.value = 1;
  userTotal.value = 0;
  plSearchPage.value = plPage.value = trackPage.value = 1;
  plSearchTotal.value = 0;
  trackJump.value = plJump.value = '';
  currentTracks.value = [];
}
function switchImportMode(mode: 'user' | 'id') {
  if (isBiliSource.value && mode !== plMode.value) plKeyword.value = '';
  changeMode(mode);
  playlistInput.value?.focus();
}
async function userTurn(delta: number) {
  userPage.value += delta;
  await searchPlaylists(false);
}
const plList = ref<Playlist[]>([]);
// 歌单列表分页：用户歌单可能有上百个，一次只渲染 10 个
const PL_PAGE = 30;
const plPage = ref(1);
const plPages = computed(() => Math.max(1, Math.ceil(plList.value.length / PL_PAGE)));
const plPaged = computed(() =>
  plList.value.slice((plPage.value - 1) * PL_PAGE, plPage.value * PL_PAGE),
);
function plTurn(delta: number) {
  plPage.value = Math.min(plPages.value, Math.max(1, plPage.value + delta));
}
// 页码输入框：回车或点「跳转」直达该页
const plJump = ref('');
async function plSearchTurn(delta: number) {
  const next = Math.min(plSearchPages.value, Math.max(1, plSearchPage.value + delta));
  if (next === plSearchPage.value) return;
  plSearchPage.value = next;
  await searchPlaylists(false);
}
function plGoto() {
  const n = Math.floor(Number(plJump.value));
  if (!Number.isFinite(n) || n < 1) {
    plJump.value = '';
    return;
  }
  plPage.value = Math.min(plPages.value, n);
  plJump.value = '';
}
const plSearched = ref(false);
const current = ref<Playlist | null>(null);
const currentTracks = ref<Track[]>([]);
const partVideo = ref<Track | null>(null);
const selectedParts = ref(new Map<string, Track>());
function selectedTrack(video: Track) {
  return selectedParts.value.get(video.id) ?? video;
}
function choosePart(video: Track, part: Track) {
  selectedParts.value.set(video.id, part);
  partVideo.value = null;
}
// 保留收藏夹原始 BV 号作为行标识，点歌、预检和批量加入使用选中的分 P。
const queueTracks = computed(() => currentTracks.value.map(selectedTrack));
// 歌单曲目分页：1398 首的东方歌单也能翻完
const TRACK_PAGE = 50;     // 歌单曲目每页 50 首
const trackPage = ref(1);
// 关键词搜歌单走服务端分页
const plSearchPage = ref(1);
const plSearchTotal = ref(0);
const plSearchPages = computed(() => Math.max(1, Math.ceil(plSearchTotal.value / PL_PAGE)));
// 收藏夹按 B 站原始条目分页，过滤失效视频后不能用本页视频数计算总页数。
const remotePage = computed(() => !!current.value?.pageSize);
const trackPages = computed(() => {
  const pl = current.value;
  return Math.max(1, Math.ceil(pl?.pageSize ? pl.count / pl.pageSize : currentTracks.value.length / TRACK_PAGE));
});
const trackPaged = computed(() => {
  const videos = remotePage.value ? currentTracks.value
    : currentTracks.value.slice((trackPage.value - 1) * TRACK_PAGE, trackPage.value * TRACK_PAGE);
  return videos.map(video => ({ video, t: selectedTrack(video) }));
});
async function trackTurn(delta: number) {
  const page = Math.min(trackPages.value, Math.max(1, trackPage.value + delta));
  if (sourceBusy.value || page === trackPage.value) return;
  if (current.value?.pageSize) {
    plError.value = '';
    loadingTracks.value = true;
    try {
      const result = await room.getPlaylist(current.value.id, activeSource.value, page);
      current.value = result.playlist;
      currentTracks.value = result.tracks;
    } catch (e) {
      plError.value = e instanceof Error ? e.message : '收藏夹翻页失败，请重试';
      return;
    } finally {
      loadingTracks.value = false;
    }
  }
  trackPage.value = page;
}
const trackJump = ref('');
function trackGoto() {
  const n = Math.floor(Number(trackJump.value));
  if (!Number.isFinite(n) || n < 1) { trackJump.value = ''; return; }
  void trackTurn(n - trackPage.value);
  trackJump.value = '';
}
const loadingTracks = ref(false);
const picked = ref<Set<string>>(new Set());
// 预检失败的条目不占用下一批名额，也不应显示为「已加入」。
const unavailable = ref(new Set<string>());
const batchCandidates = computed(() =>
  queueTracks.value.filter(t => !picked.value.has(t.id) && !unavailable.value.has(t.id)),
);
const batchPicking = ref(false);
const playlistBusy = computed(() => plLoading.value || loadingTracks.value || batchPicking.value);
const sourceBusy = computed(() => searching.value || playlistBusy.value || pending.value.size > 0);

// 显式链接按域名识别音源，数字 ID 和关键词沿用手选音源。
function playlistSource(text: string) {
  if (/^ml\d+$/i.test(text.trim())) return 'bili';
  if (text.trim().startsWith('gcid_') || text.trim().startsWith('collection_')) return 'kg';
  const match = text.match(/https?:\/\/[^\s<>，。！、【】“”《》]+/i);
  if (!match) return '';
  try {
    const { hostname } = new URL(match[0]);
    if (hostname === '163cn.tv' || /(^|\.)music\.163\.com$/.test(hostname)) return 'wy';
    if (/(^|\.)kugou\.com$/.test(hostname)) return 'kg';
    if (hostname === 'b23.tv' || /(^|\.)bilibili\.com$/.test(hostname)) return 'bili';
  } catch { /* 还在输入链接 */ }
  return '';
}

function detectPlaylist(text: string) {
  plError.value = '';
  // 昵称也可能恰好是 ml 加数字，只有明确的分享链接才自动切换昵称模式。
  if (biliUserMode.value && !text.includes('://')) return true;
  const id = playlistSource(text);
  if (!id) return true;
  if (!availableSources.value.some(s => s.id === id)) {
    plError.value = '当前未启用这个平台，请换用其他平台的歌单。';
    return false;
  }
  if (activeSource.value !== id) selectSource(id);
  if (plMode.value !== 'id') changeMode('id');
  return true;
}

/** 付费标记文案：1 会员曲，4 付费专辑，8 低音质可播。 */
/** 当前歌单里付费专辑（fee=4）的曲目数。 */
const paidCount = computed(() => currentTracks.value.filter((t) => t.fee === 4).length);

function feeLabel(fee: number): string {
  // 只区分三态：付费专辑（4）/ 会员曲（1、8）/ 免费（0 不显示）
  return fee === 4 ? '付费' : 'VIP';
}

async function searchPlaylists(reset = true) {
  if (sourceBusy.value) return;
  const q = plKeyword.value.trim();
  if (!q) {
    plError.value = plMode.value === 'user' ? '请先输入用户昵称。' :
      isBiliSource.value ? '请先输入收藏夹链接、收藏夹 ID 或视频 BV 号。' : '请先输入歌单关键词、ID 或链接。';
    return;
  }
  if (!detectPlaylist(q)) return;
  if (reset) userPage.value = plSearchPage.value = 1;
  trackPage.value = 1;
  trackJump.value = '';
  users.value = [];
  plList.value = [];
  selectedUser.value = null;
  plSearched.value = false;
  plLoading.value = true;
  current.value = null;
  currentTracks.value = [];
  selectedParts.value.clear();
  unavailable.value.clear();
  try {
    if (plMode.value === 'user') {
      const res = await room.searchUsers(q, userPage.value, activeSource.value);
      users.value = res.users;
      userTotal.value = res.total;
      plSearched.value = true;
    } else if (plMode.value === 'id' || isBiliSource.value) {
      const one = await room.getPlaylist(q, activeSource.value);
      current.value = one.playlist;
      currentTracks.value = one.tracks;
    } else {
      const res = await room.searchPlaylists(q, plSearchPage.value, PL_PAGE, activeSource.value);
      plList.value = res.playlists;
      plSearchTotal.value = res.total || res.playlists.length;
      plPage.value = 1;
      plSearched.value = true;
    }
  } catch (e) {
    plError.value = e instanceof Error ? e.message : '歌单加载失败';
  } finally {
    plLoading.value = false;
  }
}

async function openPlaylist(p: Playlist) {
  if (playlistBusy.value) return;
  plError.value = '';
  current.value = p;
  currentTracks.value = [];
  unavailable.value.clear();
  loadingTracks.value = true;
  try {
    const one = await room.getPlaylist(p.id, activeSource.value);
    current.value = one.playlist;
    currentTracks.value = one.tracks;
    trackPage.value = 1;
  } catch (e) {
    current.value = null;
    plError.value = e instanceof Error ? e.message : '歌单曲目加载失败';
  } finally {
    loadingTracks.value = false;
  }
}

async function pickAll() {
  if (batchPicking.value) return;
  const candidates = batchCandidates.value;
  // 付费专辑（fee=4）即使登录也放不出来，批量导入时直接跳过
  const paidSkipped = candidates.filter((t) => t.fee === 4).length;
  const rest = candidates.filter((t) => t.fee !== 4).slice(0, 20);
  if (!rest.length) return ui.warn('没有可以加入的曲目（付费专辑已跳过）');
  batchPicking.value = true;
  let count = 0;
  let unplayable = 0;
  try {
    for (const t of rest) {
      // 先预检：拿不到播放地址的直接跳过，避免往队列里塞放不了的歌
      const check = await room.checkTrack(t.id, t.source || activeSource.value);
      if (!check.ok) {
        unplayable++;
        unavailable.value.add(t.id);
        continue;
      }
      await room.pick(t);
      picked.value.add(t.id);
      count++;
    }
    const skipped: string[] = [];
    if (paidSkipped > 0) skipped.push(`${paidSkipped} 首付费专辑`);
    if (unplayable > 0) skipped.push(`${unplayable} 首无法播放`);
    ui.ok(skipped.length ? `已加入 ${count} 首，跳过 ${skipped.join('、')}` : `已加入 ${count} 首`);
  } catch (e) {
    ui.error(`已加入 ${count} 首；${e instanceof Error ? e.message : '点歌失败'}`);
  } finally {
    batchPicking.value = false;
  }
}
async function pickOne(t: Track) {
  if (picked.value.has(t.id) || pending.value.has(t.id)) return;
  pending.value.add(t.id);
  try {
    await room.pick(t);
    picked.value.add(t.id);
    ui.ok(`点歌成功：${t.name}`);
  } catch (e) {
    ui.error(e instanceof Error ? e.message : '点歌失败');
  } finally {
    pending.value.delete(t.id);
  }
}

/* ——— 东方电台 ——— */
const presets = computed(() => {
  const list = rooms.config?.radioPresets || [];
  return list.length ? list : [{ id: 'touhou', label: '东方电台', playlists: [] }];
});

function loadRadio(id: string) {
  room.radioLoad(id);
  ui.ok('已请求装载电台歌单，稍等队列刷新');
}
</script>

<template>
  <section class="search card" aria-label="点歌与歌单">
    <div class="tabs" aria-label="点歌方式">
      <button :class="{ on: tab === 'search' }" type="button" @click="tab = 'search'">
        搜索点歌
      </button>
      <button :class="{ on: tab === 'playlist' }" type="button" @click="tab = 'playlist'">
        导入歌单
      </button>
      <button :class="{ on: tab === 'radio' }" type="button" @click="tab = 'radio'">
        东方电台
      </button>
    </div>

    <div
      v-if="tab !== 'radio' && availableSources.length > 1"
      class="mode-switch source-switch"
      role="group"
      aria-label="选择音乐源"
    >
      <button
        v-for="s in availableSources"
        :key="s.id"
        type="button"
        :class="{ on: activeSource === s.id }"
        :aria-pressed="activeSource === s.id"
        :disabled="sourceBusy"
        @click="selectSource(s.id)"
      >
        {{ s.label }}
      </button>
    </div>

    <!-- 搜索点歌 -->
    <div v-show="tab === 'search'" class="pane">
      <div class="row">
        <input
          v-model="keyword"
          class="input night"
          :placeholder="
            isBiliSource
              ? '搜索 B站视频 / 歌曲，或直接粘贴 BV 号 / 链接'
              : '歌名 / 歌手 / 专辑'
          "
          @keydown.enter="doSearch()"
        />
        <button
          class="go"
          type="button"
          aria-label="搜索音乐"
          :disabled="searching"
          @click="doSearch()"
        >
          <Icon name="search" :size="17" />
        </button>
      </div>
      <p v-if="isBiliSource" class="source-note">
        仅抽取 B 站纯音频流播放，支持关键词、BV 号或带分 P 的视频链接。
        <button class="fav-link" type="button" @click="showFavorites">导入收藏夹</button>
      </p>

      <div v-if="searching" class="state">正在搜索…</div>
      <div v-else-if="searched && !results.length" class="state">没有找到，换个关键词试试。</div>

      <ul v-else-if="results.length" class="tracks">
        <li v-for="t in results" :key="t.source + ':' + t.id" class="track">
          <div class="t-main">
            <span class="t-name">{{ t.name }}</span>
            <span class="t-sub"
              >{{ t.artist
              }}<template v-if="t.album && t.source !== 'bili'"> · 《{{ t.album }}》</template
              ><template v-if="t.duration > 0"> · {{ formatTime(t.duration) }}</template></span
            >
          </div>
          <span v-if="t.source === 'bili'" class="tag bili-tag tiny">B站音频</span>
          <span v-if="t.fee > 0" class="tag tiny" :class="t.fee === 4 ? 'pay' : 'gold'">{{
            feeLabel(t.fee)
          }}</span>
          <button class="add" type="button" :disabled="pending.has(t.id)" @click="pick(t)">
            点歌
          </button>
        </li>
      </ul>

      <div v-if="total > pageSize" class="pager">
        <button type="button" :disabled="page <= 1" @click="turnPage(-1)">上一页</button>
        <span>{{ page }} / {{ Math.ceil(total / pageSize) }}</span>
        <button type="button" :disabled="page >= Math.ceil(total / pageSize)" @click="turnPage(1)">
          下一页
        </button>
      </div>
    </div>

    <!-- 导入歌单 -->
    <div v-show="tab === 'playlist'" class="pane">
      <div class="mode-switch">
        <button
          v-if="!isBiliSource"
          :class="{ on: plMode === 'search' }"
          @click="changeMode('search')"
          :disabled="playlistBusy"
        >
          搜歌单
        </button>
        <button
          v-if="activeSource !== 'kg'"
          :class="{ on: plMode === 'user' }"
          :aria-pressed="plMode === 'user'"
          @click="switchImportMode('user')"
          :disabled="playlistBusy"
        >
          搜用户昵称
        </button>
        <button :class="{ on: plMode === 'id' }" :aria-pressed="plMode === 'id'" @click="switchImportMode('id')" :disabled="playlistBusy">
          按 ID / 链接
        </button>
      </div>
      <div class="row">
        <input
          ref="playlistInput"
          v-model="plKeyword"
          :disabled="sourceBusy"
          @input="detectPlaylist(($event.target as HTMLInputElement).value)"
          class="input night"
          :placeholder="
            plMode === 'user' ? (isBiliSource ? 'B 站用户昵称' : '网易云用户昵称')
              : isBiliSource ? '收藏夹链接、收藏夹 ID 或 BV 号'
              : plMode === 'search'
                ? '歌单关键词，例如：东方原曲'
                : '歌单 ID 或 分享链接'
          "
          @keydown.enter="searchPlaylists()"
        />
        <button
          class="go"
          type="button"
          :aria-label="biliUserMode ? '搜索用户' : '搜索歌单'"
          :disabled="sourceBusy"
          @click="searchPlaylists()"
        >
          <Icon name="search" :size="17" />
        </button>
      </div>

      <p v-if="biliUserMode && !current && !selectedUser" class="source-note">
        核对头像和 UID，选择用户查看公开收藏夹。
      </p>
      <p v-else-if="isBiliSource && !current && !selectedUser" class="source-note">
        打开 B 站公开收藏夹，复制分享链接粘贴到这里。也可输入 ml 号或收藏夹 ID（网址里的 fid）。
      </p>
      <p v-if="plError" class="playlist-error" role="alert">{{ plError }}</p>
      <p v-else-if="plLoading" class="state">
        {{ plMode === 'user' && !selectedUser ? '正在搜索用户…' : isBiliSource ? '正在读取收藏夹…' : '正在打开歌单…' }}
      </p>

      <template v-if="plMode === 'user' && !current && !plLoading">
        <template v-if="!selectedUser">
          <ul class="playlists">
            <li v-for="u in users" :key="u.id">
              <button type="button" class="pl" @click="openUser(u)">
                <img v-if="u.avatar" :src="u.avatar" referrerpolicy="no-referrer" loading="lazy" alt="" />
                <span class="pl-main">
                  <b class="pl-name">{{ u.nick }}</b>
                  <small class="pl-sub">{{ isBiliSource ? 'UID ' : '用户 ID：' }}{{ u.id }}</small>
                </span>
                <Icon name="arrow" :size="15" />
              </button>
            </li>
          </ul>
          <div v-if="userTotal > 10" class="pager">
            <button :disabled="userPage <= 1" @click="userTurn(-1)">上一页</button
            ><span>{{ userPage }}</span
            ><button :disabled="userPage * 10 >= userTotal" @click="userTurn(1)">下一页</button>
          </div>
        </template>
        <p v-else class="tip">
          <button
            @click="
              selectedUser = null;
              plList = [];
              plError = '';
            "
          >
            ← 返回用户
          </button>
          · {{ selectedUser.nick }} 的公开{{ isBiliSource ? '收藏夹' : '歌单' }}
        </p>
      </template>
      <p
        v-if="
          !plLoading &&
          !plError &&
          !current &&
          plSearched &&
          !plList.length &&
          (plMode !== 'user' || selectedUser || !users.length)
        "
        class="state"
      >
        {{ biliUserMode ? (selectedUser ? '该用户暂无公开收藏夹。' : '没有找到用户，请检查昵称后重试。') : '没有找到公开结果，换个关键词试试。' }}
      </p>
      <!-- 歌单列表 -->
      <ul v-if="!current && plList.length" class="playlists">
        <li v-for="p in plPaged" :key="p.id">
          <button type="button" class="pl" :disabled="sourceBusy" @click="openPlaylist(p)">
            <img v-if="p.cover" :src="p.cover" alt="" loading="lazy" />
            <span class="pl-main">
              <span class="pl-name">{{ p.name }}</span>
              <span v-if="isBiliSource" class="pl-sub">{{ p.count }} 条收藏</span>
              <span v-else class="pl-sub">{{ p.creator }} · {{ p.count }} 首</span>
            </span>
            <Icon name="arrow" :size="15" />
          </button>
        </li>
      </ul>

      <!-- 歌单曲目 -->
      <template v-if="current">
        <div class="pl-head">
          <button class="back" type="button" :disabled="sourceBusy" @click="current = null; plError = ''">← 返回</button>
          <div class="pl-title">
            <b>{{ current.name }}</b>
            <small v-if="remotePage">{{ current.creator }} · 共 {{ current.count }} 条收藏</small>
            <small v-else>{{ current.creator }} · 共 {{ current.count }} 首，显示 {{ currentTracks.length }} 首</small>
          </div>
          <button
            class="add-all"
            type="button"
            :disabled="sourceBusy || !batchCandidates.length"
            @click="pickAll"
          >
            {{ batchPicking ? '正在加入…' : remotePage ? '本页加入队列' : '前 20 首加入队列' }}
          </button>
        </div>
        <template v-if="remotePage">
          <p class="source-note">
            每页最多 {{ current.pageSize }} 条。多 P 视频可点「选分 P」，未选时播放 P1。
            <span v-if="current.skipped">本页已跳过 {{ current.skipped }} 条失效、重复或非视频收藏。</span>
          </p>
          <nav v-if="trackPages > 1" class="fav-pages" aria-label="收藏夹翻页">
            <button type="button" :disabled="sourceBusy || trackPage <= 1" @click="trackTurn(-1)">上一页</button>
            <span>{{ trackPage }} / {{ trackPages }}</span>
            <button type="button" :disabled="sourceBusy || trackPage >= trackPages" @click="trackTurn(1)">下一页</button>
            <input v-model="trackJump" type="number" min="1" :max="trackPages" placeholder="页码"
              aria-label="收藏夹页码" :disabled="sourceBusy" @keydown.enter.prevent="trackGoto()" />
            <button type="button" :disabled="sourceBusy" @click="trackGoto()">跳转</button>
          </nav>
        </template>
        <p v-if="loadingTracks" class="state">正在取曲目…</p>
        <p v-else-if="remotePage && !currentTracks.length" class="state">本页没有可点的视频。</p>
        <ul v-else class="tracks">
          <li v-for="{ video, t } in trackPaged" :key="video.id" class="track">
            <div class="t-main">
              <span class="t-name" :title="video.name">{{ video.name }}</span>
              <span v-if="video.partCount" class="t-sub part-info" :title="t.partTitle">
                P{{ t.partNumber || 1 }} / {{ video.partCount }}
                <template v-if="t.partTitle"> · {{ t.partTitle }}</template>
                <template v-if="t.duration > 0"> · {{ formatTime(t.duration) }}</template>
              </span>
              <span v-else class="t-sub">{{ t.artist }}</span>
            </div>
            <button v-if="video.partCount" type="button" class="choose-part" aria-haspopup="dialog"
              :disabled="sourceBusy" @click="partVideo = video">选分 P</button>
            <span v-if="t.fee > 0" class="tag tiny" :class="t.fee === 4 ? 'pay' : 'gold'">{{
              feeLabel(t.fee)
            }}</span>
            <button
              class="add"
              type="button"
              :disabled="picked.has(t.id) || pending.has(t.id) || batchPicking"
              @click="pickOne(t)"
            >
              {{ picked.has(t.id) ? '已加入' : unavailable.has(t.id) ? '重试' : '点歌' }}
            </button>
          </li>
        </ul>
        <BiliPartPicker v-if="remotePage && isBiliSource" :video="partVideo"
          :selected="partVideo ? selectedTrack(partVideo).id : undefined" :picked="picked"
          @choose="choosePart" @close="partVideo = null" />
        <ul v-if="!remotePage && trackPages > 1" class="pager pl-pager">
          <li>
            <button type="button" :disabled="trackPage <= 1" @click="trackTurn(-1)">上一页</button>
            <span
              >{{ trackPage }} / {{ trackPages }}（共 {{ currentTracks.length }} 首<template
                v-if="paidCount > 0"
                >，其中付费 {{ paidCount }} 首</template
              >）</span
            >
            <button type="button" :disabled="trackPage >= trackPages" @click="trackTurn(1)">下一页</button>            <input
              v-model="trackJump"
              class="pl-jump"
              type="number"
              min="1"
              :max="trackPages"
              placeholder="页码"
              @keydown.enter.prevent="trackGoto()"
            />
            <button type="button" @click="trackGoto()">跳转</button>

          </li>
        </ul>
      </template>

      <ul v-if="!current && plList.length > PL_PAGE" class="pager pl-pager">
        <li>
          <button type="button" :disabled="plPage <= 1" @click="plTurn(-1)">上一页</button>
          <span>{{ plPage }} / {{ plPages }}（共 {{ plList.length }} 个{{ isBiliSource ? '收藏夹' : '歌单' }}）</span>
          <button type="button" :disabled="plPage >= plPages" @click="plTurn(1)">下一页</button>
          <input
            v-model="plJump"
            class="pl-jump"
            type="number"
            min="1"
            :max="plPages"
            placeholder="页码"
            @keydown.enter.prevent="plGoto()"
          />
          <button type="button" @click="plGoto()">跳转</button>
        </li>
      </ul>
      <ul v-if="!current && plMode !== 'user' && plList.length && plSearchPages > 1" class="pager pl-pager">
        <li>
          <button type="button" :disabled="plSearchPage <= 1" @click="plSearchTurn(-1)">上一页</button>
          <span>{{ plSearchPage }} / {{ plSearchPages }}（共约 {{ plSearchTotal }} 个歌单）</span>
          <button type="button" :disabled="plSearchPage >= plSearchPages" @click="plSearchTurn(1)">下一页</button>
        </li>
      </ul>
      <p v-if="!isBiliSource && !plError && !plLoading && !current && !plList.length && !plSearched" class="state">
        也可以切到「东方电台」，一键把整套东方歌单装进房间。
      </p>
    </div>

    <!-- 东方电台 -->
    <div v-show="tab === 'radio'" class="pane">
      <p class="radio-desc">
        选中一套预设，房间会把它装进默认歌单，队列不足时自动补歌——没人看着也一直放着。
      </p>
      <ul class="presets">
        <li v-for="p in presets" :key="p.id" class="preset">
          <div>
            <b>{{ p.label }}</b>
            <small>{{ p.playlists.length ? `${p.playlists.length} 份歌单` : '内置曲库' }}</small>
          </div>
          <button class="add" type="button" @click="loadRadio(p.id)">装载</button>
        </li>
      </ul>
      <p class="tip">提示：只有管理员 / 房主可以切换电台来源；普通听众直接点歌就好。</p>
    </div>
  </section>
</template>

<style scoped>
.search {
  color: var(--ink);
}
.tabs {
  display: flex;
  gap: 22px;
  border-bottom: 1px solid var(--line);
  margin-bottom: 20px;
}
.tabs button {
  padding: 0 0 12px;
  font-size: 13px;
  color: var(--muted);
  position: relative;
}
.tabs button.on {
  color: var(--green);
  font-weight: 600;
}
.tabs button.on:after {
  content: '';
  height: 3px;
  background: var(--green);
  position: absolute;
  bottom: -1px;
  left: 0;
  right: 0;
  border-radius: 3px;
}
.row {
  display: flex;
  gap: 8px;
}
.go {
  width: 44px;
  flex: none;
  display: grid;
  place-items: center;
  background: var(--green);
  color: #fff;
  border-radius: 10px;
}
.state {
  padding: 35px 6px;
  font-size: 12px;
  color: var(--muted);
}
.tracks {
  margin-top: 17px;
}
.track {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 14px 0;
  border-bottom: 1px solid var(--line);
}
.t-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.t-name {
  font-size: 13px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.t-sub {
  font-size: 11px;
  color: var(--muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.add,
.add-all {
  padding: 5px 11px;
  background: var(--sage);
  color: var(--green);
  border-radius: 7px;
  font-size: 11px;
  flex: none;
}
.add:hover,
.add-all:hover {
  background: var(--sage-2);
}
.choose-part {
  flex: none;
  padding: 7px 9px;
  border: 1px solid var(--line-strong);
  border-radius: 8px;
  font-size: 12px;
  color: var(--green-2);
}
.choose-part:hover { background: var(--paper-2); }
.part-info { color: var(--green); }
.tiny {
  font-size: 9px;
  min-height: 18px;
  padding: 1px 5px;
}
.source-note {
  margin-top: 8px;
  font-size: 11px;
  color: var(--muted);
}
.fav-link, .fav-pages button {
  color: var(--green-2);
  font-weight: 600;
  padding: 6px 4px;
}
.fav-pages {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 12px;
  font-size: 12px;
  color: var(--ink-soft);
}
.fav-pages input {
  margin-left: auto;
  width: 54px;
  padding: 6px;
  border: 1px solid var(--line-strong);
  border-radius: 7px;
}
.bili-tag {
  background: #e9f2fb;
  color: #2f6c9e;
}
.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 18px;
  font-size: 11px;
  color: var(--muted);
}
.pager button {
  padding: 5px;
}
.mode-switch {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 13px;
}
.mode-switch button {
  font-size: 11px;
  color: var(--muted);
  padding: 4px 10px;
  border-radius: 6px;
}
.mode-switch .on {
  background: var(--paper-2);
  color: var(--green);
}
.source-switch {
  padding-bottom: 12px;
  border-bottom: 1px solid var(--line);
}
.source-switch button { font-size: 13px; padding: 7px 12px; }
.source-switch .on { background: var(--green); color: white; }
.playlist-error {
  margin-top: 10px;
  color: #a44038;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.playlists {
  margin-top: 20px;
}
.pl {
  width: 100%;
  text-align: left;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 0;
  border-bottom: 1px solid var(--line);
  cursor: pointer;
}
.pl img {
  width: 48px;
  height: 48px;
  border-radius: 8px;
  object-fit: cover;
}
.pl-main {
  flex: 1;
  min-width: 0;
}
.pl-name,
.pl-sub {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.pl-name {
  font-size: 13px;
}
.pl-sub {
  font-size: 11px;
  color: var(--muted);
  margin-top: 4px;
}
.pl-head {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
  margin-top: 20px;
}
.back {
  font-size: 11px;
  color: var(--green);
}
.pl-title {
  min-width: 0;
  flex: 1;
}
.pl-title b {
  display: block;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.pl-title small {
  font-size: 10px;
  color: var(--muted);
}
.radio-desc {
  font-size: 12px;
  color: var(--ink-soft);
  line-height: 1.9;
}
.presets {
  margin-top: 20px;
}
.preset {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 14px;
  background: var(--paper-2);
  border-radius: 10px;
  margin-bottom: 10px;
}
.preset b {
  display: block;
  font-size: 13px;
}
.preset small {
  font-size: 10px;
  color: var(--muted);
}
.tip {
  font-size: 11px;
  color: var(--muted);
  margin-top: 15px;
}
@media (max-width: 500px) {
  .tabs {
    gap: 18px;
  }
  .tabs button {
    font-size: 12px;
  }
  .track {
    gap: 7px;
  }
  .t-name {
    font-size: 12px;
  }
  .pl-head {
    gap: 10px;
  }
  .add-all {
    margin-left: auto;
  }
}
</style>
