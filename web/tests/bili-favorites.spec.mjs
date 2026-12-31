import { test, expect } from '@playwright/test';
import { returningListener } from './returning-listener.mjs';

test('手机导入 B 站收藏夹，切页后仅加入本页，失效项不标作已加入', async ({ page, request, context }, testInfo) => {
  await returningListener(context);
  await page.setViewportSize({ width: 360, height: 740 });
  const res = await request.post('/api/rooms', { data: { name: '收藏夹 ' + Date.now() } });
  const calls = [];
  const picked = [];
  const track = (id, name) => ({ id, name, artist: '演示作者', source: 'bili', duration: 100, fee: 0 });
  await page.routeWebSocket(/.*/, socket => {
    const backend = socket.connectToServer();
    socket.onMessage(data => {
      const msg = JSON.parse(data);
      const { t, id, source, req } = msg;
      const reply = result => socket.send(JSON.stringify({ t, req, ...result }));
      if (t === 'playlist.get') {
        calls.push([source, id, msg.page]);
        if (id === 'ml404') return reply({ t: 'error', message: 'B 站收藏夹不存在或未公开' });
        return reply({
          playlist: { name: '午后的歌单', creator: '下午茶', count: 22, pageSize: 20, skipped: msg.page === 1 ? 2 : 0, id: 'ml12345' },
          tracks: msg.page === 1 ? [track('BV1xx411c7mD', '第一首')] :
            [track('BV1xx411c7mE', '第二页第一首'), track('BV1xx411c7mF', '第二页第二首')],
        });
      }
      if (t === 'track.check') return reply({ ok: id !== 'BV1xx411c7mF' });
      if (t === 'pick') {
        picked.push([source, id]);
        return reply({ ok: true });
      }
      backend.send(data);
    });
  });
  await page.goto('/room/' + (await res.json()).id);
  await page.getByRole('button', { name: '点歌', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '点一首歌' });
  const button = name => dialog.getByRole('button', { name, exact: true });
  await button('哔哩哔哩').click();
  await button('导入收藏夹').click();
  const input = dialog.getByPlaceholder(/收藏夹链接/);
  await expect(input).toBeFocused();
  const url = 'https://space.bilibili.com/123/favlist?fid=12345';
  await input.fill(url);
  await button('搜索歌单').click();
  await expect(dialog.getByText(/本页已跳过 2 条/)).toBeVisible();
  await expect.poll(() => dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.screenshot({ path: testInfo.outputPath('bili-favorites.png') });
  await button('点歌').click();
  await expect(button('已加入')).toHaveCount(1);
  await button('下一页').click();
  await expect(dialog.getByText('第二页第一首')).toBeVisible();
  expect(calls).toEqual([['bili', url, 1], ['bili', 'ml12345', 2]]);
  await button('本页加入队列').click();
  await expect(page.getByText(/已加入 1 首，跳过 1 首/)).toBeVisible();
  expect(picked).toEqual([['bili', 'BV1xx411c7mD'], ['bili', 'BV1xx411c7mE']]);
  await expect(button('已加入')).toHaveCount(1);
  await expect(button('重试')).toHaveCount(1);
  await expect(button('本页加入队列')).toBeDisabled();
  await dialog.getByLabel('收藏夹页码').fill('1');
  await button('跳转').click();
  await expect(dialog.getByText('第一首', { exact: true })).toBeVisible();
  await expect(button('已加入')).toHaveCount(1);
  await input.fill('ml404');
  await button('搜索歌单').click();
  await expect(dialog.getByRole('alert')).toContainText('未公开');
  await button('演示电台').click();
  await dialog.getByRole('textbox').fill('https://b23.tv/abc123');
  await expect(button('哔哩哔哩')).toHaveAttribute('aria-pressed', 'true');
});

test('收藏夹按需加载分 P，翻页保留选择，单点和批量使用各自的分 P', async ({ page, request, context }, testInfo) => {
  await returningListener(context);
  await page.setViewportSize({ width: 360, height: 740 });
  const res = await request.post('/api/rooms', { data: { name: '分 P ' + Date.now() } });
  const bv = 'BV1xx411c7mE';
  const video = { id: bv, source: 'bili', partCount: 10, artist: '下午茶', name: '春日音乐会', duration: 0, fee: 0 };
  const parts = ['序曲', '夜雨', '破晓', '晨光', '午后', '微风', '晴空', '日落', '远山', '晚安'].map((title, i) => ({
    ...video, id: i ? bv + '_p' + (i + 1) : bv, name: video.name + ' (P' + (i + 1) + ' ' + title + ')',
    partNumber: i + 1, partTitle: title, duration: 120 + i,
  }));
  let loads = 0;
  const picked = [];
  const checks = [];
  await page.routeWebSocket(/.*/, socket => {
    const backend = socket.connectToServer();
    socket.onMessage(data => {
      const { t, id, req, source, page: pn, duration, name } = JSON.parse(data);
      const reply = result => socket.send(JSON.stringify({ t, req, ...result }));
      if (t === 'playlist.get') {
        if (id === 'parts:' + bv && source === 'bili') {
          loads++;
          return reply({ playlist: { id, name: video.name, count: parts.length }, tracks: parts });
        }
        return reply({
          playlist: { id: 'ml12345', count: 21, pageSize: 20, name: '午后', creator: '下午茶' },
          tracks: pn === 1 ? [video] : [{ ...video, id: 'BV1xx411c7mF', partCount: 0, name: '独奏' }],
        });
      }
      if (t === 'track.check') checks.push([source, id]);
      if (t === 'pick') picked.push([source, id, duration, name]);
      if (t === 'pick' || t === 'track.check') return reply({ ok: true });
      backend.send(data);
    });
  });
  await page.goto('/room/' + (await res.json()).id);
  await page.getByRole('button', { name: '点歌', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '点一首歌' });
  const button = name => dialog.getByRole('button', { name, exact: true });
  const picker = page.getByRole('dialog', { name: '选择分 P' });
  await button('导入歌单').click();
  await dialog.getByRole('textbox').fill('ml12345');
  await button('搜索歌单').click();
  await expect(dialog.locator('.part-info')).toContainText('P1 / 10');
  expect(loads).toBe(0);
  await button('选分 P').click();
  await expect(picker.getByRole('button', { name: /P1.*序曲/ })).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => picker.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.screenshot({ path: testInfo.outputPath('bili-parts.png') });
  await picker.getByLabel('查找分 P').fill('夜雨');
  await expect(picker.getByRole('listitem')).toHaveCount(1);
  await picker.getByRole('button', { name: /P2.*夜雨/ }).click();
  await expect(dialog.locator('.part-info')).toContainText('P2 / 10 · 夜雨');
  await button('下一页').click();
  await expect(dialog.getByText('独奏')).toBeVisible();
  await expect(button('选分 P')).toHaveCount(0);
  await button('上一页').click();
  await expect(dialog.locator('.part-info')).toContainText('P2 / 10 · 夜雨');
  expect(picked).toEqual([]);
  await button('点歌').click();
  await expect(button('已加入')).toBeVisible();
  await button('选分 P').click();
  await expect(picker.getByRole('button', { name: /P2.*已加入/ })).toHaveAttribute('aria-pressed', 'true');
  await picker.getByLabel('查找分 P').fill('p3');
  await picker.getByRole('button', { name: /P3.*破晓/ }).click();
  await button('本页加入队列').click();
  await expect(button('已加入')).toBeVisible();
  expect(loads).toBe(1);
  expect(checks).toEqual([['bili', bv + '_p3']]);
  expect(picked).toEqual(parts.slice(1, 3).map(t => [t.source, t.id, t.duration, t.name]));
});
