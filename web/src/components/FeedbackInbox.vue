<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { adminApi } from '@/api/admin';
import { categories, type FeedbackEntry } from '@/api/feedback';
import Icon from './Icon.vue';

const inbox = ref<HTMLElement>();
const expanded = ref(location.hash === '#feedback');
const items = ref<FeedbackEntry[]>([]);
const total = ref<number>();
const offset = ref(0);
const busy = ref(false);
const error = ref('');

async function load(start = 0, removeId?: string) {
  busy.value = true;
  error.value = '';
  try {
    if (removeId) await adminApi.deleteFeedback(removeId);
    let data = await adminApi.feedback(start);
    if (start && !data.items.length) {
      start = 0;
      data = await adminApi.feedback();
    }
    items.value = data.items;
    total.value = data.total;
    offset.value = start;
  } catch (e) {
    error.value = e instanceof Error ? e.message : '反馈箱暂不可用，请重试';
  } finally {
    busy.value = false;
  }
}
function remove(id: string) {
  if (window.confirm('确定删除这条反馈及联系方式吗？删除后无法恢复。')) void load(offset.value, id);
}
onMounted(() => {
  void load();
  if (expanded.value) inbox.value?.scrollIntoView();
});
</script>
<template>
  <section id="feedback" ref="inbox" aria-label="用户反馈">
    <header>
      <h2>
        <button :aria-expanded="expanded" @click="expanded = !expanded">
          <Icon name="feedback" :size="19" />用户反馈
          <span v-if="total !== undefined">{{ total }}</span>
          <Icon :name="expanded ? 'up' : 'down'" :size="16" />
        </button>
      </h2>
      <button class="btn btn-ghost btn-sm" :disabled="busy" @click="load()">
        <Icon name="refresh" :size="14" />刷新
      </button>
    </header>
    <p v-if="error" role="alert">{{ error }}</p>
    <template v-if="expanded">
      <p v-if="busy" role="status">正在读取反馈…</p>
      <p v-else-if="!error && !items.length">暂时没有反馈</p>
      <article v-for="item in items" :key="item.id">
        <header>
          <span><Icon :name="categories[item.kind].icon" :size="16" />{{ categories[item.kind].title }}</span>
          <time :datetime="item.createdAt">{{ new Date(item.createdAt).toLocaleString('zh-CN') }}</time>
          <button class="icon-btn" aria-label="删除反馈" :disabled="busy" @click="remove(item.id)">
            <Icon name="trash" :size="17" />
          </button>
        </header>
        <p>{{ item.message }}</p>
        <small v-if="item.contact">联系方式　{{ item.contact }}</small>
      </article>
      <footer v-if="total && total > 10">
        <button class="btn btn-sm btn-ghost" :disabled="busy || !offset" @click="load(offset - 10)">上一页</button>
        {{ offset + 1 }}–{{ offset + items.length }} / {{ total }}
        <button class="btn btn-sm btn-ghost" :disabled="busy || offset + 10 >= total" @click="load(offset + 10)">下一页</button>
      </footer>
    </template>
  </section>
</template>
<style scoped>
section { min-width: 0; scroll-margin-top: 16px; }
header, footer, h2 button, span {
  display: flex;
  align-items: center;
  gap: 8px;
}
header, footer { justify-content: space-between; }
h2 { font-size: 17px; }
span {
  font-size: 12px;
  color: var(--green-2);
  background: var(--sage);
  border-radius: 8px;
  padding: 3px 8px;
  font-weight: 600;
}
article, footer {
  margin-top: 14px;
  border-top: 1px solid var(--line);
  padding-top: 14px;
  overflow-wrap: anywhere;
}
footer, time, small, section > p { font-size: 12px; color: var(--muted); }
time { margin-right: auto; }
p { margin-top: 10px; white-space: pre-wrap; }
small { display: block; margin-top: 7px; }
[role="alert"], .icon-btn:hover { color: #a33731; }
@media (max-width: 400px) {
  header { gap: 4px; }
  time { font-size: 11px; }
  span { padding-inline: 6px; gap: 3px; }
}
</style>
