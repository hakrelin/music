<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { usePlayerStore } from '@/stores/player';

const player = usePlayerStore();
const canvas = ref<HTMLCanvasElement>();
const live = ref(false);
const reduce = matchMedia('(prefers-reduced-motion: reduce)');
let frame = 0;
let last = 0;
let observer: ResizeObserver;
let context: AudioContext | undefined;
let capture: MediaStream | undefined;
let analyser: AnalyserNode | undefined;
let bins = new Uint8Array(0);
let width = 0;
let height = 0;

function release() {
  capture?.getTracks().forEach(t => t.stop());
  capture = undefined;
  analyser = undefined;
  if (context) void context.close().catch(() => {});
  context = undefined;
  live.value = false;
}

// 仅分析媒体元素的副本。不能用 createMediaElementSource 接管输出，
// 因为下一首可能切到不允许跨域读取的 CDN，接管后会导致无声。
function attach() {
  release();
  const media = player.media as HTMLAudioElement & { captureStream?: () => MediaStream };
  if (!media.captureStream || !window.AudioContext || !media.currentSrc || !media.readyState) return;
  try {
    if (new URL(media.currentSrc).origin !== location.origin && !media.crossOrigin) return;
    capture = media.captureStream();
    if (!capture.getAudioTracks().length) return release();
    context = new AudioContext();
    analyser = context.createAnalyser();
    analyser.fftSize = 4096;
    analyser.smoothingTimeConstant = 0.78;
    analyser.maxDecibels = -15;
    bins = new Uint8Array(analyser.frequencyBinCount);
    context.createMediaStreamSource(capture).connect(analyser);
    void context.resume().catch(() => {});
  } catch {
    release();
  }
}

function draw() {
  const ctx = canvas.value?.getContext('2d');
  if (!ctx || !width || !height) return;
  const track = capture?.getAudioTracks()[0];
  if (analyser && context?.state === 'running' && track?.readyState === 'live' && !track.muted) {
    analyser.getByteFrequencyData(bins);
    // 部分浏览器可以创建流，但对跨域重定向只输出静音。
    if (bins.some(n => n > 0)) live.value = true;
  } else live.value = false;
  const count = Math.min(160, Math.floor(width / 5));
  const step = width / count;
  const time = player.media.currentTime || 0;
  ctx.clearRect(0, 0, width, height);
  ctx.fillStyle = '#754967';
  let start = 1;
  for (let i = 0; i < count; i++) {
    const x = i / count;
    let level = 0;
    if (live.value && context && analyser) {
      const hz = 20 * Math.pow(1000, (i + 1) / count);
      const end = Math.min(bins.length, Math.ceil(hz * analyser.fftSize / context.sampleRate));
      for (let j = start; j < Math.max(start + 1, end); j++) level = Math.max(level, bins[j] || 0);
      start = end;
      level /= 255;
    } else if (player.track) {
      // 不可分析时只画跟随播放时间的装饰动效，不标注频率或音量。
      const pulse = Math.sin(14 * x - time * 2) + Math.sin(32 * x + time * 1.2);
      const texture = Math.sin(i * 35.16 + time * 4) * Math.cos(i * 5.23 - time * 3);
      level = (0.56 + pulse * 0.16 + texture * 0.28) * (1 - 0.65 * x);
    }
    const h = Math.max(2, level * height);
    ctx.fillRect(i * step, height - h, step - 1.4, h);
  }
}

function animate(now: number) {
  if (now - last >= 32) {
    last = now;
    draw();
  }
  frame = requestAnimationFrame(animate);
}
function refresh() {
  cancelAnimationFrame(frame);
  if (document.hidden) return;
  draw();
  if (player.playing && !reduce.matches) frame = requestAnimationFrame(animate);
}

watch(() => player.media, (el, _, cleanup) => {
  const ready = () => { attach(); refresh(); };
  el.addEventListener('loadeddata', ready);
  el.addEventListener('emptied', release);
  ready();
  cleanup(() => {
    el.removeEventListener('loadeddata', ready);
    el.removeEventListener('emptied', release);
    release();
  });
}, { immediate: true });
watch(() => player.playing, refresh);
onMounted(() => {
  observer = new ResizeObserver(([entry]) => {
    const el = canvas.value;
    if (!el) return;
    const scale = Math.min(window.devicePixelRatio, 2);
    width = entry.contentRect.width;
    height = entry.contentRect.height;
    el.width = Math.round(width * scale);
    el.height = Math.round(height * scale);
    el.getContext('2d')?.setTransform(scale, 0, 0, scale, 0, 0);
    refresh();
  });
  observer.observe(canvas.value!);
  document.addEventListener('visibilitychange', refresh);
  reduce.addEventListener('change', refresh);
});
onBeforeUnmount(() => {
  cancelAnimationFrame(frame);
  observer.disconnect();
  document.removeEventListener('visibilitychange', refresh);
  reduce.removeEventListener('change', refresh);
});
</script>

<template>
  <div class="spectrum">
    <div class="scale">
      <span>{{ live ? '实时频谱' : '播放动效' }}</span>
      <template v-if="live">
        <span v-for="hz in [100, 500, 1000, 5000]" :key="hz" class="tick"
          :style="{ left: (Math.log10(hz / 20) * 100 / 3) + '%' }">{{ hz >= 1000 ? hz / 1000 + 'k' : hz }}</span>
        <span>20k Hz</span>
      </template>
      <span v-else>{{ player.playing ? 'PLAYING' : 'STANDBY' }}</span>
    </div>
    <canvas ref="canvas" aria-hidden="true" />
  </div>
</template>

<style scoped>
.spectrum {
  position: relative;
  height: clamp(120px, 24dvh, 340px);
  border-block: 1px solid var(--rule);
  background-image: linear-gradient(to right, var(--grid) 1px, transparent 1px),
    linear-gradient(to bottom, var(--grid) 1px, transparent 1px);
  background-size: 5% 100%, 100% 20%;
}
.scale {
  display: flex;
  justify-content: space-between;
  color: var(--sub);
  font: 12px var(--mono);
  padding-top: 8px;
}
canvas {
  position: absolute;
  bottom: 0;
  width: 100%;
  height: calc(100% - 30px);
}
.tick { position: absolute; transform: translateX(-50%); }
@media (max-width: 720px) {
  .spectrum { height: clamp(82px, 15dvh, 170px); }
  .scale { font-size: 10px; }
}
@media (max-height: 500px) {
  .spectrum { height: 20dvh; }
}
@media (max-width: 580px) and (max-height: 740px) {
  .spectrum { height: 12dvh; }
}
</style>
