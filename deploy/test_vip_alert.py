import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("vip", str(Path(__file__).with_name("musicd-vip-alert.py")))
vip = importlib.util.module_from_spec(spec)
spec.loader.exec_module(vip)


class AlertTest(unittest.TestCase):
    @patch.object(vip.subprocess, 'run')
    def test_retry_batch_and_cooldown(self, run):
        prefix = 'time=2026-12-21T13:00:00+08:00 level=WARN msg=vip_playback_denied '
        song = prefix + 'source=wy track=123 origin=pick title=A+B artist=%E6%AD%8C'
        messages = [
            song, song, song.replace('source=wy', 'source=kg').replace('pick', 'auto'),
            'other ' + song, song.replace('wy', 'bili'), song + ' cookie=secret',
            song.replace('123', '456').replace('A+B', 'https%3A%2F%2Fprivate.invalid')
        ]
        run.return_value.stdout = b'\n'.join(json.dumps({
            'MESSAGE': msg, '__REALTIME_TIMESTAMP': '1797829200000000'
        }).encode() for msg in messages)
        with tempfile.TemporaryDirectory() as tmp, patch.object(vip, 'STATE', Path(tmp)):
            run.return_value.returncode = 1
            with self.assertRaises(RuntimeError):
                vip.main()
            self.assertFalse((vip.STATE / 'state.json').exists())
            body = (vip.STATE / 'mail.txt').read_text(encoding='utf8')
            for text in ['3 首', '网易云音乐 · 用户点歌', '酷狗音乐 · 系统播放', '《A B》 歌']:
                self.assertIn(text, body)
            for text in ['secret', 'private.invalid']:
                self.assertNotIn(text, body)
            run.return_value.returncode = 0
            vip.main()
            self.assertFalse((vip.STATE / 'mail.txt').exists())
            run.reset_mock()
            vip.main()
            self.assertEqual(run.call_count, 1)  # journal only
            self.assertIn('_SYSTEMD_UNIT=musicd.service', run.call_args[0][0])


if __name__ == '__main__':
    unittest.main()
