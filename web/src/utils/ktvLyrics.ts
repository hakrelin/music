import type { Track } from '@/types';
import { parseLrc } from './lyric';

const instrumental = /伴奏|无人声|消音版|卡拉OK|off[\s-]*vocal|\b(?:instrumental|inst|karaoke)\b/i;
const arrangement = /钢琴|吉他|弦乐|口琴|简谱|纯音乐|主旋律|piano|guitar|音乐盒/i;
const alternative = /翻唱|改编|混音|电音|变速|加速|降速|童声|女声版|男声版|治愈版|串烧|串联|说唱版|重制|重生版|remix|cover|DJ|\d+\.\d+x/i;
const live = /现场|\blive\b/i;
const extra = /原唱|录音室版|无损|高音质|完整版|原版|原调|和声|动态歌词|字幕|KTV|MV|练唱|^[a-g][#b]?调$/i;
export const directLink = /^(?:https?:|BV\w{10}|av\d+|www\.|b23\.tv\/)/i;

export function backingQuery(q: string) {
  return instrumental.test(q) || directLink.test(q) ? q : q + ' 伴奏';
}

function key(text = '') {
  return text.normalize('NFKC').toLowerCase().replace(/[^\p{L}\p{N}]/gu, '');
}

export function songTitle(name: string) {
  const raw = name.normalize('NFKC').trim().replace(/\.(?:mp3|wav|flac|m4a|aac|mp4|ogg)$/i, '');
  const title = raw.match(/《([^》]+)》/)?.[1] || raw;
  const clean = title.replace(/[【[(]([^】\])]+)[】\])]/g, (part, text) =>
    [instrumental, arrangement, extra, alternative, live].some(re => re.test(text)) ? ' ' : part)
    .replace(/(?:原版|原调|高清|纯|高音质|高品质|无?和声)*伴奏(?:版|视频)?|动态歌词|带歌词|原调|无人声|卡拉OK|off[\s-]*vocal|\b(?:instrumental|inst|karaoke|P\d+)\b/gi, ' ')
    .replace(/(?:KTV|MV|练唱|录音室版|完整版|字幕|无损|高音质)(?:版)?\s*$/i, '')
    .replace(/^[\s|·\/_+-]+|[\s|·\/_+-]+$/g, '').replace(/\s+/g, ' ');
  return clean || title;
}

// Only trust the typed title if it appears as its own phrase, not inside another song.
export function lyricQuery(t: Track, query = '') {
  const name = t.partTitle || t.name;
  const title = songTitle(name);
  if (t.partTitle && !key(title.replace(instrumental, ''))) {
    return songTitle(t.name.replace(/\s*\(P\d+.*\)$/, ''));
  }
  if (!query || directLink.test(query) || t.partTitle) return title;
  const term = songTitle(query);
  const pieces = title.split(/[\s【】()[\]《》|：:~—·/_-]+/);
  if (key(term) && (key(title) === key(term) || pieces.some(s => key(s) === key(term)))) return term;
  return title;
}

export function backingLabel(t: Track) {
  if (arrangement.test(t.name)) return '器乐 / 改编';
  if (instrumental.test(t.name)) return '伴奏';
  return '未标注伴奏';
}

export function sameArtist(backing: Track, t: Track) {
  const artist = key(t.artist);
  if (!artist) return false;
  if (backing.source === 'wy' && key(backing.artist) === artist) return true;
  const full = key(backing.name);
  const chinese = t.artist?.match(/[\p{Script=Han}]{2,}/u)?.[0];
  return (artist.length > 1 && full.includes(artist)) || (!!chinese && full.includes(chinese));
}

export function isVocal(t: Track) {
  return !instrumental.test(t.name) && !arrangement.test(t.name);
}

// Ranking does not assert that the provider actually removed all vocals.
export function rankBackings(tracks: Track[], query: string, originals: Track[]) {
  const term = key(songTitle(query));
  const refs = originals.filter(t => isVocal(t) && key(songTitle(t.name)) === term && t.duration > 0);
  const scored = tracks.map((track, index) => {
    const text = track.name;
    const exact = term && key(lyricQuery(track, query)) === term;
    let score = exact ? 48 : key(text).includes(term) ? 8 : -60;
    if (instrumental.test(text)) score += 55;
    if (arrangement.test(text) && !arrangement.test(query)) score -= 15;
    if (alternative.test(text) && !alternative.test(query)) score -= 22;
    if (live.test(text) && !live.test(query)) score -= 8;
    if (/教学|合集|串烧|原唱\s*[+\/]|轻微原唱|附原唱|教程/.test(text)) score -= 50;
    if (track.duration > 600 || track.duration < 60) score -= 45;
    // Compare with the provider's top vocal results, including same-artist live versions.
    let fit = 0;
    for (const [rank, ref] of refs.entries()) {
      const diff = Math.abs(track.duration - ref.duration);
      if (diff > 12 || alternative.test(ref.name) || live.test(text) !== live.test(ref.name)) continue;
      const bonus = sameArtist(track, ref) ? 30 : 0;
      fit = Math.max(fit, 25 + bonus - diff - Math.min(rank, 10) * 2);
    }
    return { track, score: score + fit - index };
  });
  return scored.sort((a, b) => b.score - a.score).map(row => row.track);
}

export function lyricCandidates(backing: Track, seconds: number, query: string, results: Track[]) {
  const name = key(query);
  const ranked = results.flatMap((track, index) => {
    if (track.source !== 'wy' || !isVocal(track) || (backing.source === 'wy' && track.id === backing.id)) return [];
    const title = key(songTitle(track.name));
    const artist = sameArtist(backing, track);
    if (!title || !name || (name !== title && !(artist && name.includes(title)))) return [];
    const delta = Math.abs(track.duration - seconds);
    const variant = alternative.test(track.name) || live.test(track.name) !== live.test(backing.name);
    const score = (artist ? 45 : 0) + (key(track.name) === title ? 6 : 0)
      - (variant ? 36 : 0) - Math.min(index, 10) * 3 - Math.min(45, delta * 1.5);
    const close = delta <= Math.min(12, Math.max(2, seconds * 0.055));
    return [{ track, delta, score, artist, eligible: close && !variant && (artist || index < 10) }];
  }).sort((a, b) => b.score - a.score);
  const possible = ranked.filter(r => r.eligible);
  const best = possible[0];
  const ambiguous = best && possible.some(r => key(r.track.artist) !== key(best.track.artist) &&
    best.score - r.score < 5);
  // Never silently substitute a cover if the likely original is far outside the time window.
  const uncertain = !best || ambiguous || (ranked[0].artist && !best.artist);
  const automatic = uncertain ? [] : possible.filter(r => key(r.track.artist) === key(best.track.artist))
    .slice(0, 2).map(r => r.track);
  // A different arrangement may fit a short cut, but only the singer can decide.
  const suggestions = ranked.sort((a, b) => a.delta - b.delta || b.score - a.score).map(r => r.track);
  return { automatic, suggestions };
}

export function timedLyrics(raw: string, seconds: number) {
  const encoder = new TextEncoder();
  if (!raw || encoder.encode(raw).length > 32000 || encoder.encode(JSON.stringify(raw)).length > 50000) return false;
  const lines = parseLrc(raw).filter(l => l.time < seconds &&
    !/纯音乐|暂无歌词|请欣赏|^无歌词|^(?:作词|作曲|编曲|制作人|混音|录音|出品|发行|词|曲|原唱|演唱|吉他|和声|监制|母带|策划|版权)\s*[:：]/.test(l.text));
  return lines.length >= (seconds >= 60 ? 4 : 2) &&
    lines[lines.length - 1].time - lines[0].time >= Math.min(15, seconds * 0.2);
}
