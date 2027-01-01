<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { Room, RoomEvent, Track } from 'livekit-client';
import Icon from '@/components/Icon.vue';
import { useRoomStore } from '@/stores/room';
import { useUiStore } from '@/stores/ui';
import { activeLyricIndex, formatTime, parseLrc } from '@/utils/lyric';
import { KtvMix } from './ktvMix';
import KtvSearch from './KtvSearch.vue';
import type { Track as Song } from '@/types';
import { streamFallbackUrl } from '@/utils/media';
import { lyricCandidates, lyricQuery, sameArtist, songTitle, timedLyrics } from '@/utils/ktvLyrics';

const room = useRoomStore();
const ui = useUiStore();
const stage = computed(() => room.ktv);
const line = computed(() => stage.value.line || []);
const slot = computed(() => line.value.findIndex(x => x.id === room.self?.session));
const mine = computed(() => slot.value === 0);
const live = computed(() => !!stage.value.live);
const singing = computed(() => mine.value && live.value);
const working = ref(false);
const error = ref('');
const mic = ref(95), music = ref(55), reverb = ref(12);
const muted = ref(false), monitor = ref(false);
const backing = ref(''), duration = ref(0), lyrics = ref(''), lyricName = ref('');
const remote = ref<HTMLAudioElement>();
const volume = ref(70);
const status = ref('');
const blocked = ref(false);
const now = ref(Date.now());
const elapsed = ref(0);
const paused = ref(false);
const level = ref(0);
const readyIn = ref(0);
const left = computed(() => Math.max(0, ((stage.value.deadline || 0) - now.value - room.clockOffset) / 1000));
const title = computed(() => stage.value.title || '清唱');
const lines = computed(() => parseLrc(stage.value.lyrics));
const shift = ref(0);
const at = computed(() => activeLyricIndex(lines.value, elapsed.value +
  (singing.value ? shift.value : stage.value.lyricShift || 0) / 1000));
const searching = ref<'backing' | 'lyrics'>();
const matching = ref(false);
const lyricHint = ref('');
const seed = ref('');
const suggestions = ref<Song[]>([]);
let lyricRequest = 0;
let releaseProbe: (() => void) | undefined;
const url = location.origin.replace(/^http/, 'ws');
let backingURL = '';
let mix: KtvMix | undefined;
let rtc: Room | undefined;
let stream = '';
let generation = 0;
let countdown = 0;
let lastSent = 0;
let fileID = 0;
const loadingFile = ref(false);
const samples = new Uint8Array(512);

function adjust() {
  mix?.adjust(mic.value, music.value, reverb.value, monitor.value, muted.value);
}
watch([mic, music, reverb, monitor, muted], adjust);

function disconnect() {
  ++generation;
  clearTimeout(countdown);
  readyIn.value = 0;
  mix?.close();
  mix = undefined;
  const old = rtc;
  rtc = undefined;
  if (old) void old.disconnect();
  if (remote.value) remote.value.srcObject = null;
  stream = '';
  working.value = blocked.value = paused.value = muted.value = monitor.value = false;
  elapsed.value = level.value = shift.value = 0;
  status.value = '';
}
async function command(action: string, session?: string) {
  error.value = '';
  if (action === 'leave' || action === 'close') disconnect();
  try { await room.ktvAction(action, { session }); }
  catch (e) { ui.warn(e instanceof Error ? e.message : '操作失败'); }
}
function stop(message = '') {
  const id = stream;
  disconnect();
  if (id) room.socket?.send({ t: 'ktv.stop', id });
  error.value = message;
}
function sendPosition() {
  const audio = mix?.audio;
  if (!audio || !backingURL || !singing.value) return;
  lastSent = Date.now();
  paused.value = audio.paused;
  room.socket?.send({ t: 'ktv.time', id: stream, position: Math.round(audio.currentTime * 1000), paused: paused.value, lyricShift: shift.value });
}
function shiftLyrics(ms: number) {
  shift.value = Math.max(-30000, Math.min(30000, shift.value + ms));
  sendPosition();
}
async function toggleMusic() {
  const current = mix;
  if (!current) return;
  try {
    if (current.audio.paused) await current.audio.play();
    else current.audio.pause();
    if (mix === current) sendPosition();
  } catch {
    if (mix === current) {
      paused.value = true;
      error.value = '伴奏未能自动播放，请点击继续伴奏。';
    }
  }
}
function seek(event: Event) {
  if (!mix) return;
  mix.audio.currentTime = Number((event.target as HTMLInputElement).value);
  sendPosition();
}
async function playRemote() {
  const audio = remote.value;
  if (!audio?.srcObject) return;
  try {
    audio.volume = volume.value / 100;
    await audio.play();
    blocked.value = false;
    status.value = '正在收听';
  } catch {
    if (audio.srcObject) blocked.value = true;
  }
}
watch(volume, value => {
  if (remote.value) remote.value.volume = value / 100;
});
function makeRoom(publishing: boolean) {
  const next = new Room();
  rtc = next;
  next.on(RoomEvent.Disconnected, () => {
    if (rtc !== next) return;
    if (publishing) stop('演唱连接已断开，请重新排麦。');
    else { disconnect(); error.value = '收听连接中断，请重连。'; }
  });
  next.on(RoomEvent.Reconnecting, () => { if (rtc === next) status.value = '正在重连'; });
  next.on(RoomEvent.Reconnected, () => { if (rtc === next) status.value = publishing ? '演唱中' : '正在收听'; });
  if (!publishing) next.on(RoomEvent.TrackSubscribed, track => {
    if (rtc !== next || !remote.value || track.kind !== Track.Kind.Audio) return;
    track.attach(remote.value);
    void playRemote();
  });
  return next;
}
async function listen() {
  disconnect();
  const id = stage.value.stream;
  if (!id || mine.value || !stage.value.joined) return;
  const turn = generation;
  status.value = '连接演唱中';
  error.value = '';
  try {
    const ticket = await room.ktvAction('listen', { id });
    if (turn !== generation) return;
    const next = makeRoom(false);
    await next.connect(url, String(ticket.token));
  } catch {
    if (turn !== generation) return;
    disconnect();
    error.value = '未能连接演唱，请检查网络后重试。';
  }
}

async function start() {
  if (!mine.value || working.value || live.value || matching.value || loadingFile.value) return;
  if (!navigator.mediaDevices?.getUserMedia || !window.AudioContext) {
    error.value = '当前浏览器不支持开麦，请用新版浏览器通过 HTTPS 打开。'; return;
  }
  disconnect();
  const turn = generation;
  working.value = true;
  error.value = '';
  status.value = '等待麦克风授权';
  let granted = false;
  try {
    const current = new KtvMix(backingURL);
    mix = current;
    current.audio.onerror = () => {
      if (turn === generation) stop('伴奏无法播放，请重新选择伴奏。');
    };
    await current.open(() => { if (turn === generation) stop('麦克风已断开。'); });
    if (turn !== generation) return;
    granted = true;
    adjust();
    status.value = '正在连接语音';
    const ticket = await room.ktvAction('start', {
      name: backing.value || '清唱', duration: duration.value, content: lyrics.value,
    });
    if (turn !== generation) {
      room.socket?.send({ t: 'ktv.stop', id: ticket.stream });
      return;
    }
    stream = String(ticket.stream);
    const next = makeRoom(true);
    await next.connect(url, String(ticket.token), { autoSubscribe: false });
    if (turn !== generation) return;
    await next.localParticipant.publishTrack(current.output.stream.getAudioTracks()[0], {
      source: Track.Source.Microphone, audioPreset: { maxBitrate: 96000 }, dtx: false, red: false,
    });
    if (turn !== generation) return;
    await room.ktvAction('ready', { id: stream });
    if (turn !== generation) return;
    working.value = false;
    status.value = '演唱中';
    if (backingURL) {
      current.audio.onended = () => stop();
      readyIn.value = Date.now() + 3000;
      sendPosition();
      countdown = window.setTimeout(() => {
        readyIn.value = 0;
        if (turn === generation) void toggleMusic();
      }, 3000);
    }
  } catch (e) {
    if (turn !== generation) return;
    stop(!granted ? '麦克风不可用，请检查浏览器权限和输入设备。' :
      stream ? '语音连接失败，已关闭麦克风，请检查网络后重试。' :
      e instanceof Error ? e.message : '开麦失败');
  }
}

watch([() => stage.value.stream, () => stage.value.joined, mine], () => {
  if (!stage.value.joined || (!mine.value && (mix || working.value))) disconnect();
  if (live.value && !mine.value) void listen();
  else if (!live.value && !working.value) disconnect();
}, { immediate: true });

function clearBacking() {
  fileID++;
  clearLyrics();
  releaseProbe?.();
  if (backingURL.startsWith('blob:')) URL.revokeObjectURL(backingURL);
  backingURL = backing.value = seed.value = '';
  suggestions.value = [];
  duration.value = 0;
  loadingFile.value = false;
}
function clearLyrics() {
  lyricRequest++;
  matching.value = false;
  lyricHint.value = lyrics.value = lyricName.value = '';
}
async function findLyrics(track: Song, manual = false, originals?: Song[]) {
  const id = ++lyricRequest;
  matching.value = true;
  lyricHint.value = '';
  const seconds = duration.value / 1000;
  async function tryTrack(t: Song) {
    const reply = await room.ktvAction('lyric', { id: t.id, source: 'wy' });
    const raw = String(reply.lyric || '');
    if (id !== lyricRequest || !timedLyrics(raw, seconds)) return false;
    lyrics.value = raw;
    lyricName.value = [t.name, t.artist].filter(Boolean).join(' · ');
    if (!manual && t !== track && !sameArtist(track, t)) {
      lyricHint.value = '按歌名和时长匹配，歌手未核实。版本不对时可更换歌词。';
    }
    return true;
  }
  try {
    if (track.source === 'wy' && await tryTrack(track)) return;
    if (!manual && id === lyricRequest && seed.value) {
      const results = originals || (await room.search(seed.value, 1, 20, 'wy')).tracks;
      if (id !== lyricRequest) return;
      const candidates = lyricCandidates(track, seconds, seed.value, results);
      suggestions.value = candidates.suggestions;
      for (const original of candidates.automatic) {
        if (id !== lyricRequest || await tryTrack(original)) return;
      }
    }
    if (id === lyricRequest) lyricHint.value = manual ? '该版本没有可用的同步歌词，请换一个版本。' :
      suggestions.value.length ? '未找到可靠的同步歌词，点击「搜索歌词」可对照时长选择版本。' :
        '未匹配到合适的同步歌词，可搜索原唱或直接开麦。';
  } catch {
    if (id === lyricRequest) lyricHint.value = '歌词查询失败，可重新搜索或直接开麦。';
  } finally {
    if (id === lyricRequest) matching.value = false;
  }
}
function choose(track: Song, query = '', originals?: Song[]) {
  const manual = searching.value === 'lyrics';
  searching.value = undefined;
  if (manual) void findLyrics(track, true);
  else prepareBacking(streamFallbackUrl(track), track.name, track, query, originals);
}
function selectBacking(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  prepareBacking(URL.createObjectURL(file), file.name.replace(/\.[^.]+$/, ''));
}
function prepareBacking(src: string, name: string, track?: Song, query = '', originals?: Song[]) {
  clearBacking();
  error.value = '';
  const id = fileID;
  const probe = new Audio();
  loadingFile.value = true;
  const timeout = window.setTimeout(() => {
    if (id === fileID) { clearBacking(); error.value = '伴奏加载超时，请重新选择。'; }
  }, 20000);
  releaseProbe = () => {
    clearTimeout(timeout);
    probe.onloadedmetadata = probe.onerror = null;
    probe.removeAttribute('src');
    probe.load();
    releaseProbe = undefined;
  };
  probe.onloadedmetadata = () => {
    if (fileID !== id) return;
    if (!Number.isFinite(probe.duration) || probe.duration <= 0 || probe.duration > 1800) {
      clearBacking(); error.value = '请选择 30 分钟以内的音频文件。'; return;
    }
    duration.value = Math.ceil(probe.duration * 1000);
    releaseProbe?.();
    backing.value = Array.from(name).slice(0, 80).join('');
    loadingFile.value = false;
    seed.value = track ? lyricQuery(track, query) : songTitle(name);
    if (track) void findLyrics(track, false, seed.value === songTitle(query) ? originals : undefined);
  };
  probe.onerror = () => {
    if (fileID !== id) return;
    clearBacking();
    error.value = track ? '无法加载伴奏，请检查平台登录和播放权限，或换一个版本。' : '无法读取音频，请尝试 MP3 或 WAV。';
  };
  probe.preload = 'metadata';
  if (track) probe.crossOrigin = 'anonymous';
  probe.src = backingURL = src;
}
async function selectLyrics(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  const id = ++lyricRequest;
  matching.value = true;
  error.value = '';
  try {
    if (file.size > 32000) throw new Error('歌词文件不能超过 32 KB。');
    const value = await file.text();
    if (id !== lyricRequest) return;
    if (!parseLrc(value).length) throw new Error('请选择带时间标签的 UTF-8 格式 LRC 歌词。');
    if (new TextEncoder().encode(JSON.stringify(value)).length > 50000) throw new Error('歌词内容过长，请精简后重试。');
    lyrics.value = value;
    lyricName.value = file.name;
    lyricHint.value = '';
  } catch (e) {
    if (id === lyricRequest) error.value = e instanceof Error ? e.message : '歌词读取失败';
  } finally {
    if (id === lyricRequest) matching.value = false;
  }
}

const timer = window.setInterval(() => {
  now.value = Date.now();
  if (!live.value) return;
  if (mix && singing.value) {
    mix.meter.getByteTimeDomainData(samples);
    level.value = Math.max(...samples.map(n => Math.abs(n - 128))) / 128;
    if (backingURL) {
      elapsed.value = mix.audio.currentTime;
      if (now.value - lastSent > 4000) sendPosition();
      return;
    }
  }
  const drift = stage.value.paused ? 0 : Math.max(0, now.value + room.clockOffset - (stage.value.at || now.value));
  elapsed.value = ((stage.value.position || 0) + drift) / 1000;
}, 150);
function pageExit() {
  if (stage.value.joined) room.socket?.send({ t: 'ktv.leave' });
  disconnect();
}
window.addEventListener('pagehide', pageExit);
onBeforeUnmount(() => {
  window.removeEventListener('pagehide', pageExit);
  clearInterval(timer);
  disconnect();
  clearBacking();
});
</script>

<template>
  <div class="ktv">
    <audio ref="remote" autoplay playsinline></audio>
    <header class="bar">
      <h2><Icon name="mic" :size="19" /> KTV <small>{{ stage.count }} / 9 人</small></h2>
      <div>
        <button v-if="room.isAdmin" class="end" @click="command('close')">结束 KTV</button>
        <button class="btn btn-ghost btn-sm" @click="command('leave')">退出 KTV</button>
      </div>
    </header>
    <div class="columns">
      <div class="main">
        <section class="stage">
          <div class="status">
            <span class="pill" :class="{ live }"><i></i>{{ live ? 'LIVE' : '候场' }}</span>
            <span v-if="line.length" class="singer">{{ line[0].nick }}{{ live ? ' 正在演唱' : ' 准备中' }}</span>
            <span v-else>麦位空闲</span>
            <span class="clock">{{ live ? formatTime(elapsed) : formatTime(left) }}</span>
          </div>
          <div class="center">
            <template v-if="!live">
              <div class="mic"><Icon name="mic" :size="34" /></div>
              <h3>{{ mine ? '轮到你了' : line.length ? '等待歌手开麦' : '来唱第一首吧' }}</h3>
              <p>{{ mine ? '选好伴奏再开麦，也可以直接清唱' : line.length ? '歌手开麦后会自动连接' : '点击「我要排麦」，开始你的演唱' }}</p>
            </template>
            <template v-else-if="readyIn">
              <h3>{{ Math.max(1, Math.ceil((readyIn - now) / 1000)) }}</h3>
              <p>麦克风已开启，伴奏即将开始</p>
            </template>
            <template v-else-if="lines.length">
              <p>{{ lines[at - 1]?.text || title }}</p>
              <h3>{{ lines[at]?.text || '前奏' }}</h3>
              <p>{{ lines[at + 1]?.text }}</p>
            </template>
            <template v-else>
              <div class="mic"><Icon name="mic" :size="34" /></div>
              <h3>{{ title }}</h3>
              <p>{{ status }}</p>
            </template>
          </div>
          <footer v-if="live">
            <div v-if="stage.duration" class="progress">
              <input v-if="singing" type="range" :max="stage.duration / 1000" :value="elapsed"
                :disabled="!!readyIn" step=".1" aria-label="伴奏进度" @input="seek" />
              <progress v-else :value="elapsed" :max="stage.duration / 1000"></progress>
              {{ formatTime(stage.duration / 1000) }}
            </div>
            <div class="status">
              <span v-if="singing">{{ muted ? '麦克风已静音' : '麦克风已开启' }}</span>
              <span v-else>{{ blocked ? '点击开始收听' : status }}</span>
              <span v-if="singing" class="meter"><i :style="{ width: Math.min(100, level * 180) + '%' }"></i></span>
              <span v-if="stage.paused && !readyIn">伴奏已暂停</span>
            </div>
          </footer>
          <footer v-else>{{ line.length ? '准备时间 3 分钟，超时自动让麦' : '连续 5 分钟无人排麦将自动结束' }}</footer>
        </section>
        <p v-if="error" role="alert">{{ error }}</p>
        <div class="actions">
          <label v-if="live && !mine" class="volume"><Icon :name="volume ? 'volume' : 'mute'" :size="17" />
            <input v-model.number="volume" type="range" min="0" max="100" aria-label="收听音量" />
            {{ volume }}%
          </label>
          <button v-if="blocked" class="btn btn-primary" @click="playRemote">开始收听</button>
          <button v-else-if="!mine && live && error" class="btn btn-ghost" @click="listen">重新收听</button>
          <button v-if="slot < 0" class="btn btn-primary" @click="command('wait')"><Icon name="mic" :size="17" />我要排麦</button>
          <button v-else-if="slot > 0" class="btn btn-ghost" @click="command('remove', room.self?.session)">取消排麦 · 第 {{ slot + 1 }} 位</button>
          <template v-else-if="singing">
            <button class="btn btn-ghost" @click="muted = !muted">{{ muted ? '解除静音' : '麦克风静音' }}</button>
            <button v-if="backing" class="btn btn-ghost" :disabled="!!readyIn" @click="toggleMusic">
              {{ paused ? '继续伴奏' : '暂停伴奏' }}
            </button>
            <button class="btn end" @click="stop()">结束演唱</button>
          </template>
          <template v-else-if="working">
            <span>{{ status }}…</span>
            <button class="btn btn-ghost" @click="stop()">取消开麦</button>
          </template>
          <template v-else>
            <button class="btn btn-primary" :disabled="loadingFile || matching" @click="start"><Icon name="mic" :size="17"/>开麦演唱</button>
            <button class="btn btn-ghost" @click="command('remove', room.self?.session)">让麦</button>
          </template>
        </div>
        <section class="deck">
          <div v-if="!singing && !working" class="files">
            <button class="btn btn-primary btn-sm" @click="searching = 'backing'"><Icon name="search" :size="16" />搜索伴奏</button>
            <label class="file">
              <Icon name="music" :size="16" />
              <span>上传伴奏</span>
              <input aria-label="上传伴奏" type="file" accept="audio/*" @change="selectBacking" />
            </label>
            <button v-if="backing || loadingFile" @click="clearBacking">清空</button>
            <p v-if="loadingFile" role="status">正在加载伴奏…</p>
            <p v-if="backing"><b>{{ backing }}</b> · {{ formatTime(duration / 1000) }}</p>
            <p v-if="matching" role="status">正在匹配歌词… <button @click="clearLyrics">跳过匹配</button></p>
            <p v-else-if="lyricName">歌词 · {{ lyricName }} <button @click="clearLyrics">移除</button></p>
            <p v-if="lyricHint" role="status">{{ lyricHint }}</p>
            <button v-if="backing" class="btn btn-ghost btn-sm" :disabled="matching" @click="searching = 'lyrics'">
              {{ lyricName ? '更换歌词' : '搜索歌词' }}
            </button>
            <label v-if="backing" class="file">
              <Icon name="list" :size="16" /><span>上传 LRC 歌词</span>
              <input aria-label="上传 LRC 歌词" type="file" accept=".lrc,text/plain" @change="selectLyrics" />
            </label>
          </div>
          <KtvSearch v-if="searching" :mode="searching" :initial="searching === 'lyrics' ? seed : ''"
            :seconds="duration / 1000" :suggestions="suggestions"
            @close="searching = undefined" @choose="choose" />
          <div v-if="singing && lines.length" class="files">
            <button class="btn btn-ghost btn-sm" @click="shiftLyrics(500)">歌词提前</button>
            {{ (shift / 1000).toFixed(1) }} 秒
            <button class="btn btn-ghost btn-sm" @click="shiftLyrics(-500)">歌词延后</button>
          </div>
          <div v-if="slot >= 0" class="mix">
            <label>人声<input v-model.number="mic" type="range" min="0" max="150" />{{ mic }}%</label>
            <label v-if="backing">伴奏<input v-model.number="music" type="range" min="0" max="100" />{{ music }}%</label>
            <label>混响<input v-model.number="reverb" type="range" min="0" max="60" />{{ reverb }}%</label>
            <label v-if="singing"><input v-model="monitor" type="checkbox" />耳返（请戴耳机）</label>
          </div>
          <small>{{ singing ? '暂停伴奏不会关闭麦克风。' : '请戴耳机，仅使用有权分享的内容。伴奏在本机混音，开麦后同场听众会听到声音并看到歌词。' }}</small>
        </section>
        <p v-if="slot < 0" class="note">可以先选伴奏再排麦。退出 KTV 即可回到房间进度。</p>
      </div>
      <aside class="queue">
        <h3>麦序 <span>{{ line.length }}</span></h3>
        <ol v-if="line.length">
          <li v-for="(person, i) of line" :key="person.id">
            <b>{{ i + 1 }}</b>
            <span>{{ person.nick }}{{ slot === i ? '（我）' : '' }}<small>{{ i ? '等待上麦' : live ? '演唱中' : '准备中' }}</small></span>
            <button v-if="room.isAdmin && slot !== i" @click="command('remove', person.id)">{{ i ? '移出' : '切麦' }}</button>
          </li>
        </ol>
        <p v-else class="note">暂无人排麦</p>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.ktv { flex: 1; min-height: 0; overflow: auto; width: 100%; max-width: 1150px; margin: 0 auto; padding-bottom: 24px; }
.bar, .bar h2, .bar div, .status, .actions, .files, .file, li, .progress, .mix label { display: flex; align-items: center; gap: 10px; }
.bar { justify-content: space-between; padding: 12px 0 18px; border-top: 1px solid var(--line); }
.bar h2 { font-size: 19px; }
small, .note { font-weight: 400; font-size: 12px; color: var(--muted); line-height: 1.7; }
.columns { display: grid; grid-template-columns: minmax(0,1fr) minmax(230px,26%); gap: 18px; align-items: start; }
.main { min-width: 0; }
.stage {
  display: flex; flex-direction: column; justify-content: space-between; position: relative;
  isolation: isolate; overflow: hidden; color: #fffcf0; min-height: clamp(295px,44dvh,550px);
  padding: 24px 28px; border-radius: 24px; background:
    radial-gradient(ellipse at 80% 115%,#70927088,transparent 71%),
    radial-gradient(ellipse at 16% 0%,#3a755d,transparent 75%),#183c34;
}
.stage::before, .stage::after {
  content:''; position:absolute; width: 54%; aspect-ratio:1; z-index:-1; border-radius:50%;
  background: repeating-radial-gradient(circle,#e7d9a01c 0 1px,transparent 1px 17px);
  mask-image:linear-gradient(45deg,black, transparent 85%);
}
.stage::before { bottom:-55%; left:-22%; }
.stage::after { top:-46%; right:-16%; transform:rotate(180deg); }
.status,.stage footer { font-size: 12px; color:#d0e7d7; }
.pill { display: inline-flex; align-items:center; gap:6px; letter-spacing:.07em; border:1px solid #ffffff47; padding: 4px 10px; border-radius:20px; white-space:nowrap; }
.pill i { width:6px; height:6px; background: #c2dbb5; border-radius:50%; }
.pill.live i { background:#ffae84; }
.singer { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
.clock { margin-left:auto; font:14px var(--mono); }
.center { text-align:center; padding:24px 0; overflow-wrap:anywhere; }
.center h3 { font-size:clamp(23px, 2.25vw, 36px); line-height:1.4; color:#fff4cc; }
.center p { min-height:1.4em; color:#d0e7d7; font-size: clamp(14px,1.35vw,19px); margin:10px 0; }
.mic { display:grid; place-items:center; margin:0 auto 15px; width:70px; height:70px; background:#ffffff12; border-radius:50%; border:1px solid #ffffff42; color:#ffeb9e; }
.progress { margin-bottom:12px; font:12px var(--mono); }
.progress input,progress { flex:1; min-width:0; accent-color:#ffe7a2; }
progress { height:5px; }
.meter { width:80px; height:5px; overflow:hidden; border-radius:5px; background:#ffffff36; }
.meter i { display:block; height:100%; background:#d3e9aa; }
.actions { margin:16px 0; flex-wrap:wrap; justify-content:center; }
.volume { display:flex; align-items:center; gap:6px; color:var(--green); font-size:12px; }
.volume input { accent-color:var(--green); width:102px; }
.end { color:#a64e48; font-size:13px; }
.btn.end { background:var(--vermilion-soft); }
.deck, .queue { border:1px solid var(--line); border-radius:18px; padding:20px; background:white; }
.files { flex-wrap:wrap; font-size:13px; margin-bottom:16px; }
.files p {flex-basis:100%; overflow-wrap:anywhere; color:var(--muted)}
.files b,.files p button {color:var(--green)}
.file { position:relative; border:1px dashed #b2c8b9; border-radius:10px; padding:11px 14px; color:var(--green); overflow:hidden; max-width:100%; background:var(--paper); }
.file span { white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
.file:focus-within { outline:2px solid var(--green); }
.file input { position:absolute; inset:0; opacity:0; cursor:pointer; width:100%; }
.mix { display:grid; grid-template-columns: repeat(2, minmax(0,1fr)); gap:14px 30px; margin:10px 0 12px; }
.mix label { font-size:13px; }
.mix input[type=range] { flex:1; min-width:0; width:100%; }
.mix input { accent-color:var(--green); }
.queue h3 { font-size:16px; margin-bottom:12px; }
.queue h3 span { font:13px var(--mono); color:var(--muted); }
.queue li { border-top:1px solid var(--line); padding:12px 0; }
.queue li b { display:grid; place-items:center; width:28px; height:28px; background: var(--paper-2); color:var(--muted); font:13px var(--mono); border-radius:50%; }
.queue li:first-child b { background:var(--green); color:white; }
.queue li span { flex:1; min-width:0; overflow-wrap:anywhere; font-size:14px; }
.queue li small { display:block; }
.queue button { font-size:12px; color:var(--green); padding:8px; background:var(--sage); border-radius:8px; }
[role=alert] { color:#a64e48; margin-top:12px; font-size:13px; }
.note { text-align:center; margin:12px; }
@media(max-width: 740px) {
 .columns { grid-template-columns:minmax(0,1fr); gap:12px; }
 .bar,.bar h2,.bar div,.actions,.files { gap:7px; }
 .bar { padding:8px 0 10px; }
 .bar h2 { font-size:16px; }
 .stage { padding:15px; border-radius:17px; min-height:clamp(230px,35dvh,350px); }
 .center { padding:16px 0; }
 .mic { width:48px; height:48px; margin-bottom:8px; }
 .stage .status { gap:6px; }
 .stage footer,.bar .end { font-size:11px; }
 .mix { grid-template-columns:minmax(0,1fr); gap:10px; }
 .deck, .queue { padding:14px; }
 .actions { margin:12px 0; }
 .btn { padding:0 10px; font-size:12px; }
}
</style>
