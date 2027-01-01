import { test, expect } from '@playwright/test';
import { returningListener } from './returning-listener.mjs';
import { destination } from '../src/utils/trackLinks.ts';

const track = { source:'wy', id:'123', name:'测试曲', artist:'A/B/乙', album:'测试专辑', albumId:'42',
  artists:[{name:'A/B',id:'777'}, {name:'乙',id:'888'}], duration:120, queueId:'1', nick:'听众', url:'' };

test('主页只使用平台域名与合法 ID，保留 B 站分 P 和收藏夹', () => {
  const bili = {...track, source:'bili',id:'BV1xx411c7mD_p3',albumId:'ml1234'};
  expect(destination(bili,'name').web).toBe('https://www.bilibili.com/video/BV1xx411c7mD/?p=3');
  expect(destination(bili,'artist',track.artists[1]).web).toBe('https://space.bilibili.com/888');
  expect(destination(bili,'album').web).toBe('https://www.bilibili.com/list/ml1234');
  const kg = {...track, source:'kg', id:'a'.repeat(32)};
  expect(destination(kg,'name').web).toContain('hash='+'A'.repeat(32)+'&album_id=42');
  expect(destination(kg,'artist',track.artists[0]).web).toContain('/singer/home/777.html');
  expect(destination(kg,'album').web).toContain('/album/single/42.html');
  expect(destination({...track,source:'demo'},'name')).toBeUndefined();
  expect(destination({...track,id:'javascript:alert(1)'},'name').app).toBeUndefined();
  const search=destination({...track,albumId:'',album:'A&B#专辑'},'album');
  expect(search.web).toContain('s=A%26B%23%E4%B8%93%E8%BE%91&type=10');
});

async function openRoom(page,context,current=track) {
  await returningListener(context);
  await page.routeWebSocket(/\/api\/ws\?/,ws => ws.onMessage(raw => {
    if (JSON.parse(raw).t!=='hello')return;
    ws.send(JSON.stringify({t:'hello',self:{nick:'甲',session:'1',role:'user'},room:{name:'测试房间'},now:Date.now()}));
    ws.send(JSON.stringify({t:'snapshot',online:1,queue:[current]}));
  }));
  await page.goto('/room/links');
  await expect(page.locator('.song-info h1 a')).toBeVisible();
}

test('Windows 网易云直达详情页，不唤起停在推荐页的客户端',async({page,context})=>{
  await page.addInitScript(()=>{
    Object.defineProperty(navigator,'userAgent',{value:'Mozilla/5.0 (Windows NT 10.0; Win64; x64)'});
    window.open=()=>{window.triedApp=true;return null};
  });
  await context.route('https://music.163.com/**',r=>r.fulfill({contentType:'text/html',body:'<title>detail</title>'}));
  await openRoom(page,context,{...track,albumId:'84767'});
  for (const [i,path] of ['song?id=123','artist?id=777','artist?id=888','album?id=84767'].entries()) {
    const opened=page.waitForEvent('popup');
    await page.locator('.song-info a').nth(i).click();
    const tab=await opened;
    await expect(tab).toHaveURL('https://music.163.com/'+path);
    expect(await tab.evaluate(()=>window.opener===null)).toBe(true);
    await tab.close();
  }
  expect(await page.evaluate(()=>window.triedApp)).toBeUndefined();
  await expect(page).toHaveURL(/\/room\/links$/);
});

test('正常和沉浸模式的合作歌手可独立跳转，iPhone 客户端未响应时新标签打开网页',async({page,context})=>{
  await page.addInitScript(()=>Object.defineProperty(navigator,'userAgent',{value:'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)'}));
  await openRoom(page,context);
  const links=page.locator('.song-info a');
  await expect(links).toHaveText(['测试曲','A/B','乙','测试专辑']);
  for (const [i,route] of ['song?id=123','artist?id=777','artist?id=888','album?id=42'].entries()){
    await expect(links.nth(i)).toHaveAttribute('href','https://music.163.com/'+route);
    await expect(links.nth(i)).toHaveAttribute('rel','noopener noreferrer');
  }
  await expect(page.locator('.bar-track-info a')).toHaveCount(3);
  await page.getByRole('button',{name:'沉浸模式',exact:true}).click();
  await expect(page.locator('.immersive .artist a')).toHaveCount(2);
  await expect(page.locator('.immersive .album a')).toHaveAttribute('href','https://music.163.com/album?id=42');
  await page.keyboard.press('Escape');
  await page.evaluate(()=>{
    window.open=()=>{
      const doc=document.implementation.createHTMLDocument();
      const save = doc.createElement.bind(doc);
      doc.createElement=tag=>{
        const el=save(tag);
        if(tag==='a')el.click=()=>window.fallbackURL=el.href;
        return el;
      };
      return {document:doc,location:{set href(value){window.appURL=value}},setTimeout:window.setTimeout.bind(window),
        clearTimeout:window.clearTimeout.bind(window),addEventListener:()=>{}};
    };
  });
  await links.nth(1).click();
  expect(await page.evaluate(()=>window.appURL)).toBe('orpheus://artist/777');
  await expect.poll(()=>page.evaluate(()=>window.fallbackURL)).toBe('https://music.163.com/artist?id=777');
  await expect(page).toHaveURL(/\/room\/links$/);
});

test('桌面浏览器没有注册客户端时真实新标签自动回退，不允许网页操控听歌页',async({page,context})=>{
  await openRoom(page,context);
  await page.evaluate(async()=>{
    const {openPreferred}=await import('/src/utils/trackLinks.ts');
    document.querySelector('.song-info h1 a').addEventListener('click',event=>{
      event.stopImmediatePropagation();
      openPreferred(event,{app:'tea-kompeito-test-missing://song/123',web:location.origin+'/test-web-fallback',platform:'测试平台'});
    },true);
  });
  await context.route('**/test-web-fallback', r=>r.fulfill({contentType:'text/html',body:'<title>web fallback</title>'}));
  const opened=context.waitForEvent('page');
  await page.locator('.song-info h1 a').click();
  const popup=await opened;
  await expect(popup).toHaveURL(/test-web-fallback$/,{timeout:6000});
  expect(await popup.evaluate(()=>window.opener===null)).toBe(true);
  await expect(page).toHaveURL(/\/room\/links$/);
  await popup.close();
});

test('Android 手机点击专辑先请求客户端，附带原专辑网页作为回退',async({page,context})=>{
  await page.setViewportSize({width:390,height:844});
  await page.addInitScript(()=>Object.defineProperty(navigator,'userAgent',{value:'Android Chrome/131.0'}));
  await openRoom(page,context);
  await page.evaluate(()=>document.addEventListener('click',e=>{
    if(e.target.tagName==='A'){window.launchURL=e.target.href;e.preventDefault()}
  }));
  const link=page.locator('.song-info small a');
  await link.click();
  const url=await page.evaluate(()=>window.launchURL);
  expect(url).toContain('intent://album/42#Intent;scheme=orpheus;package=com.netease.cloudmusic;');
  expect(url).toContain('S.browser_fallback_url='+encodeURIComponent('https://music.163.com/album?id=42'));
  await expect(link).toHaveAttribute('href','https://music.163.com/album?id=42');
  await expect(page).toHaveURL(/\/room\/links$/);
});
