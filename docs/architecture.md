# 茶与金平糖 · 架构契约 v1

> 本站是「一起听歌吧 / Jusic」的彻底重写：Go 单二进制后端 + Vue3 SPA 前端。
> **不再依赖** Java jar、Docker、SockJS/STOMP、Node 音乐服务。
> 本文件是前后端共同遵守的接口契约，改动必须先改这里。

## 0. 仓库布局

```
music/
├─ web/                     Vue3 + TS + Vite 前端（唯一真源）
│  └─ dist/                 vite build 产物（gitignore）
├─ server/                  Go 后端（module github.com/hakrelin/music）
│  ├─ cmd/musicd/main.go    入口
│  ├─ internal/
│  │  ├─ config/            JSON 配置 + env 覆盖
│  │  ├─ model/             Track/Room/Message 等共享类型
│  │  ├─ provider/          音乐源接口 + registry
│  │  │  ├─ netease/        网易云原生实现（weapi，纯标准库）
│  │  │  └─ demo/           本地演示数据 + 程序合成音频
│  │  ├─ hub/               房间状态机、WS 会话、时钟推进、电台 DJ
│  │  ├─ httpapi/           HTTP 路由 + WS 升级 + 静态资源
│  │  └─ webui/             //go:embed dist  （构建前由脚本从 web/dist 拷入）
│  ├─ config.example.json
│  └─ config.local.json     gitignore，放 cookie
├─ deploy/                   systemd unit、nginx 示例、构建脚本（无 Docker）
├─ docs/                     架构与协议
├─ ui/ plus/ bot/            旧版实现，仅作参考，不再部署
└─ README.md
```

构建链：
1. `npm --prefix web run build` → `web/dist`
2. `node scripts/copy-dist.mjs` → `server/internal/webui/dist`
3. `go build -o bin/musicd ./server/cmd/musicd`

一条命令：`make build`（Windows 另给 `build.ps1`）。

## 1. 产品语义

- **房间**是唯一的收听单元：有人进房即开始同步播放，所有人听同一首、进度一致。
- **队列模型**：`queue[0]` 就是当前播放曲目，`startedAt` 是该曲目开始播放的服务器时间（毫秒）。
  新歌点进来追加到队尾；管理员可置顶 / 删除 / 清空。
- **播放推进由服务器负责**：按曲目时长 + `startedAt` 定时切下一首并广播，客户端只做时钟对齐与音频播放。
- **电台房**：房间带 `radio=true` 时，队列不足 3 首自动从 `defaultPlaylists` 补到 8 首（服务器侧 DJ，替代旧的常驻 bot）。
- **内置房间**：配置里声明的电台房（默认「东方电台」）在服务器启动时保证存在，空房不回收。
- **普通房间**：主动创建；房主离开后空置 10 分钟回收。
- **权限**：`root` / `admin` 两级口令，服务端校验，按 WS 会话授予。普通用户可点歌、聊天、投票切歌。

## 2. 数据模型（JSON 字段名前后端一致）

```jsonc
// Track —— 队列项就是 Track
{
  "id": "1901371647",
  "source": "wy",            // wy | demo（v1 只有这两种；qq/mg 预留）
  "name": "夜雀の歌声",
  "artist": "上海アリス幻樂団",
  "album": "東方永夜抄",
  "cover": "https://p1.music.126.net/....jpg",  // 可为空串
  "duration": 245,           // 秒
  "fee": 0,                  // 0 免费 / 1 VIP / 4 付费 / 8 低音质可播；前端据此显示标记
  "url": "",                 // 服务端解析后填充，客户端不要缓存
  "nick": "游客1024",         // 点歌人（服务端填）
  "likes": 0,
  "lyric": ""                // 仅当前播放的曲目带 LRC 原文；snapshot/current 里出现
}
```

```jsonc
// Playlist（歌单搜索结果 / 导入结果）
{ "id": "2416955681", "name": "东方Project-原曲", "cover": "...", "creator": "xxx", "count": 1398 }
```

```jsonc
// Room（房间列表里给前端的公开信息）
{
  "id": "r_xxxxx",
  "name": "东方电台",
  "desc": "24 小时东方 Project，不间断",
  "radio": true,
  "needPwd": false,
  "online": 3,
  "builtin": true,
  "now": { "name": "...", "artist": "...", "cover": "..." }   // 可空
}
```

```jsonc
// ChatMsg
{ "type": "chat" | "notice" | "system", "nick": "游客1024", "content": "…",
  "images": ["https://…"], "ts": 1762339200000, "session": "s_ab12" }
```

## 3. HTTP API（前缀 `/api`，全部 JSON，UTF-8）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/healthz` | `{ok, version, provider, rooms}` |
| GET | `/api/config` | `{site:{name, tagline}, sources:[{id,label}], radioPresets:[{id,label,playlists}]}` |
| GET | `/api/rooms` | `{rooms:[Room]}`（按内置/电台/在线排序） |
| POST | `/api/rooms` | body `{name, desc, needPwd, password}` → `{id}`；校验：name 1–33 字，desc ≤133 |
| POST | `/api/rooms/{id}/auth` | body `{password}` → `{ok:true}`；错误 403 |
| GET | `/api/demo/audio/{id}.wav` | 仅 demo provider：程序合成音频（见 §7） |
| GET | `/api/stickers` | `{items:[{id,name,mime,size,created,builtin?}]}`，内置表情排最前、其余按导入时间倒序；空库返回 `[]` |
| GET | `/api/stickers/{id}` | 直接返回图片字节（`Cache-Control: immutable`），未知 ID 404 |
| POST | `/api/stickers` | 导入表情包：裸图片字节（`Content-Type: image/*`，`?name=` 可选）或 `multipart/form-data` 的 `file` 字段；≤2MB，类型以服务端嗅探为准（PNG/JPEG/GIF/WebP），返回 `{ok, item, url}` |
| DELETE | `/api/stickers/{id}` | 删除表情包，需要管理后台会话（`rootPassword` 登录后的 Cookie）；内置表情返回 409 `builtin` |

错误统一：`{"error":{"code":"room_not_found","message":"房间不存在"}}` + 合适状态码。
密码类错误不区分「无此房/密码错」，避免枚举。

## 4. WebSocket 协议

入口：`GET /api/ws?room={roomId}&nick={nick}`（nick 可省略）。升级后 10 秒内必须发 `hello`，否则断开。
帧格式：单个 JSON 对象，字段 `t` 为类型。心跳：客户端每 20s 发 `{"t":"ping"}`，服务器回 `{"t":"pong","now":<serverMs>}`。

### 4.1 客户端 → 服务器

```jsonc
{"t":"hello","nick":"游客1024","pwd":"房间密码或空"}
{"t":"nick.set","nick":"新昵称","req":"r1"}                        // 原连接改名，返回 {t:"nick.set",req,nick}，变更后广播 presence
{"t":"ping"}
{"t":"chat","content":"晚上好"}
{"t":"chat","sticker":"3f9c2a7b5d1e0c44"}                            // 发一张表情包：服务端按 ID 校验后把 URL 写进消息
{"t":"pick","id":"1901371647","source":"wy","name":"夜雀の歌声"}   // 有 id 用 id，无 id 走搜索点歌
{"t":"search","req":"q1","q":"东方","source":"wy","page":1,"size":10}
{"t":"playlist.search","req":"q2","q":"东方","page":1,"size":10}
{"t":"playlist.get","req":"q3","id":"2416955681"}
{"t":"user.playlists","req":"q4","uid":"12345"}                    // 只读，用于「按用户 ID 导入」
{"t":"queue.remove","id":"1901371647"}                             // admin/root 或点歌人本人
{"t":"queue.top","id":"1901371647"}                                // admin/root
{"t":"queue.clear"}                                                // admin/root
{"t":"skip.vote"}                                                  // 所有人；达阈值切歌
{"t":"auth","role":"root","password":"…"}
{"t":"radio.load","preset":"touhou"}                               // 把预设歌单装进 defaultPlaylists 并补队
{"t":"next"}                                                       // admin/root 强切
{"t":"mode","loop":true,"random":false,"radio":true}               // admin/root，缺省字段不改
{"t":"ban","choose":true,"switch":false}                           // admin/root，禁止点歌/投票切歌，缺省字段不改
{"t":"goodmode","on":true}                                         // admin/root，点赞模式
{"t":"volume","value":80}                                          // admin/root，值 0–100
{"t":"good","id":"1901371647"}                                     // 点赞
{"t":"chat.black","session":"s_ab12"}                              // admin/root
{"t":"chat.unblack","session":"s_ab12"}                            // admin/root
```

### 4.2 服务器 → 客户端

连接成功后按序发送：`hello` → `state` → `snapshot`。

```jsonc
{"t":"hello","now":1762339200000,"self":{"session":"s_7f3a","nick":"游客1024","role":"user"},
 "room":{"id":"r_x","name":"东方电台","radio":true,"needPwd":false}}
{"t":"state","loop":true,"random":true,"radio":true,"goodMode":false,
 "banChoose":false,"banSwitch":false,"volume":80}
{"t":"snapshot","online":3,"queue":["…Track…"],"startedAt":1762339190000,"likes":{"id":2},
 "chat":[["ChatMsg…"]]}
{"t":"presence","online":4}
{"t":"queue","queue":["…Track…"]}                    // 队列任何变化都整包重发
{"t":"current","track":{…Track…},"startedAt":1762339190000}
{"t":"chat","msg":{…ChatMsg…}}                        // 表情消息：content=""，images=["/api/stickers/<id>"]，前端按贴图渲染
{"t":"notice","content":"东方电台 已开始播放","level":"info"}
{"t":"search","req":"q1","tracks":["…Track…"],"total":280}
{"t":"playlist.search","req":"q2","playlists":["…Playlist…"],"total":12}
{"t":"playlist.get","req":"q3","playlist":{…Playlist…},"tracks":["…Track…"]}
{"t":"user.playlists","req":"q4","playlists":["…Playlist…"]}
{"t":"auth","role":"root","ok":true,"message":"房主认证成功"}
{"t":"error","code":"bad_password","message":"口令不对","req":"q1"}   // req 可省略
```

约定：
- 队列/当前播放/在线人数的任何变化都必须广播；`current` 与 `queue` 一起变化时先 `current` 后 `queue` 或反之都可，前端以最后一条为准。
- 服务器时间基准：`hello.now` / `pong.now` 用于估算客户端时钟偏移。
- 断线重连：客户端带 `room` 重新连，服务器补发 `hello/state/snapshot`，前端无缝恢复。
- 昵称持久化在客户端 localStorage（`yue.nick`），连接时通过 `hello.nick` 带上。服务器做 1–16 字裁剪与去重后缀。房间内改名保留会话、角色、投票和播放状态。聊天与点歌保留当时的署名，普通用户删歌按点歌会话校验。

## 5. 音乐源 Provider 接口（Go）

```go
package provider

type Track struct { /* 见 §2；URL 由 Resolve 填充 */ }

type Provider interface {
    Name() string
    Search(ctx context.Context, q string, page, size int) ([]Track, int, error)
    Playlist(ctx context.Context, id string) (Playlist, []Track, error)
    UserPlaylists(ctx context.Context, uid string) ([]Playlist, error)
    Resolve(ctx context.Context, src *Track) error   // 填 URL（+ 必要时 cover/lyric）
    Lyric(ctx context.Context, id string) (string, error)
}
```

- 注册表按 `source` 前缀路由（`wy` → netease，`demo` → demo）。
- 服务器对 `Resolve` 结果做进程内 LRU 缓存（URL 有效期短，缓存 ≤ 5 分钟）。
- `Resolve` 失败：跳过该曲目并广播 notice，不阻塞队列。
- 搜索/歌单结果里的 Track **不带 URL**，点歌或开始播放时才解析（省请求）。
- 网易云实现：纯标准库 weapi（AES-128-CBC + RSA），cookie 来自配置；无 cookie 时仍可搜索，URL 可能低码率/试听。

## 6. 配置

`server/config.example.json`（提交）；`server/config.local.json`（gitignore）覆盖同名键；env 覆盖两者（`MUSIC_HTTP_ADDR`、`MUSIC_NETEASE_COOKIE`、`MUSIC_DATA_DIR`…）。

```jsonc
{
  "httpAddr": ":8080",
  "provider": "auto",              // auto: 有 cookie 用 wy，否则 demo
  "neteaseCookie": "",
  "bilibili": { "enabled": true, "useLogin": true, "cookie": "" },
  "kugou": { "enabled": true },          // 酷狗不需要 cookie，只有开关
  "site": { "name": "茶与金平糖", "tagline": "和大家一起听歌" },
  "rootPassword": "654321",
  "adminPassword": "123456",
  "radioRooms": [
    { "name": "东方电台", "desc": "24 小时东方 Project，不间断",
      "playlists": ["2416955681","406607901","977204775","434256234","829520066","2824632945"] }
  ],
  "roomIdleMinutes": 10,
  "voteSkipRatio": 0.3,
  "logLevel": "info"
}
```

安全：示例配置里的口令必须改；`config.local.json` 与带 cookie 的文件永不入库。

## 7. Demo provider（本地无 cookie 也能完整跑）

- 内置约 24 首虚构曲目（中文名，标注 demo），封面用 `/assets/demo/cover-N.svg`（前端静态或后端生成渐变 SVG，二选一，后端生成更省事）。
- 音频：`/api/demo/audio/{id}.wav` 由服务器**实时合成**（44.1kHz 16bit 单声道，30–45s 柔和和弦垫 + 轻微噪声），不同 id 不同调式，够验证播放/切歌/同步。
- Demo 下 `playlist.get` 返回内置「东方电台（演示）」歌单；`radio.load` 直接用 demo 队列。
- 目的：任何人 `go run` 起来就能看完整 UI 与播放逻辑；真实部署换成 wy。

## 8. 前端（web/）

- 栈：Vue 3 + TypeScript + Vite + Pinia + vue-router。**不引入 UI 组件库**，组件自写，样式手写 CSS（设计 token 见 `web/src/styles/tokens.css`）。
- 路由：`/` 大厅、`/room/:id` 房间、`/about` 说明（可选）。
- 状态：`stores/room.ts`（WS 连接、快照、队列）、`stores/player.ts`（音频元素、进度、音量、歌词索引）、`stores/ui.ts`（弹窗/toast）。
- WS 客户端：`api/ws.ts` 负责重连（指数退避 0.5s→8s）、心跳、请求-响应（req id ↔ Promise）。
- 音频播放：`<audio>` 单例，`player.ts` 统一控制；同步逻辑 = 服务器 `startedAt` + 本机时钟偏移；偏差 > 1.5s 时 seek。
- 设计：深绿/米白/浅茶绿，宋体大标题，留白，细线；房间页是「夜间」暗色变体。首屏插画位：`web/src/components/hero/HeroScene.vue`（当前 SVG 夜景，用户提供插画后换成 `<img>`，布局不变）。
- 响应式：≥1100 双栏，≤760 单栏；键盘可访问；`prefers-reduced-motion` 降级。

## 9. 部署（无 Docker）

```
/usr/local/bin/musicd
/etc/musicd/config.json        # 含 cookie，chmod 600
musicd.service                 # systemd，User=musicd，WorkingDirectory=/var/lib/musicd
nginx: server_name → proxy_pass http://127.0.0.1:8080;  # 含 WS Upgrade
```

nginx 关键片段（WebSocket 必须）：
```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_read_timeout 3600s;
}
```

## 10. 验收清单

- [ ] `make build` 产出单个 `bin/musicd`，无网络依赖即可启动（demo 模式）。
- [ ] 浏览器开 `/` 能看到大厅、开房、进房；进房 3 秒内出画面。
- [ ] 两个浏览器进同一房间：一方点歌，两方队列一致；刷新后进度对齐（偏差 ≤1.5s）。
- [ ] 歌切完自动下一首；投票切歌达阈值切歌。
- [ ] 聊天、昵称、在线人数实时；root 口令后可置顶/删除/清空/切歌。
- [ ] 搜索 → 点歌全链路（wy 无 cookie 也不崩；demo 完整可播）。
- [ ] 东方电台房间空置不回收，队列自动补。
- [ ] 移动端 390px 布局正常；桌面 1440px 无横向滚动。
- [ ] 页面无 console error；首屏 LCP 资源 < 1MB（不含音频/封面）。

## 点歌反馈、独立房主与投票删除（2026-11-07）

- 带 `req` 的成功写操作返回 `{t:"ok",req,message}`；失败仍为 `error`。点歌界面等待服务端入队确认后提示成功，保留歌曲时长、歌手和封面；批量点歌按确认结果计数，遇错停止。
- `user.search {q,page,size}` 返回 `{t:"user.search",req,users:[{id,nick,avatar}],total}`；用户选择账号后通过 `user.playlists {uid}` 打开公开歌单，再通过 `playlist.get` 选择单曲。同名用户由 ID 区分。
- 创建房间可传 `ownerPassword`（1–64 字；留空时随机生成）。创建响应额外返回 `ownerPassword`，只返回给创建者，公开房间列表、快照均不包含它。创建者标签页在 sessionStorage 保存本房管理密码并自动认证。房间为内存状态，随空置回收或服务重启消失。
- `auth {role:"root",password}` 接受本房管理密码或服务器 root 口令。服务器 admin 口令保持原有权限。普通房间的 root 可用 `room.password {password}` 修改本房管理密码；内置电台拒绝此操作。改密后现有已认证连接保持权限，新认证使用新密码；服务器配置不变。
- 每个队列项带唯一 `queueId`；同歌多次入队也各自计票。`queue.remove.vote {id:<queueId>}` 对待播项投票，同一连接限一票，达到 `ceil(在线人数 × voteSkipRatio)` 即删除。广播中的待播项含 `removeVotes/removeNeed`。当前歌曲继续使用 `skip.vote`；禁切歌同时禁止普通听众投票删除。
- 删除/清空/开始播放后丢弃该项删除票，断线时移除对应连接的票。人数变化更新阈值，在下次有效投票时判断通过。
- 播放器在用户希望播放但超过 12 秒无进度时重载音源，沿用等价 CDN 重试，最多自动恢复两次；手动暂停和浏览器禁止自动播放时不触发。单个客户端的卡顿不自动切换整个房间。周期同步仅向已缓冲位置纠偏；重新载入和手动恢复允许强制对齐。

## 提前准备、歌词补发与播放地址刷新

- `snapshot.next` 为已经解析好的下一首 Track 或 null。它不并入正式队列；正式队列仍仅当前曲目带 URL。
- 服务端 `prepare {track: Track|null}` 通知候选准备或撤销，Track 包含唯一 queueId 与 URL。随机候选与实际推进共用同一个选择；过期后台结果通过 generation 丢弃。准备失败退避 5 秒，已准备地址约 2 分钟刷新。
- 服务端 `lyric {queueId,startedAt,lyric,lyricTrans}` 异步补歌词，不发送新 current、不重新加载音频。
- 客户端 `media.refresh {req,id:<queueId>,failedUrl,lower}`；返回 `{t:"media.refresh",req,track}`。failedUrl 仅用于有条件淘汰相同缓存地址，不作为服务器请求目标；lower=true 请求 128k（provider 支持时）。当前或下一首以外的 ID 拒绝，成功结果只发给请求者，不改全房队列/时间轴。
- 取址缓存按 source/id/音质分开，并发请求合并。当前播放失败不自动全房跳歌。前端离房释放备用媒体，暂停或换歌使旧的恢复请求失效。

## B 站纯音频音源、独立密钥配置与管理后台（2026-11-22）

- 新增 B 站音乐源 `server/internal/provider/bilibili`（`source = "bili"`）：支持 WBI 签名视频搜索及直接 BV/AV/分 P 链接解析；播放仅抽取 DASH 纯音频流（`fnval=16`，`dash.audio` AAC 30280/30232/30216），不拉取视频流；默认启用登录态（`useLogin=true`）并校验显式 Cookie（`SESSDATA`）。
- B 站播放地址统一走同源 `/api/stream/{id}?source=bili`：优先 302 到对象存储已缓存音频（`audio/bili/{id}.m4a`，`audio/mp4`），未命中时携带 `Referer: https://www.bilibili.com/` 与 `Range` 透传纯音频流并后台异步预热。
- 新增独立密钥配置文件（`server/secrets.example.json`，运行时默认 `<dataDir>/secrets.json` 或 `server/secrets.local.json`，权限 `0600`），统一管理超管/管理员口令、网易云与 B 站显式 Cookie、多吉云对象存储账号及自定义 `keys` 字典，向后兼容既有 `config.json`。
- 房间主播放区封面默认改为无大封面（`coverVisible` 默认 `false`，用户可手动切换并持久化，底栏和队列缩略图保持不变）。
- 新增 `/admin` 管理员后台与 `/api/admin/**` 接口：以专用 `rootPassword` 认证（常量时间比较、IP 登录限流、`HttpOnly; SameSite=Strict` 会话 Cookie），支持网易云与 B 站纯标准库二维码扫码登录（`server/internal/qrcode`）、显式 Cookie 配置、对象存储与自定义 Key 配置及口令修改，落盘并热生效。

## 酷狗音乐音源（2026-12-06）

- 新增 `server/internal/provider/kugou`（`source = "kg"`）：走酷狗移动端公开接口，无需登录。搜索 `mobilecdn.kugou.com/api/v3/search/song`（`page` / `pagesize`，返回 `total` 与 `hash` / `320hash` / `album_id` / `duration`），取址 `m.kugou.com/app/i/getSongInfo.php?cmd=playInfo&hash=…`（通常 128k mp3，地址带时效），歌词 `krcs.kugou.com/search` → `lyrics.kugou.com/download`（base64 LRC，去 BOM）。封面用 `imge.kugou.com/stdmusic/480/{album_id}.jpg`。
- 能力边界：只实现「搜索 + 取址 + 歌词 + TrackDetail」，`Playlist` / `UserPlaylists` 明确返回错误（电台只用主音源，不受影响）。
- 配置：`kugou.enabled`（默认 `true`）或环境变量 `MUSIC_KUGOU_ENABLED`；`/api/config` 的 `sources` 增加 `{id:"kg", label:"酷狗音乐"}`，前端点歌面板自动多出「酷狗音乐」切换项，无需前端改动。

### 酷狗码率与账号的关系（2026-12-06 实测）

- 搜索接口会同时返回 `hash`（128k）与 `320hash`。provider 在内存里维护「128k hash → 320k hash」映射（上限 5000 条），`Resolve` 时优先用 320k hash 走 `trackercdn.kugou.com/i/v2/?key=md5(hash+"kgcloudv2")&br=hq`。
- **免费曲目（`pay_type=0`）**：tracker 直接给 320k mp3，不需要任何账号。实测同一首 214s 的歌，320k 8,585,970 B（≈320kbps）vs 128k 3,434,414 B（≈128kbps）。
- **付费/会员曲目（`pay_type≠0`，`privilege` 高）**：tracker 返回 `status=2` 且无 url，说明这类高码率需要酷狗会员；provider 自动回落 `getSongInfo` 的 128k 地址，播放不受影响。
- 网页端 `wwwapi.kugou.com/yy/index.php?r=play/getdata` 目前返回 `err_code=30020`，需要额外签名参数（不只是登录），因此没有采用。

### 酷狗 VIP 账号对码率的实际作用（2026-12-06 实测）

用普通 VIP 账号扫码登录（userId 591535521）后，对比同一批曲目在「带 token」与「匿名」下
tracker v2（`br=hq` + 320k hash）的结果：

| 曲目 | 无 token | 带 VIP token |
|---|---|---|
| 千山万水 / 简单爱 / Love Story / Sparks Fly（等） | 320k | 320k（没变） |
| 天涯过客 / Welcome To New York / Style | `status=2` 无地址 | `status=2` 无地址（没变） |

结论：
- tracker v2 这条链路**不校验账号等级**，320k 与是否 VIP 无关，只跟曲目版权/付费类型有关；
- `status=2` 的那批是版权受限或付费数字专辑，普通 VIP 也拿不到（需要购买专辑/更高档会员）；
- 因此 provider 的策略不变：免费曲目用 tracker 取 320k，拿不到就回落 `getSongInfo` 的 128k；
- 扫码登录得到的 token/userid/mid 仍保留在 secrets 里（对 `plist` 等需要身份的新接口可能有帮助，
  对 tracker 无影响），随时可在 `/admin` 清空。

### 酷狗登录态取址：/v5/url（2026-12-06）

匿名接口（`trackercdn/i/v2`、`getSongInfo`）只放行免费曲目；付费与 `privilege=10` 的受限曲目
必须带登录态走 gateway 的 `/v5/url`：

```
GET https://gateway.kugou.com/v5/url
    ?album_id=0&area_code=1&hash=<hash>&ssa_flag=is_fromtrack&version=11430
    &page_id=151369488&quality=320&album_audio_id=0&behavior=play&pid=2&cmd=26
    &pidversion=3001&IsFreePart=0&ppage_id=463467626,350369493,788954147
    &cdnBackup=1&module=&clientver=11430&clienttime=<秒>
    &dfid=-&mid=<设备>&uuid=-&appid=1005&token=<token>&userid=<uid>
    &key=md5(hash + 57ae12eb6890223e355ccfcb74edf70d + 1005 + mid + userid)
    &signature=md5(OIlwieks28dk2k092lksi2UIkp + 排序后的 k=v + SALT)
请求头：x-router: trackercdn.kugou.com、mid、dfid、Cookie: token=…; userid=…
```

实测（音乐包账号，userId 591535521）：

| 曲目 | 匿名 tracker/playInfo | 带登录态 /v5/url |
|---|---|---|
| 演员（privilege=10） | 两处都返回空 | 128k 4.0MB / **320k 10.45MB** / flac 28.5MB，均为整首 |
| 后来、漠河舞厅 | 空 | 有地址 |
| 免费曲目 | 320k | 同样可用 |

要点：
- `album_id` 传 0 也能取到；只要 hash 与登录态；
- `key` 必须用**标准版** signKey 盐（`57ae12eb…`），用概念版盐会返回 `31833`；
- 无 token 返回 `illegal key`（`error_code=35104`）；
- provider 的 `Resolve` 现在顺序为：登录态 `/v5/url`（按 `kugou.quality`，默认 320，再降 320→128）→ tracker 320k → `getSongInfo` 128k。
- 配置项：`kugou.quality`（`128`/`320`/`flac`）或环境变量 `MUSIC_KUGOU_QUALITY`。

### 导入歌单的付费标记与预检（2026-12-06）

- 曲目统一带 `fee`：`0` 免费 / `1` 会员曲 / `4` 付费专辑。酷狗侧按 `PayType`、`Price` 判定，
  **不用 `Privilege`**——酷狗对免费曲也常给 `privilege=10`（精选集里的东方同人即如此），
  用它判 VIP 会把整张免费歌单标成会员曲。
- 前端：搜索结果、歌单曲目列表、播放队列都会显示「VIP」（金色）与「付费」（朱红）标记；
  歌单分页行会显示「其中付费 N 首」。
- 「前 20 首加入队列」改为：先跳过 `fee=4` 的付费专辑，再逐首走新 WS 消息 `track.check`
  预检能否取到地址，失败直接跳过，最后提示「已加入 X 首，跳过 Y 首付费专辑、Z 首无法播放」。
- 新增 WS 消息：`{t:"track.check", req, id, source}` → `{t:"track.check", req, ok, reason}`；
  服务端只做一次 resolve（不写缓存、不动队列），由 `hub.checkTrack` 实现。
