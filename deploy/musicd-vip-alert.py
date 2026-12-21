#!/usr/bin/python3
"""Read only the production service's VIP playback events. Run once per minute."""
import datetime
import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import unquote_plus

STATE = Path('/var/lib/musicd-vip-alert')
SOURCES = {'wy': '网易云音乐', 'kg': '酷狗音乐'}
ORIGINS = {'pick': '用户点歌', 'auto': '系统播放'}
BEIJING = datetime.timezone(datetime.timedelta(hours=8))
COOLDOWN = 6 * 3600
EVENT = re.compile(
    r'time=\S+ level=WARN msg=vip_playback_denied source=(wy|kg) '
    r'track=([0-9a-fA-F]{1,32}) origin=(pick|auto) title=(\S+) artist=(\S+)')


def label(value):
    text = ' '.join(unquote_plus(value).split())[:96]
    if not text.isprintable() or re.search(r'://|www\.|@', text, re.I):
        return '（已省略）'
    return text


def events(since):
    result = subprocess.run(
        ['/usr/bin/journalctl', '_SYSTEMD_UNIT=musicd.service', '--no-pager',
         '-o', 'json', '--since', '@' + str(since)], stdout=subprocess.PIPE, check=True)
    for line in result.stdout.splitlines():
        entry = json.loads(line)
        message = entry.get('MESSAGE')
        if not isinstance(message, str):
            continue
        match = EVENT.fullmatch(message)
        if not match:
            continue
        src, track, origin, title, artist = match.groups()
        when = datetime.datetime.fromtimestamp(int(entry['__REALTIME_TIMESTAMP']) / 1e6, BEIJING)
        yield (src, track.lower(), '{} · {} · {}\n《{}》 {}\n曲目 ID  {}'.format(
            when.strftime('%Y-%m-%d %H:%M:%S'), SOURCES[src], ORIGINS[origin],
            label(title), label(artist), track))


def send(subject, body):
    path = STATE / 'mail.txt'
    path.write_text(body, encoding='utf-8')
    # Only the mail helper inherits credentials. Song metadata never enters the shell.
    result = subprocess.run(['/bin/bash', '-c', r'''
set -euo pipefail
set -a
source /etc/security-digest/mail.conf
set +a
[[ ${MAIL_TO:-} =~ ^[[:alnum:]_.+-]+@qq\.com$ ]] || exit 1
export SMTP_NAME='茶与金平糖 · 一起听'
exec /usr/bin/python3 /usr/local/bin/security-digest-mail.py "$1" "$2"
''', 'mail', str(path), subject], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    if result.returncode:
        raise RuntimeError('VIP notification failed, will retry')
    path.unlink()


def main():
    now = int(time.time())
    path = STATE / 'state.json'
    state = json.loads(path.read_text()) if path.exists() else {}
    sent = {k: ts for k, ts in state.get('sent', {}).items() if ts > now - COOLDOWN}
    pending = {}
    platforms = set()
    for src, track, detail in events(state.get('since', now - 3600)):
        key = src + ':' + track
        if key not in sent:
            platforms.add(SOURCES[src])
            pending[key] = detail
    if pending:
        subject = '【一起听】{} VIP 曲目播放权限不足'.format('、'.join(sorted(platforms)))
        body = '正式站有 {} 首会员或受限曲目因播放权限不足无法播放（北京时间）。\n\n'.format(len(pending))
        body += '\n\n'.join(pending.values())
        body += ('\n\n请在 https://music.tea-kompeito.com/admin 检测对应账号的登录态。'
                 '如已失效，请重新扫码。若仍已登录，请核对会员有效期及曲目授权范围。'
                 '\n同一平台同一首歌 6 小时内只提醒一次。\n')
        send(subject, body)
        sent.update(dict.fromkeys(pending, now))
        print('VIP notification sent for {} track(s)'.format(len(pending)))
    # Advance only after successful delivery. Overlap protects against journal write latency.
    tmp = STATE / 'state.tmp'
    tmp.write_text(json.dumps({'since': now - 5, 'sent': sent}))
    os.replace(str(tmp), str(path))


if __name__ == '__main__':
    main()
