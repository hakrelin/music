<script setup lang="ts">
import Icon from './Icon.vue';

defineProps<{ inRoom: boolean; saving: boolean; changed: boolean }>();
defineEmits<{ save: []; skip: [] }>();
const nick = defineModel<string>({ required: true });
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
    <ul>
      <li>
        <span class="symbol"><Icon name="radio" /></span>
        <div>
          <h3>{{ inRoom ? '和大家同步听' : '选个房间，同步听歌' }}</h3>
          <p v-if="inRoom">点底部播放键同步收听。暂停只影响自己，继续时会跟上大家的进度。</p>
          <p v-else>进电台直接听，或创建房间，把房间链接发给朋友。</p>
        </div>
      </li>
      <li>
        <span class="symbol music"><Icon name="music" /></span>
        <div>
          <h3>点一首喜欢的歌</h3>
          <p>在<b>「点歌」</b>搜歌或导入歌单，到<b>「队列」</b>看播放顺序。</p>
        </div>
      </li>
      <li>
        <span class="symbol chat"><Icon name="chat" /></span>
        <div>
          <h3>边听边聊</h3>
          <p>打开<b>「聊天」</b>发消息和表情包。想换歌？点切歌键投票。</p>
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
.guide,
ul {
  display: grid;
  gap: 20px;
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
p {
  color: var(--ink-soft);
  font-size: 13px;
  line-height: 1.6;
  margin-top: 3px;
  text-wrap: pretty;
}
b {
  white-space: nowrap;
  font-weight: 500;
  color: var(--green-2);
}
li {
  display: flex;
  gap: 13px;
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
.music {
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
  .guide,
  ul {
    gap: 14px;
  }
  .profile {
    padding: 12px;
  }
  li {
    gap: 10px;
  }
  .actions {
    padding-top: 12px;
  }
}
</style>
