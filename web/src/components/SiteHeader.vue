<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useRoomStore } from '@/stores/room';
import { useUiStore } from '@/stores/ui';
import BrandMark from './BrandMark.vue';
import Icon from './Icon.vue';
import AppDialog from './AppDialog.vue';
import FeedbackButton from './FeedbackButton.vue';
import ListeningGuide from './ListeningGuide.vue';
const props = withDefaults(defineProps<{ compact?: boolean }>(), { compact: false });
defineEmits<{ create: [] }>();
const room = useRoomStore();
const ui = useUiStore();
const displayNick = computed(() => room.self?.nick || room.nick);
const panel = ref<'nick' | 'guide' | null>(null);
const saving = ref(false);
const nick = ref('');
function openPanel(view: 'nick' | 'guide') {
  if (!panel.value) nick.value = displayNick.value;
  panel.value = view;
}
function closePanel() {
  if (panel.value === 'guide') ui.dismissGuide();
  panel.value = null;
}
// 邀请链接可能先要求输入房间密码，等入房后再显示引导。
watch(
  () => !props.compact || room.joined,
  (ready) => {
    if (ready && !ui.guideSeen) openPanel('guide');
  },
  { immediate: true },
);
async function save() {
  if (saving.value) return;
  saving.value = true;
  try {
    await room.setNick(nick.value);
    closePanel();
  } catch (e) {
    ui.error(e instanceof Error ? e.message : '修改昵称失败');
  } finally {
    saving.value = false;
  }
}
</script>
<template>
  <header class="site-header" :class="{ compact }">
    <RouterLink to="/" class="brand" aria-label="茶与金平糖 · 听歌大厅"
      ><BrandMark /><span
        ><b>茶与金平糖<span class="brand-dot">.</span></b
        ><small>TEA &amp; KOMPEITO <i>/ 一起听歌</i></small></span
      ></RouterLink
    >
    <nav v-if="!compact" aria-label="主导航">
      <a class="active" href="#rooms">听歌大厅</a
      ><a href="https://tea-kompeito.com" target="_blank" rel="noreferrer">汉化组 <span>↗</span></a>
    </nav>
    <div class="header-actions">
      <FeedbackButton />
      <button class="nickname" :aria-label="`修改昵称，当前是${displayNick}`" @click="openPanel('nick')">
        <span class="avatar">{{ Array.from(displayNick)[0] }}</span
        ><span>{{ displayNick }}</span
        ><Icon name="chevron" :size="14" /></button
      ><button v-if="!compact" class="btn btn-primary" @click="$emit('create')">
        <Icon name="plus" :size="16" /><span>创建房间</span></button
      ><slot />
    </div>
  </header>
  <AppDialog
    :open="panel !== null"
    :title="panel === 'guide' ? '一起来听歌吧' : '怎么称呼你？'"
    @close="closePanel"
  >
    <template v-if="panel === 'guide'" #title-icon><BrandMark :size="30" /></template>
    <ListeningGuide
      v-if="panel === 'guide'"
      v-model="nick"
      :in-room="compact"
      :saving="saving"
      :changed="nick.trim() !== displayNick"
      @save="save"
      @skip="closePanel"
    />
    <form v-else class="nickname-form" @submit.prevent="save">
      <label class="field"
        ><span>昵称</span
        ><input v-model="nick" class="input" maxlength="16" required placeholder="输入你的昵称"
      /></label>
      <p>昵称会用于所有房间。修改昵称不会打断播放。</p>
      <div class="nickname-actions">
        <button type="button" class="guide-link" :disabled="saving" @click="openPanel('guide')">
          <Icon name="info" :size="16" />新手引导
        </button>
        <button class="btn btn-primary" type="submit" :disabled="saving || !nick.trim()">保存</button>
      </div>
    </form>
  </AppDialog>
</template>
<style scoped>
.site-header {
  height: 84px;
  max-width: 1400px;
  padding: 0 40px;
  margin: auto;
  display: flex;
  align-items: center;
  gap: 58px;
}
.brand {
  display: flex;
  align-items: center;
  gap: 11px;
  flex-shrink: 0;
}
.brand b {
  font-size: 20px;
  letter-spacing: -0.7px;
  line-height: 1.3;
}
.brand-dot {
  color: var(--vermilion);
  padding-left: 3px;
}
.brand small {
  display: block;
  font-size: 8px;
  font-weight: 600;
  letter-spacing: 1.65px;
  color: var(--muted);
}
.brand small i {
  font-style: normal;
  letter-spacing: 0.7px;
  padding-left: 3px;
}
nav {
  display: flex;
  gap: 27px;
  align-self: stretch;
  font-size: 13px;
  color: var(--muted);
}
nav a {
  display: flex;
  align-items: center;
  position: relative;
  gap: 6px;
}
nav a.active {
  color: var(--green);
  font-weight: 600;
}
nav a.active:after {
  content: '';
  height: 3px;
  width: 18px;
  background: var(--green);
  border-radius: 3px;
  position: absolute;
  bottom: 16px;
  left: calc(50% - 9px);
}
nav a span {
  font-size: 12px;
}
.header-actions {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 21px;
}
.nickname {
  display: flex;
  align-items: center;
  gap: 9px;
  font-size: 12px;
  color: var(--ink-soft);
}
.nickname > span:nth-child(2) {
  max-width: 10em;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.avatar {
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 50%;
  background: #f1e9d8;
  color: #9a7b44;
  font-size: 12px;
}
.nickname-form {
  display: grid;
  gap: 18px;
}
.nickname-form p {
  color: var(--muted);
  font-size: 12px;
}
.nickname-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.guide-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-height: 42px;
  color: var(--green);
  font-size: 13px;
}
.site-header.compact {
  height: 56px;
  width: 100%;
  max-width: 1600px;
  padding: 0 24px;
}
.compact .brand b {
  font-size: 17px;
}
.compact .brand small {
  display: none;
}
.compact .brand :deep(svg) {
  width: 30px;
  height: 30px;
}
@media (max-width: 980px) {
  .site-header {
    padding: 0 24px;
    gap: 30px;
  }
  .header-actions {
    gap: 12px;
  }
}
@media (max-width: 850px) {
  .nickname > span:not(.avatar),
  .nickname > .icon {
    display: none;
  }
}
@media (max-width: 700px) {
  nav {
    display: none;
  }
}
@media (max-width: 600px) {
  .site-header.compact {
    height: 48px;
    padding: 0 12px;
  }
  .site-header {
    height: 74px;
    padding: 0 18px;
    gap: 12px;
  }
  .brand b {
    font-size: 17px;
  }
  .brand small {
    font-size: 6.5px;
    letter-spacing: 1px;
  }
  .brand small i {
    display: none;
  }
  .header-actions > .btn {
    width: 36px;
    min-height: 36px;
    padding: 0;
  }
  .header-actions > .btn span {
    display: none;
  }
  .header-actions {
    gap: 8px;
  }
}
@media (max-width: 360px) {
  .site-header {
    padding: 0 10px;
    gap: 4px;
  }
  .brand, .header-actions {
    gap: 5px;
  }
  .brand b, .compact .brand b {
    font-size: 15px;
  }
}
</style>
