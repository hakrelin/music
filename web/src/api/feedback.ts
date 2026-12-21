import { apiPost } from './http';

export const categories = {
  platform: { title: '新增平台', icon: 'music', hint: '希望接入哪个音乐平台？可以说说你常听的歌或歌单。' },
  account: { title: '提供账号', icon: 'users', hint: '请说明平台名称、会员类型和可提供的时长。管理员会联系你确认授权方式。' },
  bug: { title: '报告 Bug', icon: 'bug', hint: '在哪个页面遇到了问题？做了什么，发生了什么？可以附上设备和浏览器型号。' },
  other: { title: '其他建议', icon: 'chat', hint: '你希望一起听歌有哪些改进？' },
};

export type FeedbackKind = keyof typeof categories;
export interface Feedback {
  kind: FeedbackKind;
  message: string;
  contact: string;
}
export interface FeedbackEntry extends Feedback {
  id: string;
  createdAt: string;
}
export const submitFeedback = (body: Feedback) => apiPost<{ ok: true }>('/feedback', body);
