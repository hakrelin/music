<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { usePlayerStore } from '@/stores/player';
import { useRoomStore } from '@/stores/room';
import { useRoomsStore } from '@/stores/rooms';
import { activeLyricIndex, formatTime, parseLrc } from '@/utils/lyric';
import Icon from '@/components/Icon.vue';
import AudioSpectrum from './AudioSpectrum.vue';
import TrackLinks from './TrackLinks.vue';

defineEmits<{ close: [] }>();
const player = usePlayerStore();
const room = useRoomStore();
const rooms = useRoomsStore();
const dialog = ref<HTMLDialogElement>();
const track = computed(() => room.current);
const source = computed(() => rooms.config?.sources?.find(s => s.id === track.value?.source)?.label
  || track.value?.source || '—');
const lines = computed(() => parseLrc(track.value?.lyric));
const line = computed(() => lines.value[activeLyricIndex(lines.value, player.time)]?.text);
const duration = computed(() => player.duration || track.value?.duration || 0);
const progress = computed(() => duration.value ? Math.min(100, 100 * player.time / duration.value) : 0);
const status = computed(() => {
  if (!room.connected) return '正在重连';
  if (!track.value) return '等待点歌';
  if (player.failed) return '播放失败，点播放重试';
  if (player.interrupted || player.blocked) return '点播放继续';
  if (player.loading) return '缓冲中';
  return player.playing ? '同步收听中' : '本地已暂停';
});
const broken = ref(false);
watch(() => track.value?.cover, () => broken.value = false);
onMounted(() => dialog.value?.showModal());
onBeforeUnmount(() => dialog.value?.close());
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="immersive" aria-label="沉浸模式" @close="$emit('close')">
      <div class="stage" :style="{ '--progress': progress + '%' }">
        <header>
          <div class="station">
            <Icon name="radio" :size="20" />
            <strong>{{ room.room?.name }}</strong>
            <span>{{ room.online }} 人一起听</span>
          </div>
          <button class="exit" aria-label="退出沉浸模式" title="退出沉浸模式 (Esc)" @click="dialog?.close()">
            <Icon name="collapse" :size="19" />退出
          </button>
        </header>
        <div class="desk">
          <div class="deck">
            <div class="sleeve">
              <svg class="dial" viewBox="-250 -250 500 500" fill="none" aria-hidden="true">
                <g stroke="currentColor" stroke-width=".6">
                  <circle r="245" opacity=".25" />
                  <circle r="231" opacity=".28" stroke-dasharray="1 7" />
                  <circle r="205" opacity=".35" />
                  <circle r="184" opacity=".22" />
                  <path v-for="n in 72" :key="n" :transform="'rotate(' + 5 * n + ')'"
                    :d="n % 6 ? 'M0 -241v4' : 'M0 -245v12'" opacity=".62" />
                  <circle r="205" transform="rotate(-90)" pathLength="100" stroke-width="1.5"
                    :stroke-dasharray="progress + ' 100'" />
                </g>
                <circle cy="-205" r="3.8" fill="currentColor" :transform="'rotate(' + progress * 3.6 + ')'" />
                <g text-anchor="middle" fill="currentColor" font-size="10" font-family="monospace">
                  <text y="-213">00</text><text x="218" y="4">25</text>
                  <text y="220">50</text><text x="-218" y="4">75</text>
                </g>
              </svg>
              <div class="art">
                <img v-if="track?.cover && !broken" :src="track.cover" :alt="track.name" @error="broken = true" />
                <div v-else class="fallback"><Icon name="music" :size="64" />TEA &amp; KOMPEITO</div>
              </div>
            </div>
            <div class="transport">
              <button :aria-label="player.muted ? '取消静音' : '静音'" @click="player.toggleMute()">
                <Icon :name="player.muted ? 'mute' : 'volume'" :size="21" />
              </button>
              <button class="primary" :disabled="!track"
                :aria-label="player.failed ? '重试播放' : player.playing ? '暂停收听' : '开始同步收听'"
                @click="player.failed ? player.retry() : player.toggle()">
                <Icon :name="player.playing && !player.failed ? 'pause' : 'play'" :size="32" />
              </button>
              <button :disabled="!track || room.mode.banSwitch" aria-label="投票切歌"
                :title="room.mode.banSwitch ? '房间禁止切歌' : '投票切歌'" @click="room.voteSkip()">
                <Icon name="next" :size="22" />
                <span v-if="room.votes" class="votes">{{ room.votes }}/{{ room.voteNeed }}</span>
              </button>
            </div>
          </div>
          <section class="info" aria-label="曲目信息">
            <p class="album" :title="track?.album"><i /><TrackLinks :track="track" field="album" fallback="TEA & KOMPEITO" /></p>
            <h1 :title="track?.name"><TrackLinks :track="track" field="name" fallback="等待点歌" /></h1>
            <p class="artist" :title="track?.artist"><TrackLinks :track="track" field="artist" fallback="茶与金平糖" /></p>
            <div class="meta">
              <div><small>音源</small><span>{{ source }}</span></div>
              <div><small>点歌人</small><span>{{ track?.nick || (track ? '电台' : '—') }}</span></div>
              <div><small>播放状态</small><span>{{ status }}</span></div>
              <div><small>时长</small><span>{{ formatTime(duration) }}</span></div>
            </div>
          </section>
          <div class="monitor">
            <AudioSpectrum />
            <div class="timeline" role="progressbar" aria-label="同步播放进度"
              :aria-valuenow="Math.round(progress)" aria-valuemin="0" aria-valuemax="100">
              <div class="time">
                <b>{{ formatTime(player.time) }}</b>
                <span>−{{ formatTime(duration - player.time) }}</span>
              </div>
              <div class="ruler"><i /></div>
            </div>
            <div class="readout">
              <div class="caption">
                <small>{{ line ? '当前歌词' : '下一首' }}</small>
                <p :title="line || room.queue[1]?.name">{{ line || room.queue[1]?.name || '等待点歌' }}</p>
              </div>
              <label class="volume">
                <small>音量 <b>{{ player.muted ? 0 : Math.round(player.volume * 100) }}%</b></small>
                <input type="range" aria-label="音量" min="0" max="100"
                  :value="player.muted ? 0 : Math.round(player.volume * 100)"
                  @input="player.setVolume(Number(($event.target as HTMLInputElement).value) / 100)" />
              </label>
            </div>
          </div>
        </div>
      </div>
    </dialog>
  </Teleport>
</template>

<style scoped>
.immersive {
  --ink: #49263e;
  --sub: #785d72;
  --rule: #6b3d5c36;
  --grid: #6b3d5c12;
  --mono: 'Cascadia Mono', Consolas, monospace;
  position: fixed;
  inset: 0;
  width: 100%;
  height: 100dvh;
  max-width: none;
  max-height: none;
  padding: 0;
  margin: 0;
  border: none;
  color: var(--ink);
  background-color: #f2e7ef;
  background-image: linear-gradient(90deg, #72456509 1px, transparent 1px),
    linear-gradient(#72456509 1px, transparent 1px),
    radial-gradient(ellipse at 30% 40%, #fffafd96, transparent 72%),
    linear-gradient(110deg, #e9dce8, #f7e9ef 62%, #ede0ec);
  background-size: 48px 48px, 48px 48px, cover, cover;
  overscroll-behavior: contain;
  font-variant-numeric: tabular-nums;
}
.immersive::backdrop { background: #f2e7ef; }
.stage {
  max-width: 1920px;
  margin: auto;
  min-height: 100%;
  padding: max(20px, env(safe-area-inset-top)) max(5vw, env(safe-area-inset-right))
    max(32px, env(safe-area-inset-bottom)) max(5vw, env(safe-area-inset-left));
  display: flex;
  flex-direction: column;
}
header, .station, .exit, .time, .readout, .volume small {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.station {
  min-width: 0;
  gap: 12px;
  color: var(--sub);
  font-size: 13px;
  white-space: nowrap;
}
.station strong { color: var(--ink); font-weight: 600; font-size: 15px; }
.station span { border-left: 1px solid var(--rule); padding-left: 12px; }
.exit {
  flex-shrink: 0;
  gap: 7px;
  padding: 10px;
  font-size: 14px;
  margin-right: -8px;
}
button:focus-visible, input:focus-visible { outline-color: var(--sub); }
button:hover { color: #9c4579; }
.desk {
  display: grid;
  grid-template-columns: 39% minmax(0, 1fr);
  grid-template-rows: auto auto;
  align-content: center;
  column-gap: 5%;
  flex: 1;
  padding-block: 22px;
}
.deck {
  grid-row: 1 / 3;
  display: flex;
  flex-direction: column;
  justify-content: center;
  align-items: center;
  gap: clamp(8px, 2dvh, 32px);
}
.sleeve {
  position: relative;
  width: min(112%, 65dvh);
  aspect-ratio: 1;
  display: grid;
  place-items: center;
}
.dial { position: absolute; width: 100%; color: #714862; }
.art {
  position: relative;
  width: 60%;
  aspect-ratio: 1;
  background: #e8d6e2;
  box-shadow: 0 12px 34px #451b3121;
}
.art img { width: 100%; height: 100%; object-fit: cover; position: absolute; }
.art::after {
  content: '';
  position: absolute;
  inset: -4px;
  border: 4px solid #69415e;
  clip-path: polygon(0 0,9% 0,9% 9%,91% 9%,91% 0,100% 0,100% 9%,91% 9%,91% 91%,100% 91%,100% 100%,91% 100%,91% 91%,9% 91%,9% 100%,0 100%,0 91%,9% 91%,9% 9%,0 9%);
}
.fallback {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12%;
  background: radial-gradient(circle, #efe3ec 0 45%, transparent 45.5%),
    repeating-radial-gradient(circle, #d9c0d1 0 1px, transparent 2px 5px);
  font: 10px var(--mono);
  letter-spacing: .12em;
}
.transport {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: clamp(24px, 3vw, 54px);
}
.transport button {
  position: relative;
  display: grid;
  place-items: center;
  width: clamp(44px, 6dvh, 64px);
  aspect-ratio: 1;
  border: 1px solid var(--rule);
  border-radius: 50%;
}
.transport button:hover { border-color: currentColor; }
.transport .primary {
  color: #fff;
  background: #5b304e;
  width: clamp(58px, 9dvh, 92px);
  outline: 1px solid var(--rule);
  outline-offset: 5px;
}
.transport .primary:hover, .transport .primary:focus-visible { background: #7d456c; outline-color: var(--sub); }
.votes { position: absolute; top: 100%; font: 12px var(--mono); }
.station strong, .album, .artist, .meta span, .caption p {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.album, small, .time {
  display: block;
  color: var(--sub);
  font: 13px/1.5 var(--mono), var(--sans);
}
.album i {
  display: inline-block;
  width: 6px;
  height: 6px;
  background: currentColor;
  vertical-align: middle;
  margin-right: 9px;
}
h1 {
  margin: 10px 0;
  font-weight: 500;
  font-size: clamp(34px, min(4.1vw, 7dvh), 86px);
  line-height: 1.2;
  letter-spacing: .015em;
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
}
.artist { font-size: clamp(18px, 1.5vw, 26px); }
.meta {
  display: grid;
  grid-template-columns: 1fr 1.2fr 1.3fr auto;
  gap: 12px;
  border-top: 1px solid var(--rule);
  margin-top: clamp(12px, 2.5dvh, 34px);
  padding: clamp(9px, 1.8dvh, 24px) 0;
}
.meta div, .caption { min-width: 0; }
.meta span, .caption p {
  display: block;
  margin-top: 4px;
  font-size: clamp(15px, 1.25vw, 22px);
}
.meta div:last-child { text-align: right; font-family: var(--mono); }
.time { display: flex; margin: 14px 0 6px; }
.time b { color: var(--ink); }
.ruler {
  height: clamp(24px, 4dvh, 50px);
  background: linear-gradient(to right, #815373 var(--progress), #785d723b var(--progress));
  mask-image: repeating-linear-gradient(to right, black 0 2px, transparent 2px 4px);
}
.timeline { position: relative; }
.timeline::after {
  content: '';
  position: absolute;
  width: 3px;
  left: clamp(0px, var(--progress), 100% - 3px);
  bottom: -4px;
  height: calc(100% - 16px);
  background: var(--ink);
}
.readout { margin-top: clamp(18px, 3.6dvh, 45px); gap: 8%; }
.volume { width: 26%; flex: none; }
.volume input { width: 100%; margin: 0; height: 26px; accent-color: #653555; cursor: pointer; }
@media (max-width: 720px) and (orientation: portrait), (max-width: 580px) {
  .stage { padding-block: max(10px, env(safe-area-inset-top)) max(18px, env(safe-area-inset-bottom)); }
  .station { gap: 7px; font-size: 12px; }
  .station span { padding-left: 7px; }
  .desk {
    display: flex;
    flex-direction: column;
    padding-block: 4px;
    justify-content: space-evenly;
    gap: 12px;
  }
  .deck { display: contents; }
  .sleeve { width: min(87vw, 34dvh); align-self: center; }
  .info { text-align: center; }
  .album, small, .time { font-size: 11px; }
  h1 { font-size: clamp(22px, 6.6vw, 36px); margin: 3px 0; }
  .artist { font-size: 15px; }
  .meta { text-align: left; gap: 6px; margin-top: 12px; padding: 8px 0; }
  .meta span, .caption p { font-size: 13px; margin-top: 1px; }
  .time { margin: 8px 0 3px; }
  .ruler { height: 18px; }
  .readout { margin-top: 12px; gap: 5%; }
  .volume { width: 30%; }
  .transport { order: 1; gap: 36px; padding: 6px 0; }
  .transport .primary { width: 56px; }
  .transport button { width: 44px; }
}
@media (max-width: 580px) and (max-height: 740px) {
  .stage { padding-block: max(2px, env(safe-area-inset-top)) max(8px, env(safe-area-inset-bottom)); }
  .sleeve { width: 27dvh; }
  .desk { gap: 5px; }
  .meta, .time { margin-top: 5px; }
  .meta { padding: 5px 0; }
  .meta small { display: none; }
  .readout { margin-top: 7px; }
  .transport .primary { width: 48px; }
  h1 { -webkit-line-clamp: 1; }
  .album { display: none; }
}
@media (max-height: 560px) and (min-width: 581px) and (orientation: landscape) {
  .stage { padding-block: 0 12px; }
  .desk { padding-block: 0; }
  .sleeve { width: min(108%, 59dvh); }
  h1 { font-size: 24px; margin: 3px 0; -webkit-line-clamp: 1; }
  .artist { font-size: 14px; }
  .meta, .readout, .time { margin-top: 5px; }
  .meta { padding: 4px 0; gap: 6px; }
  .meta small { display: none; }
  .meta span, .caption p { font-size: 12px; }
  .album, small, .time { font-size: 10px; }
  .ruler { height: 14px; }
  .transport .primary { width: 48px; }
}
</style>
