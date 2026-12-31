import { test, expect } from '@playwright/test';
import { returningListener } from './returning-listener.mjs';

test('手机按 B 站昵称搜用户，核对 UID 后打开公开收藏夹，返回保留页码', async ({ page, request, context }, testInfo) => {
  await returningListener(context);
  await page.setViewportSize({ width: 360, height: 740 });
  const res = await request.post('/api/rooms', { data: { name: '收藏夹搜索 ' + Date.now() } });
  const calls = [];
  await page.routeWebSocket(/.*/, socket => {
    const backend = socket.connectToServer();
    socket.onMessage(data => {
      const { t, req, q, source, uid, id, page: pn } = JSON.parse(data);
      const reply = result => socket.send(JSON.stringify({ t, req, ...result }));
      if (t === 'user.search') {
        calls.push([source, q, pn]);
        return reply({ users: pn === 1 ? [{ id: '11', nick: '午后' }] :
          [{ id: '22', nick: '午后茶馆' }, { id: '33', nick: '午后花园' }], total: 12 });
      }
      if (t === 'user.playlists') {
        calls.push([source, uid]);
        return reply({ playlists: uid === '22' ? [{ id: 'ml12345', count: 2, name: '茶会现场' }] : [] });
      }
      if (t === 'playlist.get') {
        calls.push([source, id, pn]);
        return reply({ playlist: { id, name: '茶会现场', creator: '午后茶馆', count: 2, pageSize: 20 },
          tracks: [{ id: 'BV1xx411c7mE', name: '春日音乐会', source: 'bili', partCount: 10 }] });
      }
      backend.send(data);
    });
  });
  await page.goto('/room/' + (await res.json()).id);
  await page.getByRole('button', { name: '点歌', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '点一首歌' });
  const button = name => dialog.getByRole('button', { name, exact: true });
  await button('导入歌单').click();
  await button('哔哩哔哩').click();
  await button('搜用户昵称').click();
  const input = dialog.getByPlaceholder('B 站用户昵称');
  await expect(input).toBeFocused();
  await input.fill('午后');
  await button('搜索用户').click();
  await button('下一页').click();
  await expect(dialog.getByText('UID 22')).toBeVisible();
  await expect.poll(() => dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.screenshot({ path: testInfo.outputPath('bili-users.png') });
  await dialog.getByText('UID 33').click();
  await expect(dialog.getByText('该用户暂无公开收藏夹。')).toBeVisible();
  await button('← 返回用户').click();
  await dialog.getByText('UID 22').click();
  await expect(dialog.getByText(/午后茶馆 的公开收藏夹/)).toBeVisible();
  await dialog.getByText('茶会现场').click();
  await expect(button('选分 P')).toBeVisible();
  await button('← 返回').click();
  await button('← 返回用户').click();
  await expect(dialog.getByText('UID 22')).toBeVisible();
  await expect(button('下一页')).toBeDisabled();
  expect(calls).toEqual([['bili', '午后', 1], ['bili', '午后', 2], ['bili', '33'], ['bili', '22'], ['bili', 'ml12345', 1]]);
  await input.fill('https://space.bilibili.com/22/favlist?fid=12345');
  await expect(button('按 ID / 链接')).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog.getByPlaceholder(/收藏夹链接/)).toHaveValue(/fid=12345/);
});
