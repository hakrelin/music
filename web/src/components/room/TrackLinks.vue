<script setup lang="ts">
import { computed } from 'vue';
import type { Track } from '@/types';
import { destination, openPreferred, type Destination, type Field } from '@/utils/trackLinks';

const props = defineProps<{ track?: Track | null; field: Field; fallback?: string }>();
const segments = computed(() => {
  const { track, field, fallback } = props;
  const label = track?.[field] || fallback || '';
  const parts: { text: string; link?: Destination }[] = [];
  if (!track || !track[field]) return [{ text: label, link: undefined }];
  if (field === 'artist' && track.artists?.length) {
    let cursor = 0;
    for (const artist of track.artists) {
      const index = artist.name ? label.indexOf(artist.name, cursor) : -1;
      if (index < 0) break;
      if (index > cursor) parts.push({ text: label.slice(cursor, index) });
      parts.push({ text: artist.name, link: destination(track, field, artist) });
      cursor = index + artist.name.length;
    }
    if (cursor === label.length) return parts;
  }
  return [{ text: label, link: destination(track, field) }];
});
</script>

<template>
  <template v-for="(part, index) in segments" :key="index">
    <a v-if="part.link" :href="part.link.web" target="_blank" rel="noopener noreferrer"
      :title="part.link.search ? '在' + part.link.platform + '搜索「' + part.text + '」' : '在' + part.link.platform + '打开「' + part.text + '」'"
      @click="openPreferred($event, part.link)">{{ part.text }}</a>
    <template v-else>{{ part.text }}</template>
  </template>
</template>

<style scoped>
a { color: inherit; text-decoration: none; cursor: pointer; }
a:hover, a:focus-visible, a:active { text-decoration: underline; text-decoration-thickness: 1px; text-underline-offset: .15em; }
a:focus-visible { outline: 1px solid currentColor; outline-offset: -1px; }
</style>
