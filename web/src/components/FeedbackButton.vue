<script setup lang="ts">
import { ref } from 'vue';
import { categories, submitFeedback, type FeedbackKind } from '@/api/feedback';
import { ApiError } from '@/api/http';
import { useUiStore } from '@/stores/ui';
import AppDialog from './AppDialog.vue';
import Icon from './Icon.vue';

const ui = useUiStore();
const open = ref(false);
const kind = ref<FeedbackKind>('platform');
const message = ref('');
const contact = ref('');
const pending = ref(false);
const error = ref('');

async function submit() {
  if (pending.value) return;
  error.value = '';
  pending.value = true;
  try {
    await submitFeedback({
      kind: kind.value, message: message.value.trim(), contact: contact.value.trim(),
    });
    open.value = false;
    message.value = contact.value = '';
    kind.value = 'platform';
    ui.ok('反馈已提交，谢谢你的帮助！');
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : '提交失败，请检查网络后重试。';
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <button class="feedback-button" type="button" aria-haspopup="dialog" @click="open = true">
    <Icon name="feedback" :size="16" />反馈
  </button>
  <AppDialog :open="open" title="意见反馈" @close="open = false">
    <form class="feedback-form" @submit.prevent="submit" @input="error = ''">
      <fieldset :disabled="pending">
        <legend class="visually-hidden">反馈类型</legend>
        <label v-for="(item, key) in categories" :key="key" class="choice">
          <input v-model="kind" class="visually-hidden" type="radio" name="kind" :value="key" />
          <Icon :name="item.icon" :size="18" />{{ item.title }}
          <Icon v-if="kind === key" name="check" :size="15" />
        </label>
      </fieldset>
      <label class="field">
        <span>反馈内容 <small>{{ message.length }} / 1000</small></span>
        <textarea v-model="message" class="input" required maxlength="1000" :disabled="pending"
          :placeholder="categories[kind].hint" aria-label="反馈内容" />
      </label>
      <label class="field">
        <span>联系方式 <small>{{ kind === 'account' ? '必填' : '选填' }}</small></span>
        <input v-model="contact" class="input" maxlength="100" :disabled="pending"
          :required="kind === 'account'" placeholder="QQ 号或邮箱" aria-label="联系方式" />
      </label>
      <p class="privacy"><Icon name="lock" :size="16" />仅管理员可见。请勿填写密码、验证码或 Cookie。</p>
      <p v-if="error" role="alert">{{ error }}</p>
      <button type="submit" class="btn btn-primary"
        :disabled="pending || !message.trim() || (kind === 'account' && !contact.trim())">
        {{ pending ? '提交中…' : '提交反馈' }}
      </button>
    </form>
  </AppDialog>
</template>

<style scoped>
.feedback-button, .privacy, .choice {
  display: flex;
  align-items: center;
  gap: 6px;
}
.feedback-button {
  min-height: 36px;
  padding: 0 5px;
  font-size: 13px;
  color: var(--green);
  font-weight: 600;
  white-space: nowrap;
  border-radius: 9px;
}
.feedback-button:hover { background: var(--sage); }
.feedback-form { display: grid; gap: 16px; }
fieldset {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 9px;
  min-width: 0;
  padding: 0;
  margin: 0;
  border: 0;
}
.choice {
  padding: 10px 12px;
  border: 1px solid var(--line-strong);
  border-radius: 10px;
  cursor: pointer;
  color: var(--ink-soft);
  font-size: 13px;
}
.choice:hover { background: var(--paper); }
.choice:has(:checked) {
  color: var(--green-2);
  background: var(--sage);
  border-color: var(--green);
  font-weight: 600;
}
.choice:has(:focus-visible) { outline: 2px solid var(--green); outline-offset: 2px; }
.choice .icon:nth-of-type(2) { margin-left: auto; }
small { float: right; font-weight: 400; font-size: 12px; color: var(--muted); }
textarea.input {
  display: block;
  height: 124px;
  min-height: 90px;
  padding: 11px 13px;
  resize: vertical;
}
.privacy, [role="alert"] { font-size: 12px; color: var(--muted); }
[role="alert"] { color: #a33731; }
@media (max-width: 600px) {
  .feedback-button { padding: 0 2px; gap: 3px; }
  .input { font-size: 16px; }
  .input::placeholder { font-size: 14px; }
}
@media (max-width: 360px) {
  .choice { padding-inline: 7px; gap: 4px; }
}
</style>
