import { defineStore } from 'pinia';
import { markRaw } from 'vue';
import { RoomSocket } from '@/api/ws';
import { IS_MOCK, mockChat, mockLyric, mockPlaylists, mockRooms, mockTracks } from '@/mock';
import { usePlayerStore } from '@/stores/player';
import { useUiStore } from '@/stores/ui';
import type {
  ChatMsg,
  Member,
  MusicUser,
  Playlist,
  PlaylistSearchResult,
  Role,
  RoomMode,
  SearchResult,
  SelfInfo,
  KtvState,
  ServerMsg,
  Track,
} from '@/types';

const NICK_KEY = 'yue.nick';

function defaultNick(): string {
  const nick = `游客${Math.floor(1000 + Math.random() * 9000)}`;
  try {
    const saved = localStorage.getItem(NICK_KEY);
    if (saved) return saved;
    localStorage.setItem(NICK_KEY, nick);
  } catch {
    // 浏览器禁用存储时仍可用临时昵称进入房间。
  }
  return nick;
}

function wsUrl(roomId: string): string {
  const proto = location.protocol === 'https:' ? 'wss' : 'ws';
  return `${proto}://${location.host}/api/ws?room=${encodeURIComponent(roomId)}`;
}

const defaultMode = (): RoomMode => ({
  loop: false,
  random: false,
  radio: false,
  goodMode: false,
  banChoose: false,
  banSwitch: false,
  volume: 70,
});

export const useRoomStore = defineStore('room', {
  state: () => ({
    roomId: '',
    pwd: '',
    nick: defaultNick(),
    socket: null as RoomSocket | null,
    connected: false,
    joined: false,
    fatal: '',
    mock: IS_MOCK,
    room: null as {
      id: string;
      name: string;
      radio: boolean;
      needPwd: boolean;
      builtin?: boolean;
    } | null,
    self: null as SelfInfo | null,
    online: 0,
    ktvEnabled: false,
    ktv: { active: false } as KtvState,
    members: [] as Member[],
    queue: [] as Track[],
    startedAt: 0,
    clockOffset: 0,
    chat: [] as ChatMsg[],
    mode: defaultMode(),
    votes: 0,
    // 点赞按「这一次排队的条目」记（queueId），不是按曲目 ID：
    // 同一首歌播完重新进队是新的一次，可以再次点赞。
    likedIds: [] as string[],
    voteNeed: 0,
    // 进房看门狗：房间已关闭时及时停下，不再无限重连
    joinWatchdog: 0,
  }),
  getters: {
    current: (s): Track | null => s.queue[0] || null,
    upcoming: (s): Track[] => s.queue.slice(1),
    isRoot: (s) => s.self?.role === 'root',
    isAdmin: (s) => s.self?.role === 'admin' || s.self?.role === 'root',
    roleLabel: (s) =>
      s.self?.role === 'root' ? '房主' : s.self?.role === 'admin' ? '管理员' : '听众',
    serverNow: (s) => Date.now() + s.clockOffset,
  },
  actions: {
    async setNick(nick: string) {
      const clean = Array.from(nick.trim()).slice(0, 16).join('');
      if (!clean) throw new Error('昵称不能为空');
      if (clean === (this.self?.nick ?? this.nick)) return;
      if (this.socket) {
        if (!this.joined || !this.connected) throw new Error('房间正在连接，请稍后再试');
        const socket = this.socket;
        const response = await socket.request({ t: 'nick.set', nick: clean });
        if (this.socket !== socket || !this.self) return;
        if (typeof response.nick !== 'string' || !response.nick) throw new Error('修改昵称失败');
        this.self.nick = response.nick;
      } else if (this.self) {
        this.self.nick = clean;
      }
      // 房间内重名时服务端会加后缀，本地只保存用户选择的昵称。
      this.nick = clean;
      try {
        localStorage.setItem(NICK_KEY, clean);
      } catch {
        useUiStore().warn('昵称已修改，但浏览器无法记住这次修改');
      }
    },
    connect(roomId: string, pwd = '') {
      this.leave();
      usePlayerStore().setRefreshHandler((track, failedUrl, lower) =>
        this.refreshMedia(track, failedUrl, lower),
      );
      usePlayerStore().beginSession(() => {
        if (this.joined && !this.mode.banSwitch) this.voteSkip();
      });
      this.roomId = roomId;
      this.pwd = pwd;
      this.fatal = '';
      if (this.mock) {
        this.applyMock(roomId);
        return;
      }
      const socket = new RoomSocket({
        url: wsUrl(roomId),
        onOpen: () => {
          if (this.socket === socket) this.sendHello();
        },
        onStatus: (connected) => {
          if (this.socket === socket) {
            this.connected = connected;
            if (!connected) this.ktv = { active: false };
          }
        },
        onEvent: (msg) => {
          if (this.socket === socket) this.handleEvent(msg);
        },
      });
      this.socket = markRaw(socket);
      socket.connect();
      // 看门狗：10 秒还没进房，就查一次房间是否还存在。
      // 房间被回收时 WS 升级会 404，前端原本会无限重连（日志里一天几十次），
      // 表现就是页面一直转圈/弹 connection closed。
      window.clearTimeout(this.joinWatchdog);
      this.joinWatchdog = window.setTimeout(async () => {
        if (this.socket !== socket || this.joined || this.fatal) return;
        try {
          const res = await fetch('/api/rooms');
          const list: { id: string }[] = (await res.json()).rooms || [];
          if (!list.some((r) => r.id === roomId)) {
            this.fatal = '这个房间已经关闭了，回大厅重新选一个吧';
            socket.close();
          }
        } catch {
          /* 取不到房间列表多半是网络问题，交给自动重连 */
        }
      }, 10000);
    },
    sendHello() {
      this.socket?.send({ t: 'hello', nick: this.nick, pwd: this.pwd });
    },
    leave() {
      this.ktvEnabled = false;
      this.ktv = { active: false };
      usePlayerStore().endSession();
      usePlayerStore().prepareNext(null);
      usePlayerStore().setRefreshHandler(null);
      window.clearTimeout(this.joinWatchdog);
      this.joinWatchdog = 0;
      this.socket?.close();
      this.socket = null;
      this.connected = false;
      this.joined = false;
      this.room = null;
      this.self = null;
      this.queue = [];
      this.startedAt = 0;
      this.online = 0;
      this.members = [];
      this.chat = [];
      this.mode = defaultMode();
      this.votes = 0;
    },
    async ktvAction(action: string, fields: Record<string, unknown> = {}) {
      if (!this.socket || !this.connected) throw new Error('房间连接已断开');
      return this.socket.request({ ...fields, t: 'ktv.' + action });
    },
    handleEvent(msg: ServerMsg) {
      const ui = useUiStore();
      switch (msg.t) {
        case 'nick.restored':
          if (this.self && typeof msg.nick === 'string') this.self.nick = msg.nick;
          break;
        case 'ktv.enabled':
          this.ktvEnabled = msg.enabled === true;
          if (!this.ktvEnabled) this.ktv = { active: false };
          break;
        case 'ktv.state':
          this.ktv = msg as unknown as KtvState;
          break;
        case 'ktv.time':
          if (this.ktv.joined && this.ktv.stream === msg.stream) {
            this.ktv.position = Number(msg.position);
            this.ktv.lyricShift = Number(msg.lyricShift || 0);
            this.ktv.at = Number(msg.at);
            this.ktv.paused = Boolean(msg.paused);
          }
          break;
        case 'hello': {
          this.ktvEnabled = !!msg.ktv;
          this.ktv = { active: false };
          this.self = msg.self as SelfInfo;
          this.room = msg.room as typeof this.room;
          this.clockOffset = Number(msg.now || Date.now()) - Date.now();
          this.joined = true;
          window.clearTimeout(this.joinWatchdog);
          this.joinWatchdog = 0;
          const ownerPassword = sessionStorage.getItem(`music.owner.${this.roomId}`);
          if (ownerPassword) void this.auth('root', ownerPassword);
          break;
        }
        case 'state': {
          this.mode = {
            loop: Boolean(msg.loop),
            random: Boolean(msg.random),
            radio: Boolean(msg.radio),
            goodMode: Boolean(msg.goodMode),
            banChoose: Boolean(msg.banChoose),
            banSwitch: Boolean(msg.banSwitch),
            volume: Number(msg.volume ?? 70),
          };
          break;
        }
        case 'snapshot': {
          this.queue = (msg.queue as Track[]) || [];
          this.startedAt = Number(msg.startedAt || 0);
          this.members = (msg.members as Member[]) || [];
          this.online = Number(msg.online || 0);
          this.chat = ((msg.chat as ChatMsg[]) || []).slice(-200);
          usePlayerStore().prepareNext((msg.next as Track) || null);
          break;
        }
        case 'presence': {
          this.members = (msg.members as Member[]) || [];
          this.online = Number(msg.online || 0);
          break;
        }
        case 'queue': {
          this.queue = (msg.queue as Track[]) || [];
          // likedIds 存的是 queueId：条目离开队列就摘掉，同一首歌再次进队时可以再赞。
          const present = new Set(this.queue.map((t) => t.queueId).filter(Boolean) as string[]);
          this.likedIds = this.likedIds.filter((id) => present.has(id));
          break;
        }
        case 'current': {
          const track = msg.track as Track;
          const prev = this.queue[0];
          this.startedAt = Number(msg.startedAt || 0);
          if (!track) {
            this.queue = [];
            break;
          }
          const same = (t: Track) =>
            track.queueId ? t.queueId === track.queueId : t.id === track.id;
          this.queue =
            prev && same(prev)
              ? [{ ...prev, ...track }, ...this.queue.slice(1)]
              : [track, ...this.queue.filter((t) => !same(t))];
          break;
        }
        case 'prepare': {
          if (!this.ktv.joined) usePlayerStore().prepareNext((msg.track as Track) || null);
          break;
        }
        case 'lyric': {
          const track = this.current;
          if (track && track.queueId === msg.queueId && this.startedAt === Number(msg.startedAt)) {
            track.lyric = String(msg.lyric || '');
            track.lyricTrans = String(msg.lyricTrans || '');
          }
          break;
        }
        case 'chat': {
          const chat = msg.msg as ChatMsg;
          if (!chat) break;
          this.pushChat(chat);
          break;
        }
        case 'notice': {
          this.pushChat({
            type: 'notice',
            nick: '',
            content: String(msg.content || ''),
            ts: Date.now(),
          });
          break;
        }
        case 'auth': {
          if (this.self && msg.ok) {
            this.self.role = String(msg.role) as Role;
            ui.ok(String(msg.message || '认证成功'));
          } else {
            ui.warn(String(msg.message || '认证失败'));
          }
          break;
        }
        case 'vote': {
          this.votes = Number(msg.votes || 0);
          this.voteNeed = Number(msg.need || 0);
          if (msg.message) ui.toast(String(msg.message));
          break;
        }
        case 'error': {
          if (!this.joined) {
            this.fatal = String(msg.message || '进不去这间房');
          } else {
            ui.error(String(msg.message || '操作失败'));
          }
          break;
        }
        default:
          break;
      }
    },
    pushChat(msg: ChatMsg) {
      this.chat.push(msg);
      if (this.chat.length > 200) this.chat.splice(0, this.chat.length - 200);
    },
    /* ——— 发送动作 ——— */
    chatSend(content: string) {
      const text = content.trim();
      if (!text) return;
      if (this.mock) {
        this.pushChat({
          type: 'chat',
          nick: this.nick,
          content: text,
          ts: Date.now(),
        });
        return;
      }
      this.socket?.send({ t: 'chat', content: text });
    },
    /** 发一张表情包：服务端按 ID 校验并把图片地址写进消息，客户端不传 URL。 */
    chatSendSticker(stickerId: string) {
      const id = stickerId.trim();
      if (!id) return;
      if (this.mock) {
        this.pushChat({
          type: 'chat',
          nick: this.nick,
          content: '发了一张表情',
          images: [`/api/stickers/${id}`],
          ts: Date.now(),
        });
        return;
      }
      this.socket?.send({ t: 'chat', sticker: id });
    },
    async pick(
      track: Pick<
        Track,
        'id' | 'source' | 'name' | 'artist' | 'artists' | 'album' | 'albumId' | 'cover' | 'duration' | 'fee'
      >,
    ) {
      if (this.mock) {
        this.queue.push({
          ...track,
          album: '',
          artist: '上海アリス幻樂団',
          cover: '',
          duration: 200,
          fee: 0,
          url: '',
          nick: this.nick,
        });
        return;
      }
      if (!this.socket) throw new Error('尚未连接');
      await this.socket.request({ ...track, t: 'pick' });
    },
    voteSkip() {
      if (this.mock) return;
      this.socket?.send({ t: 'skip.vote' });
    },
    async search(q: string, page = 1, size = 10, source?: string): Promise<SearchResult> {
      if (this.mock) {
        return { tracks: mockTracks.slice(0, 6), total: 6 };
      }
      const payload: Record<string, unknown> = { t: 'search', q, page, size };
      if (source) payload.source = source;
      const r = await this.socket!.request(payload);
      return {
        tracks: (r.tracks as Track[]) || [],
        total: Number(r.total || 0),
      };
    },
    async searchPlaylists(
      q: string,
      page = 1,
      size = 10,
      source = '',
    ): Promise<PlaylistSearchResult> {
      if (this.mock) {
        return { playlists: mockPlaylists, total: mockPlaylists.length };
      }
      const r = await this.socket!.request({
        t: 'playlist.search',
        q,
        page,
        size,
        ...(source ? { source } : {}),
      });
      return {
        playlists: (r.playlists as Playlist[]) || [],
        total: Number(r.total || 0),
      };
    },
    /** 房间管理员删除表情（内置表情不可删，服务端会拒绝）。 */
    async deleteStickerAsAdmin(id: string): Promise<void> {
      await this.socket!.request({ t: 'sticker.delete', id }, 15000);
    },
    /** 预检单曲能否播放（导入歌单批量加入前筛掉放不了的）。 */
    async checkTrack(id: string, source = ''): Promise<{ ok: boolean; reason: string }> {
      if (this.mock) return { ok: true, reason: '' };
      const r = await this.socket!.request(
        { t: 'track.check', id, ...(source ? { source } : {}) },
        15000,
      );
      return { ok: Boolean(r.ok), reason: String(r.reason || '') };
    },
    async getPlaylist(
      id: string,
      source = '',
      page = 1,
    ): Promise<{ playlist: Playlist; tracks: Track[] }> {
      if (this.mock) {
        return { playlist: mockPlaylists[0], tracks: mockTracks };
      }
      const r = await this.socket!.request({ t: 'playlist.get', id, page, ...(source ? { source } : {}) }, 20000);
      return {
        playlist: r.playlist as Playlist,
        tracks: (r.tracks as Track[]) || [],
      };
    },
    async searchUsers(
      q: string,
      page = 1,
      source = '',
    ): Promise<{ users: MusicUser[]; total: number }> {
      if (this.mock)
        return {
          users: [{ id: 'demo-user', nick: '演示听众', avatar: '' }],
          total: 1,
        };
      const r = await this.socket!.request({
        t: 'user.search',
        q,
        page,
        size: 10,
        ...(source ? { source } : {}),
      });
      return {
        users: (r.users as MusicUser[]) || [],
        total: Number(r.total || 0),
      };
    },
    async userPlaylists(uid: string, source = ''): Promise<Playlist[]> {
      if (this.mock) return mockPlaylists;
      const r = await this.socket!.request(
        { t: 'user.playlists', uid, ...(source ? { source } : {}) },
        15000,
      );
      return (r.playlists as Playlist[]) || [];
    },
    async auth(role: 'root' | 'admin', password: string) {
      if (this.mock) {
        if (this.self) this.self.role = role;
        useUiStore().ok(`已认证为${role === 'root' ? '房主' : '管理员'}（预览模式）`);
        return;
      }
      this.socket?.send({ t: 'auth', role, password });
    },
    async refreshMedia(track: Track, failedUrl: string, lower: boolean): Promise<Track> {
      if (!this.socket || !this.joined) throw new Error('尚未连接');
      const res = await this.socket.request(
        { t: 'media.refresh', id: track.queueId, failedUrl, lower },
        10000,
      );
      return res.track as Track;
    },
    async voteRemove(id: string) {
      try {
        if (!this.socket) throw new Error('尚未连接');
        const r = await this.socket.request({ t: 'queue.remove.vote', id });
        useUiStore().ok(String(r.message || '投票已提交'));
      } catch (e) {
        useUiStore().error(e instanceof Error ? e.message : '投票失败');
      }
    },
    async setOwnerPassword(password: string) {
      try {
        if (!this.socket) throw new Error('尚未连接');
        await this.socket.request({ t: 'room.password', password });
        sessionStorage.setItem(`music.owner.${this.roomId}`, password);
        useUiStore().ok('房间管理密码已修改');
      } catch (e) {
        useUiStore().error(e instanceof Error ? e.message : '修改失败');
      }
    },
    queueRemove(id: string) {
      this.socket?.send({ t: 'queue.remove', id });
    },
    queueTop(id: string) {
      this.socket?.send({ t: 'queue.top', id });
    },
    queueClear() {
      this.socket?.send({ t: 'queue.clear' });
    },
    next() {
      this.socket?.send({ t: 'next' });
    },
    setMode(partial: Partial<Pick<RoomMode, 'loop' | 'random' | 'radio'>>) {
      this.socket?.send({ t: 'mode', ...partial });
    },
    setVolume(value: number) {
      this.socket?.send({ t: 'volume', value });
    },
    setBan(partial: { choose?: boolean; switch?: boolean }) {
      this.socket?.send({ t: 'ban', ...partial });
    },
    setGoodMode(on: boolean) {
      this.socket?.send({ t: 'goodmode', on });
    },
    radioLoad(preset: string) {
      this.socket?.send({ t: 'radio.load', preset });
    },
    good(id: string) {
      this.socket?.send({ t: 'good', id });
    },
    /** 点赞：带反馈；entry 是队列条目 id（queueId），用于「这条已经赞过」的状态 */
    async goodTrack(id: string, entry = ''): Promise<void> {
      if (this.mock) return;
      const inQueue = this.queue.find((t) => t.id === id);
      const prev = Math.max(
        this.current && this.current.id === id ? this.current.likes || 0 : 0,
        inQueue ? inQueue.likes || 0 : 0,
      );
      await this.socket!.request({ t: 'good', id });
      if (entry && !this.likedIds.includes(entry)) this.likedIds.push(entry);
      // 服务端广播 queue 时会把队列里的 likes 更新掉，但「当前曲目」那份不会变；
      // 这里用 max(现有值, 原值+1) 收口，既让当前曲目立刻 +1，也不会重复计数。
      const want = prev + 1;
      const apply = (t?: Track | null) => {
        if (t && t.id === id) t.likes = Math.max(t.likes || 0, want);
      };
      apply(this.current);
      apply(this.queue.find((t) => t.id === id));
    },
    blackSession(session: string) {
      this.socket?.send({ t: 'chat.black', session });
    },
    /* ——— 预览模式 ——— */
    applyMock(roomId: string) {
      const info = mockRooms.find((r) => r.id === roomId) || mockRooms[0];
      this.room = {
        id: info.id,
        name: info.name,
        radio: info.radio,
        needPwd: info.needPwd,
        builtin: info.builtin,
      };
      this.self = { session: 'mock', nick: this.nick, role: 'root' };
      this.connected = true;
      this.joined = true;
      this.online = info.online;
      this.chat = mockChat.slice();
      this.mode = {
        ...defaultMode(),
        loop: true,
        random: true,
        radio: info.radio,
      };
      const first: Track = {
        ...mockTracks[0],
        nick: '游客1024',
        lyric: mockLyric,
        url: '',
      };
      this.queue = [first, ...mockTracks.slice(1).map((t) => ({ ...t }))];
      this.startedAt = Date.now() - 61000;
      this.clockOffset = 0;
      usePlayerStore().load(null, 0, 0);
    },
  },
});
