import { test, expect } from '@playwright/test';
import { returningListener } from './returning-listener.mjs';

test.beforeEach(({ context }) => returningListener(context));

test('大厅提交反馈、管理员查看和删除', async ({ page }, testInfo) => {
  await page.goto('/');
  const trigger = page.getByRole('button', { name: '反馈', exact: true });
  for (const width of [1440, 981, 851, 701, 601, 390, 320]) {
    await page.setViewportSize({ width, height: 700 });
    await expect(trigger).toBeVisible();
    const header = page.locator('.site-header');
    expect(await header.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  }
  await trigger.click();
  const form = page.getByRole('dialog', { name: '意见反馈' });
  await form.getByText('提供账号').click();
  await expect(form.getByLabel('联系方式')).toHaveAttribute('required', '');
  await page.screenshot({ path: testInfo.outputPath('mobile-feedback.png') });
  await form.getByLabel('反馈内容').fill('Cookie: test');
  const send = form.getByRole('button', { name: '提交反馈' });
  await expect(send).toBeDisabled();
  await form.getByLabel('联系方式').fill('listener@example.invalid');
  await send.click();
  await expect(form.getByRole('alert')).toContainText('登录凭据');
  await expect(form.getByLabel('反馈内容')).toHaveValue('Cookie: test');
  const message = '可以提供音乐包 ' + Date.now();
  await form.getByLabel('反馈内容').fill(message);
  await send.click();
  await expect(form).not.toBeVisible();
  await expect(page.getByText('反馈已提交，谢谢你的帮助！')).toBeVisible();
  await page.goto('/admin#feedback');
  await page.getByPlaceholder('输入服务器 rootPassword').fill('test-room-owner');
  await page.getByRole('button', { name: '登录管理后台' }).click();
  const item = page.locator('#feedback article').filter({ hasText: message });
  await expect(item).toContainText('listener@example.invalid');
  await page.reload();
  await expect(item).toBeVisible();
  page.once('dialog', dialog => dialog.accept());
  await item.getByRole('button', { name: '删除反馈' }).click();
  await expect(item).toHaveCount(0);
});

test('房间内填写反馈并返回听歌', async ({ page, request }, testInfo) => {
  const room = await request.post('/api/rooms', { data: { name: '反馈 ' + Date.now() } });
  const { id } = await room.json();
  await page.goto('/room/' + id);
  const trigger = page.getByRole('button', { name: '反馈', exact: true });
  await trigger.click();
  const form = page.getByRole('dialog', { name: '意见反馈' });
  await form.getByText('报告 Bug').click();
  await form.getByLabel('反馈内容').fill('切歌时偶尔没有声音');
  await expect(form.getByRole('button', { name: '提交反馈' })).toBeEnabled();
  await page.screenshot({ path: testInfo.outputPath('room-feedback.png') });
  await page.keyboard.press('Escape');
  await expect(trigger).toBeFocused();
  await page.setViewportSize({ width: 320, height: 550 });
  await expect(page.getByRole('button', { name: '房间设置' })).toBeInViewport();
  await trigger.click();
  await expect(form.getByLabel('反馈内容')).toHaveValue('切歌时偶尔没有声音');
  await form.getByText('其他建议').click();
  await form.getByText('新增平台').click();
  await expect(form.getByLabel('反馈内容')).toHaveAttribute('placeholder', /音乐平台/);
});
