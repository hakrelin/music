<script setup lang="ts">
import { computed, nextTick, ref } from 'vue';
import Icon from './Icon.vue';

const props = defineProps<{ inRoom: boolean; saving: boolean; changed: boolean }>();
defineEmits<{ save: []; skip: [] }>();
const nick = defineModel<string>({ required: true });
const topics = computed(() => [
  {
    id: 'room', icon: 'radio',
    title: props.inRoom ? '和大家同步听' : '选个房间，同步听歌',
    hint: props.inRoom ? '暂停只影响自己，继续自动同步。' : '进电台听歌，或创建房间。',
    steps: [
      '进房后如果没声音，点底部播放键。暂停后再播放，会跟上房间当前的进度。',
      '在播放面板点「沉浸模式」，全屏看封面和歌词。点右上角「退出」或按 Esc 回到房间。',
      '点房间顶部的链接图标，复制邀请链接发给朋友。房间设了密码的话，记得私下告诉朋友。',
    ],
  },
  {
    id: 'playlist', icon: 'music',
    title: '点歌与导入歌单',
    hint: '在「队列」查看播放顺序。',
    steps: [
      '进房点「点歌」。想点单曲，直接搜歌名或歌手。想加歌单，切到「导入歌单」。',
      '粘贴网易云或酷狗分享链接，页面会自动选平台。只有数字 ID 时，先选平台，再选「按 ID / 链接」输入 ID，点放大镜。',
      'B 站公开收藏夹可粘贴分享链接或 ml 号。多 P 视频先点「选分 P」，再点歌或把本页加入队列。未选时播放 P1。',
      '点歌曲旁的「点歌」，或点「前 20 首加入队列」。批量添加会跳过付费专辑和无法播放的歌曲。',
    ],
    tip: '没有链接？用「搜歌单」找歌单名，或用「搜用户昵称」找网易云公开歌单和 B 站公开收藏夹。',
  },
  {
    id: 'chat', icon: 'chat',
    title: '聊天与投票切歌',
    hint: '发消息、图片和表情包。',
    steps: [
      '在「聊天」输入消息，点发送。点笑脸选表情包，点图片图标发图。',
      '想换歌时，点底部的切歌键参与投票。投票通过后，大家一起听下一首。',
    ],
  },
  {
    id: 'account', icon: 'users',
    title: '提供账号',
    hint: '通过「反馈」联系管理员。',
    steps: [
      '点页面顶部的「反馈」，选「提供账号」。写明音乐平台、会员类型和可提供的时长。',
      '留下 QQ 号或邮箱，点「提交反馈」，等管理员联系你确认授权方式。',
    ],
    tip: '请勿在反馈或聊天里发送密码、验证码或 Cookie。',
  },
  {
    id: 'bug', icon: 'bug',
    title: '报告 Bug 或提建议',
    hint: '也可以申请接入新平台。',
    steps: [
      '点页面顶部的「反馈」，选「报告 Bug」。写明在哪个页面、做了什么、预期和实际结果。',
      '附上设备和浏览器。播放异常时，请补充歌名、平台和出错时间。可留下联系方式，再点「提交反馈」。',
    ],
    tip: '想接入新的音乐平台？选「新增平台」并写下平台名。其他想法可以选「其他建议」。',
  },
]);
const expanded = ref<string | null>(null);
async function toggle(id: string, event: MouseEvent) {
  const button = event.currentTarget as HTMLButtonElement;
  expanded.value = expanded.value === id ? null : id;
  await nextTick();
  button.closest('li')?.scrollIntoView({ block: 'nearest' });
}
</script>

<template>
  <form class="guide" @submit.prevent="$emit('save')">
    <div class="profile">
      <label for="guide-nick">大家怎么称呼你？</label>
      <div class="nick-input">
        <span aria-hidden="true">{{ Array.from(nick.trim())[0] || '茶' }}</span>
        <input
          id="guide-nick"
          v-model="nick"
          class="input"
          maxlength="16"
          required
          placeholder="输入你的昵称"
          aria-describedby="guide-hint"
          @focus="($event.target as HTMLInputElement).select()"
        />
        <Icon name="feedback" :size="17" />
      </div>
      <p id="guide-hint">点右上角头像，随时可以改昵称。</p>
    </div>
    <ul aria-label="使用指南">
      <li v-for="topic in topics" :key="topic.id" class="topic">
        <h3>
          <button
            type="button"
            :aria-expanded="expanded === topic.id"
            :aria-controls="'guide-' + topic.id"
            @click="toggle(topic.id, $event)"
          >
            <span class="symbol" :class="topic.icon"><Icon :name="topic.icon" /></span>
            <span>{{ topic.title }}<small>{{ topic.hint }}</small></span>
            <Icon class="chevron" name="chevron" :size="20" />
          </button>
        </h3>
        <div v-show="expanded === topic.id" :id="'guide-' + topic.id" class="details">
          <ol>
            <li v-for="step in topic.steps" :key="step">{{ step }}</li>
          </ol>
          <p v-if="topic.tip">{{ topic.tip }}</p>
        </div>
      </li>
    </ul>
    <div class="actions">
      <button type="button" class="skip" :disabled="saving" @click="$emit('skip')">跳过</button>
      <button class="btn btn-primary" :disabled="saving || !nick.trim()">
        {{ saving ? '保存中…' : changed ? '保存昵称并继续' : inRoom ? '回到房间' : '去大厅看看' }}
        <Icon name="arrow" :size="16" />
      </button>
    </div>
  </form>
</template>

<style scoped>
.guide {
  display: grid;
  gap: 14px;
}
.profile {
  background: var(--paper-2);
  border-radius: 16px;
  padding: 15px 17px;
}
label,
h3 {
  font-weight: 650;
  font-size: 14px;
}
.nick-input {
  position: relative;
  display: flex;
  align-items: center;
  margin: 8px 0;
}
.nick-input span,
.nick-input .icon {
  position: absolute;
  pointer-events: none;
}
.nick-input span {
  left: 10px;
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  background: #f1e9d8;
  color: #896732;
}
.nick-input .icon {
  right: 13px;
  color: var(--green);
}
.input {
  min-width: 0;
  padding: 0 40px 0 47px;
  font-size: 16px;
}
p, small, .details {
  color: var(--ink-soft);
  font-size: 13px;
  line-height: 1.6;
  text-wrap: pretty;
}
small {
  display: block;
  font-weight: 400;
}
.topic {
  scroll-margin: 82px 0 12px;
}
h3 button {
  display: flex;
  align-items: center;
  text-align: left;
  width: 100%;
  gap: 12px;
  padding: 9px 0;
  border-radius: 12px;
  -webkit-tap-highlight-color: transparent;
}
.chevron {
  margin-left: auto;
  color: var(--muted);
}
h3 button:hover, button[aria-expanded="true"] {
  color: var(--green);
}
h3 button:active {
  background: var(--paper-2);
}
button[aria-expanded="true"] .chevron {
  transform: rotate(180deg);
}
.details {
  padding: 12px 15px;
  border-radius: 14px;
  background: var(--paper-2);
  margin-bottom: 8px;
}
ol {
  list-style: decimal;
  padding-left: 1.4em;
}
ol li::marker {
  color: var(--green);
  font-weight: 650;
}
ol li + li {
  margin-top: 6px;
}
.details p {
  border-top: 1px solid var(--line);
  margin-top: 8px;
  padding-top: 8px;
  color: var(--green-2);
}
#guide-account p {
  color: #ac514c;
}
.symbol {
  flex: none;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 12px;
  color: var(--green);
  background: var(--sage);
}
.music, .bug {
  color: #96681d;
  background: var(--gold-soft);
}
.chat {
  color: #ac514c;
  background: var(--vermilion-soft);
}
.actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  border-top: 1px solid var(--line);
  padding-top: 16px;
}
.skip {
  min-height: 42px;
  min-width: 44px;
  color: var(--muted);
  font-size: 13px;
}
.skip:hover {
  color: var(--green);
  text-decoration: underline;
}
@media (max-width: 480px), (max-height: 680px) {
  .guide {
    gap: 8px;
  }
  .profile {
    padding: 12px;
  }
  h3 button {
    gap: 8px;
    padding: 6px 0;
  }
  .actions {
    padding-top: 12px;
  }
}
</style>
