// 非引导场景使用已关闭过引导的浏览器，新访客路径由 guide.spec.mjs 覆盖。
export function returningListener(context) {
  return context.addInitScript(() => localStorage.setItem('yue.guideSeen', '1'));
}
