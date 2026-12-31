import { test, expect } from '@playwright/test';
import { returningListener } from './returning-listener.mjs';

test('手机导入页切换音源，识别短链和新版酷狗链接，错误只显示一次', async ({ page, request, context }, testInfo) => {
  await returningListener(context);
  await page.setViewportSize({ width: 360, height: 740 });
  const res = await request.post('/api/rooms', { data: { name: '歌单 ' + Date.now() } });
  const calls = [];
  await page.route('**/api/config', async route => {
    const response = await route.fetch();
    const config = await response.json();
    config.sources = [{ id: 'wy', label: '网易云' }, { id: 'kg', label: '酷狗' }, { id: 'bili', label: '哔哩哔哩' }];
    await route.fulfill({ response, json: config });
  });
  await page.routeWebSocket(/.*/, socket => {
    const backend = socket.connectToServer();
    socket.onMessage(data => {
      const { t, id, source, req } = JSON.parse(data);
      if (t !== 'playlist.get') return backend.send(data);
      calls.push([source, id]);
      if (id === '999') {
        socket.send(JSON.stringify({ t: 'error', req, message: '歌单不存在或未公开' }));
        return;
      }
      socket.send(JSON.stringify({ t, req, playlist: { name: source + ' 演示歌单', count: 1, id },
        tracks: [{ id: 'example', source, name: '演示曲目', artist: '茶', fee: 0 }] }));
    });
  });
  await page.goto('/room/' + (await res.json()).id);
  await page.getByRole('button', { name: '点歌', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '点一首歌' });
  const button = name => dialog.getByRole('button', { name, exact: true });
  await button('导入歌单').click();
  await button('酷狗').click();
  await expect(button('搜用户昵称')).toHaveCount(0);
  await button('按 ID / 链接').click();
  const input = dialog.getByPlaceholder('歌单 ID 或 分享链接');
  await input.fill('8525700');
  await button('搜索歌单').click();
  await expect(dialog.locator('.pl-title')).toContainText('kg 演示歌单');
  await button('网易云').click();
  await expect(dialog.locator('.pl-title')).toHaveCount(0);
  const kg = 'https://www.kugou.com/songlist/gcid_3zi4luitzfz082/';
  const wy = 'https://163cn.tv/bouAjcxP';
  await button('搜歌单').click();
  await dialog.getByPlaceholder(/歌单关键词/).fill(kg);
  await expect(button('酷狗')).toHaveAttribute('aria-pressed', 'true');
  await input.press('Enter');
  await expect(dialog.locator('.pl-title')).toContainText('kg 演示歌单');
  await input.fill(wy);
  await expect(button('网易云')).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog.locator('.pl-title')).toHaveCount(0);
  await button('搜索歌单').click();
  await expect(dialog.locator('.pl-title')).toContainText('wy 演示歌单');
  expect(calls).toEqual([['kg', '8525700'], ['kg', kg], ['wy', wy]]);
  await input.fill('999');
  for (let i = 0; i < 3; i++) {
    await button('搜索歌单').click();
    await expect(dialog.getByRole('alert')).toHaveText('歌单不存在或未公开');
  }
  await expect(page.locator('.toast.error')).toHaveCount(0);
  await expect.poll(() => dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.screenshot({ path: testInfo.outputPath('playlist-mobile.png') });
  await button('酷狗').click();
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await button('搜索点歌').click();
  await expect(button('酷狗')).toHaveAttribute('aria-pressed', 'true');
});
