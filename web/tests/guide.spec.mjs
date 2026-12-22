import { test, expect } from '@playwright/test';

const guide = (page) => page.getByRole('dialog', { name: '一起来听歌吧' });

test('首次进入大厅可直接改名，刷新后可从头像重新打开引导', async ({ page }, testInfo) => {
  await page.goto('/');
  const dialog = guide(page);
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('右上角头像');
  await expect(dialog.getByRole('heading', { level: 3 })).toHaveCount(5);
  const room = dialog.getByRole('button', { name: /选个房间/ });
  await room.press('Enter');
  await expect(dialog.getByText(/复制邀请链接/)).toBeVisible();
  await room.press('Space');
  await expect(room).toHaveAttribute('aria-expanded', 'false');
  await page.screenshot({ path: testInfo.outputPath('welcome.png') });
  const nick = dialog.getByLabel('大家怎么称呼你？');
  await expect(nick).toHaveValue(/^游客\d+$/);
  await nick.fill('  月见茶  ');
  await dialog.getByRole('button', { name: '保存昵称并继续' }).click();
  await expect(dialog).not.toBeVisible();
  await page.reload();
  const avatar = page.getByRole('button', { name: '修改昵称，当前是月见茶' });
  await expect(avatar).toBeVisible();
  await expect(dialog).not.toBeVisible();
  await avatar.click();
  await page.getByRole('button', { name: '新手引导' }).click();
  await expect(nick).toHaveValue('月见茶');
  await page.keyboard.press('Escape');
  await expect(dialog).not.toBeVisible();
  await expect(avatar).toBeFocused();
  const res = await page.request.post('/api/rooms', { data: { name: '引导 ' + Date.now() } });
  await page.goto('/room/' + (await res.json()).id);
  await expect(page.locator('.m-chip')).toHaveText('月见茶');
  await expect(dialog).not.toBeVisible();
});

test.describe('手机查看使用指南', () => {
  test.use({ hasTouch: true, viewport: { width: 360, height: 622 } });
  test('可切换歌单、账号与反馈步骤，保留未提交的昵称', async ({ page }, testInfo) => {
    await page.goto('/');
    const dialog = guide(page);
    const nick = dialog.getByRole('textbox');
    await nick.fill('茶花');
    const playlist = dialog.getByRole('button', { name: /点歌与导入歌单/ });
    await playlist.tap();
    await expect(playlist).toHaveAttribute('aria-expanded', 'true');
    await expect(dialog.getByText(/按 ID \/ 链接/)).toBeVisible();
    await expect(dialog.getByText(/前 20 首加入队列/)).toBeVisible();
    await expect(dialog.getByText(/搜用户昵称/)).toBeInViewport({ ratio: 1 });
    await page.screenshot({ path: testInfo.outputPath('guide-playlist.png') });
    const account = dialog.getByRole('button', { name: /提供账号/ });
    await account.tap();
    await expect(dialog.getByText(/按 ID \/ 链接/)).toBeHidden();
    await expect(dialog.getByText(/留下 QQ 号或邮箱/)).toBeVisible();
    await expect(dialog.getByText(/密码、验证码或 Cookie/)).toBeInViewport({ ratio: 1 });
    await page.screenshot({ path: testInfo.outputPath('guide-account.png') });
    await page.setViewportSize({ width: 320, height: 568 });
    await dialog.getByRole('button', { name: /报告 Bug/ }).tap();
    await expect(dialog.getByText(/预期和实际结果/)).toBeVisible();
    await expect(dialog.getByText(/其他建议/)).toBeInViewport({ ratio: 1 });
    await expect(dialog.getByText(/密码、验证码或 Cookie/)).toBeHidden();
    await expect.poll(() => dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath('guide-bug.png') });
    await expect(nick).toHaveValue('茶花');
    await dialog.getByRole('button', { name: '保存昵称并继续' }).tap();
    await expect(page.getByRole('button', { name: '修改昵称，当前是茶花' })).toBeVisible();
  });
});

test('手机首次从邀请进房，先验证密码，再引导改名且不重连', async ({ page, request }, testInfo) => {
  await page.setViewportSize({ width: 360, height: 622 });
  const res = await request.post('/api/rooms', {
    data: { name: '邀请 ' + Date.now(), needPwd: true, password: 'invite-test' },
  });
  await page.goto('/room/' + (await res.json()).id);
  const dialog = guide(page);
  await expect(page.getByPlaceholder('输入房间密码')).toBeVisible();
  await expect(dialog).not.toBeVisible();
  let sockets = 0;
  page.on('websocket', () => sockets++);
  await page.getByPlaceholder('输入房间密码').fill('invite-test');
  await page.getByRole('button', { name: '进入房间' }).click();
  await expect(dialog).toContainText('暂停只影响自己');
  await expect(dialog.getByRole('button', { name: '回到房间' })).toBeInViewport({ ratio: 1 });
  await page.screenshot({ path: testInfo.outputPath('invite.png') });
  for (const [width, height] of [[320, 568], [640, 360], [390, 844]]) {
    await page.setViewportSize({ width, height });
    await expect.poll(() => dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
    const done = dialog.getByRole('button', { name: '回到房间' });
    // 矮屏可在弹窗内滚动到底，两个操作都要完整可见、能点击。
    await dialog.evaluate(el => { el.scrollTop = el.scrollHeight; });
    await expect(done).toBeInViewport({ ratio: 1 });
    await done.click({ trial: true });
    await dialog.getByRole('button', { name: '跳过' }).click({ trial: true });
  }
  await dialog.getByRole('textbox').fill('青柠');
  await dialog.getByRole('button', { name: '保存昵称并继续' }).click();
  await expect(page.locator('.m-chip')).toHaveText('青柠');
  expect(sockets).toBe(1);
  await page.getByRole('link', { name: '返回听歌大厅' }).click();
  await expect(page.locator('.welcome')).toBeVisible();
  await expect(dialog).not.toBeVisible();
});

test('跳过不保存未提交的昵称，后台不显示也不消耗引导', async ({ page }) => {
  await page.goto('/admin');
  await expect(page.getByPlaceholder('输入服务器 rootPassword')).toBeVisible();
  await expect(guide(page)).not.toBeVisible();
  await page.goto('/');
  const dialog = guide(page);
  const old = await dialog.getByRole('textbox').inputValue();
  await dialog.getByRole('textbox').fill('不保存');
  await dialog.getByRole('button', { name: '跳过' }).click();
  await page.reload();
  await expect(page.locator('.nickname')).toContainText(old);
  await expect(dialog).not.toBeVisible();
});

test('本地存储不可用时，关闭引导后进房不会再次弹出', async ({ page, request }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, 'localStorage', {
      get() { throw new DOMException('Disabled', 'SecurityError'); },
    });
  });
  const name = '临时听众 ' + Date.now();
  await request.post('/api/rooms', { data: { name } });
  await page.goto('/');
  await guide(page).getByRole('button', { name: '关闭' }).click();
  await page.getByRole('button', { name: '加入' + name }).click();
  await expect(page.locator('.connection.connected')).toBeVisible();
  await expect(guide(page)).not.toBeVisible();
});
