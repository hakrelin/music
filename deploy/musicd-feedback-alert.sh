#!/usr/bin/env bash
# systemd 单实例执行。仅读取文件名，正文和联系方式留在管理后台。
set -euo pipefail
umask 077
case "$1" in
    beta) dir=/var/lib/musicd/beta/feedback; site=beta; label=Beta ;;
    production) dir=/var/lib/musicd/feedback; site=music; label=正式站 ;;
    *) exit 2 ;;
esac
state="/var/lib/musicd-feedback-alert-$1"
cd "$state"
export LC_ALL=C.UTF-8
if [[ ! -d "$dir" ]]; then exit 0; fi
# 使用站点身份列举文件，避免将邮件配置传给服务进程。
(cd / && /usr/sbin/runuser -u musicd -- /usr/bin/find "$dir" -maxdepth 1 -type f -printf '%f\0') |
    /usr/bin/python3 -c '
import re, sys
names = sys.stdin.buffer.read().split(b"\0")
for name in sorted(names):
    if re.fullmatch(rb"[0-9]{13}-(platform|account|bug|other)-[A-Z2-7]{26,}\.json", name):
        print(name.decode("ascii"))
' > current
touch notified
comm -13 notified current > pending
count=$(wc -l < pending)
if (( count > 0 )); then
    {
        echo "茶与金平糖 · 一起听 $label 收到 $count 条新反馈"
        echo
        awk -F- '
            BEGIN { label["platform"]="新增平台"; label["account"]="提供账号";
                    label["bug"]="报告 Bug"; label["other"]="其他建议" }
            { n[$2]++ }
            END { for (k in n) print label[k] "　" n[k] " 条" }
        ' pending
        echo
        echo "登录后台查看内容和联系方式"
        echo "https://$site.tea-kompeito.com/admin#feedback"
    } > mail.txt
    set -a
    source /etc/security-digest/mail.conf
    set +a
    [[ ${MAIL_TO:-} =~ ^[[:alnum:]_.+-]+@qq\.com$ ]] || exit 1
    export SMTP_NAME='茶与金平糖 · 一起听'
    if ! /usr/bin/python3 /usr/local/bin/security-digest-mail.py "$state/mail.txt" "【一起听 · $label】收到 $count 条新反馈" >/dev/null 2>&1; then
        echo "Feedback mail failed, retry on next check" >&2
        exit 1
    fi
    echo "Feedback notification sent ($count)"
fi
# 发信成功后才推进记录，后台删除反馈后同步移除旧 ID。
mv -f current notified
