import {test,expect} from '@playwright/test';
import {backingQuery, songTitle, lyricQuery, lyricCandidates, rankBackings, timedLyrics} from '../src/utils/ktvLyrics.ts';

const song = (name,artist,duration,id = artist,source = 'wy') => ({id,source,name,artist,duration});

test('KTV 清理元数据，保留歌名、直链和分 P 标题', () => {
  for(const title of ['消愁伴奏版MV','消愁伴奏.mp3','【极高品质伴奏】消愁（录音室版）','消愁 伴奏（唯美钢琴）','消愁 (钢琴版) [原唱: 毛不易]','毛不易《消愁》原版伴奏']) {
    expect(songTitle(title)).toBe('消愁');
  }
  expect(backingQuery('BV1xx411c7mE')).toBe('BV1xx411c7mE');
  expect(backingQuery('https://b23.tv/demo')).toBe('https://b23.tv/demo');
  expect(backingQuery('X (off vocal)')).toBe('X (off vocal)');
  expect(lyricQuery({name:'【周杰伦】稻香_纯伴奏'},'稻香')).toBe('稻香');
  expect(lyricQuery({name:'合集 (P2 送别)',partTitle:'送别伴奏'},'合集')).toBe('送别');
  expect(lyricQuery({name:'借酒消愁 (伴奏)'},'消愁')).toBe('借酒消愁');
});

test('KTV 伴奏排序优先同曲同歌手，保留其他结果', () => {
  const vocal = song('消愁','毛不易',261);
  const backing = song('消愁 (伴奏)','毛不易',261,'b');
  const tracks = [song('消愁 (钢琴版)','钢琴',230),vocal,song('借酒消愁 (伴奏)','其他',260),backing];
  const ranked = rankBackings(tracks,'消愁',[vocal]);
  expect(ranked[0]).toEqual(backing);
  expect(ranked).toHaveLength(tracks.length);
  expect(tracks[0].name).toBe('消愁 (钢琴版)');
});

test('KTV 识别原唱和 Live 配对，避免只按时长选翻唱', () => {
  const original = song('孤勇者','陈奕迅',256);
  const cover = song('孤勇者','其他歌手',261);
  const backing = song('孤勇者 伴奏','上传者',261,'video','bili');
  // Neither the uploader nor a five-second difference establishes the singer.
  expect(lyricCandidates(backing,261,'孤勇者',[original,cover]).automatic).toEqual([]);
  const named = {...backing,name:'孤勇者 - 陈奕迅 伴奏'};
  expect(lyricCandidates(named,261,'孤勇者',[original,cover]).automatic).toEqual([original]);
  const unrelated = song('其他歌曲','甲',260);
  expect(lyricCandidates(backing,261,'孤勇者',[original,unrelated,unrelated,unrelated,unrelated,cover]).automatic).toEqual([original]);
  const performance = song('孤勇者 (Live)','歌手',270);
  const live = song('孤勇者 (Live|伴奏)','歌手',270,'backing');
  expect(lyricCandidates(live,270,'孤勇者',[original,performance]).automatic).toEqual([performance]);
  const near = song('孤勇者','乙',257);
  const tie = lyricCandidates(backing,257,'孤勇者',[original,near]);
  expect(tie.automatic).toEqual([]);
  expect(tie.suggestions).toHaveLength(2);
  expect(lyricCandidates(backing,120,'孤勇者',[original,cover]).automatic).toEqual([]);
});

test('KTV 不把占位、制作名单和过短的时间轴当成同步歌词', () => {
  expect(timedLyrics('[00:00]纯音乐，请欣赏',240)).toBe(false);
  expect(timedLyrics('[00:00]词：A\n[00:01]曲：B\n[00:02]混音：C\n[00:20]录音：D',240)).toBe(false);
  expect(timedLyrics('[00:00]测试一\n[00:01]测试二\n[00:02]测试三\n[00:03]测试四',240)).toBe(false);
  expect(timedLyrics('[00:00]测试一\n[00:10]测试二\n[00:20]测试三\n[00:30]测试四',240)).toBe(true);
});

test('KTV 短版不自动套用完整版歌词，手选时优先展示时长最近的改编版', () => {
  const backing = song('稻香 伴奏','甲',118);
  const short = song('稻香(治愈版)','乙',120);
  const full = song('稻香','丙',213);
  const result = lyricCandidates(backing,118,'稻香',[full,short]);
  expect(result.automatic).toEqual([]);
  expect(result.suggestions).toEqual([short,full]);
});
