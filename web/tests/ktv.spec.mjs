import { test, expect } from '@playwright/test';
import { returningListener } from './returning-listener.mjs';

test('同名用户离开后恢复原名，临时后缀不写入昵称', async ({ page, context, request }) => {
  await returningListener(context);
  await context.addInitScript(() => localStorage.setItem('yue.nick','renaissance'));
  const { id } = await (await request.post('/api/rooms', { data: { name: '昵称 ' + Date.now() } })).json();
  const first = await context.newPage();
  await first.goto('/room/' + id);
  await expect(first.locator('.m-chip')).toHaveCount(1);
  await page.goto('/room/' + id);
  const nick = page.locator('.nickname');
  await expect(nick).toHaveAttribute('aria-label', '修改昵称，当前是renaissance#2');
  await nick.click();
  await expect(page.getByPlaceholder('输入你的昵称')).toHaveValue('renaissance');
  await page.keyboard.press('Escape');
  await first.close();
  await expect(nick).toHaveAttribute('aria-label', '修改昵称，当前是renaissance');
  await page.getByLabel('聊天消息', { exact: true }).fill('测试后缀');
  await page.getByRole('button', { name: '发送消息', exact: true }).click();
  await expect(page.locator('.message').filter({hasText:'测试后缀'}).locator('.message-meta b')).toHaveText('renaissance');
});

test('旧连接心跳超时前重连，不产生同名后缀', async ({ page, context, request }) => {
  await returningListener(context);
  await page.addInitScript(() => localStorage.setItem('yue.nick', 'renaissance'));
  const { id } = await (await request.post('/api/rooms', { data: { name: '重连 ' + Date.now() } })).json();
  let connections = 0, stale = false, resumed = false;
  await page.routeWebSocket(/\/api\/ws\?/, socket => {
    const backend = socket.connectToServer();
    const first = ++connections === 1;
    socket.onClose(() => { if (!first || !stale) backend.close(); });
    backend.onMessage(raw => {
      if (!first || !stale) socket.send(raw);
    });
    socket.onMessage(raw => {
      const msg = JSON.parse(raw);
      if (!first && msg.t === 'hello') resumed = !!msg.reconnectKey;
      backend.send(raw);
    });
  });
  await page.goto('/room/' + id);
  await expect(page.locator('.m-chip')).toHaveCount(1);
  stale = true;
  await page.evaluate(() => window.dispatchEvent(new Event('pageshow')));
  await expect.poll(() => resumed, {timeout:8000}).toBe(true);
  await expect(page.locator('.room-gate')).toHaveCount(0);
  await page.getByLabel('聊天消息', {exact:true}).fill('重连测试');
  await page.getByRole('button', {name:'发送消息',exact:true}).click();
  await expect(page.locator('.message').filter({hasText:'重连测试'}).locator('.message-meta b')).toHaveText('renaissance');
  await expect(page.locator('.m-chip')).toHaveCount(1);
});

function silentWav() {
  const data = Buffer.alloc(44 + 8000 * 4, 128);
  data.write('RIFF');
  data.writeUInt32LE(data.length - 8, 4);
  data.write('WAVEfmt ', 8);
  data.writeUInt32LE(16, 16);
  data.writeUInt16LE(1, 20);
  data.writeUInt16LE(1, 22);
  data.writeUInt32LE(8000, 24);
  data.writeUInt32LE(8000, 28);
  data.writeUInt16LE(1, 32);
  data.writeUInt16LE(8, 34);
  data.write('data', 36);
  data.writeUInt32LE(data.length - 44, 40);
  return data;
}

test('KTV 双音源搜索、自动匹配、手动纠正及清空', async ({ page, context, request }) => {
  await returningListener(context);
  await page.setViewportSize({width:360, height:740});
  const { id } = await (await request.post('/api/rooms', { data: { name: '伴奏 ' + Date.now() } })).json();
  await page.route('**/api/config', async route => {
    const response = await route.fetch();
    const data = await response.json();
    data.sources = [{id:'wy',label:'网易云音乐'}, {id:'bili',label:'哔哩哔哩'}];
    await route.fulfill({ response, json:data });
  });
  const played = [];
  await page.route('**/api/stream/**', route => {
    played.push(new URL(route.request().url()).searchParams.get('source'));
    return route.fulfill({contentType:'audio/wav',body:silentWav()});
  });
  const calls = [];
  await page.routeWebSocket(/.*/, socket => {
    const backend = socket.connectToServer();
    backend.onMessage(raw => {
      const msg = JSON.parse(raw);
      if (msg.t === 'hello') msg.ktv = true;
      socket.send(JSON.stringify(msg));
    });
    socket.onMessage(raw => {
      const {t,req,source,q,id} = JSON.parse(raw);
      const reply = data => socket.send(JSON.stringify({t,req,...data}));
      if (t === 'ktv.enter') {
        socket.send(JSON.stringify({t:'ktv.state', active:true, joined:true, count:1, line:[]}));
        return reply({t:'ok'});
      }
      if (t === 'search') {
        calls.push([source,q]);
        const name = source === 'bili' ? '【伴奏】《校准》' : q;
        return reply({tracks:[{name, artist:'测试',duration:4,source,id:q.includes('伴奏')?'10':'20'}],total:1});
      }
      if (t === 'ktv.lyric') return reply({lyric:id==='10'?'[00:00]纯音乐，请欣赏':'[00:00]测试一\n[00:02]测试二'});
      if (t === 'pick') calls.push(['unexpected pick']);
      backend.send(raw);
    });
  });
  await page.goto('/room/' + id);
  const button = name => page.getByRole('button', {name,exact:true});
  const query = page.getByLabel('搜索关键词');
  await button('KTV').click();
  for (const source of ['wy','bili']) {
    await button('搜索伴奏').click();
    if (source === 'bili') await button('哔哩哔哩').click();
    await query.fill('校准');
    await button('搜索').click();
    await button('选用').click();
    await expect(page.getByText('歌词 · 校准 · 测试')).toBeVisible();
    expect(played).toContain(source);
    await button('更换歌词').click();
    await expect(query).toHaveValue('校准');
    await query.fill('校准新版');
    await button('搜索').click();
    await button('选用').click();
    await expect(page.getByText('歌词 · 校准新版 · 测试')).toBeVisible();
    await button('清空').click();
    await expect(button('更换歌词')).toHaveCount(0);
  }
  expect(calls).toEqual(['wy','bili'].flatMap(s=>[[s,'校准 伴奏'],['wy','校准'],['wy','校准新版']]));
});

test('KTV 分包丢失时保留播放器，刷新后可以正常加入', async ({ page, context, request }) => {
  test.skip(!process.env.E2E_KTV, '设置 E2E_KTV=1 使用测试语音凭据');
  await returningListener(context);
  const { id } = await (await request.post('/api/rooms', { data: { name: '跨版本加载 ' + Date.now() } })).json();
  const entries = [];
  page.on('websocket', ws => ws.on('framesent', ({ payload }) => {
    if (String(payload).includes('"ktv.enter"')) entries.push(payload);
  }));
  await page.route('**/KtvStage.vue*', r => r.fulfill({
    contentType: 'text/html', body: '<!doctype html><title>outdated</title>',
  }), { times: 1 });
  await page.goto('/room/' + id);
  const entry = page.getByRole('button', { name: 'KTV', exact: true });
  await entry.click();
  await expect(page.getByRole('alert')).toContainText('KTV 加载失败');
  await expect(page.getByRole('button', { name: '沉浸模式' })).toBeVisible();
  await expect(entry).toBeEnabled();
  expect(entries).toHaveLength(0);
  await page.getByRole('button', { name: '刷新页面' }).click();
  await expect(page.getByRole('alert')).toHaveCount(0);
  await entry.click();
  await expect(page.getByRole('button', { name: '我要排麦' })).toBeVisible();
  expect(entries).toHaveLength(1);
  await page.getByRole('button', { name: '退出 KTV' }).click();
});

test('后台切换 KTV 即时同步到已连接房间并保留开关状态', async ({ page, context, request }) => {
  test.skip(!process.env.E2E_KTV, '设置 E2E_KTV=1 使用测试语音凭据');
  await returningListener(context);
  const { id } = await (await request.post('/api/rooms', { data: { name: '开关测试 ' + Date.now() } })).json();
  await page.goto('/room/' + id);
  const entry = page.getByRole('button', { name: 'KTV', exact: true });
  await entry.click();
  await page.getByRole('button', { name: '我要排麦' }).click();
  await expect(page.getByText('轮到你了')).toBeVisible();
  const admin = await context.newPage();
  await admin.setViewportSize({ width: 360, height: 780 });
  await admin.goto('/admin');
  await admin.locator('.gate-form input').fill('test-room-owner');
  await admin.getByRole('button', { name: '登录管理后台' }).click();
  const toggle = admin.getByRole('switch', { name: '房间 KTV' });
  await expect(toggle).toBeChecked();
  admin.once('dialog', d => d.dismiss());
  await toggle.click();
  await expect(toggle).toBeChecked();
  admin.once('dialog', d => d.accept());
  await toggle.click();
  await expect(toggle).not.toBeChecked();
  await expect(page.getByRole('button', { name: '沉浸模式' })).toBeVisible();
  await expect(entry).toHaveCount(0);
  await admin.reload();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  await toggle.click();
  await expect(entry).toBeVisible();
  await entry.click();
  await expect(page.getByRole('button', { name: '我要排麦' })).toBeVisible();
  await admin.close();
});

test('KTV 排麦不主动开麦，拒绝麦克风权限后可退出并回到普通房间', async ({ page, context, request }) => {
  await returningListener(context);
  await page.setViewportSize({ width: 360, height: 740 });
  await page.addInitScript(() => {
    window.micCalls = 0;
    navigator.mediaDevices.getUserMedia = async () => {
      window.micCalls++;
      throw new DOMException('denied', 'NotAllowedError');
    };
  });
  const created = await request.post('/api/rooms', { data: { name: 'KTV test ' + Date.now() } });
  const { id } = await created.json();
  const calls = [];
  await page.routeWebSocket(/.*/, socket => {
    const backend = socket.connectToServer();
    let self;
    backend.onMessage(raw => {
      const msg = JSON.parse(raw);
      if (msg.t === 'hello') {
        self = msg.self;
        msg.ktv = true;
      }
      socket.send(JSON.stringify(msg));
    });
    socket.onMessage(raw => {
      const { t, req } = JSON.parse(raw);
      if (!t.startsWith('ktv.')) return backend.send(raw);
      calls.push(t);
      const joined = t !== 'ktv.leave';
      socket.send(JSON.stringify({
        t: 'ktv.state', active: joined, joined, count: 1,
        line: t === 'ktv.wait' ? [{ id: self.session, nick: self.nick }] : [],
        deadline: Date.now() + 180000,
      }));
      socket.send(JSON.stringify({ t: 'ok', req }));
    });
  });
  await page.goto('/room/' + id);
  const button = name => page.getByRole('button', { name, exact: true });
  await button('KTV').click();
  await button('我要排麦').click();
  await expect(page.getByText('轮到你了')).toBeVisible();
  await expect(button('结束 KTV')).toHaveCount(0);
  expect(await page.evaluate(() => window.micCalls)).toBe(0);
  await button('开麦演唱').click();
  await expect(page.getByRole('alert')).toContainText('麦克风不可用');
  expect(await page.evaluate(() => window.micCalls)).toBe(1);
  await button('退出 KTV').click();
  await expect(button('KTV')).toBeVisible();
  await expect(button('沉浸模式')).toBeVisible();
  expect(calls).toEqual(['ktv.enter', 'ktv.wait', 'ktv.leave']);
});
