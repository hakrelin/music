#!/usr/bin/env bash
# 正式站网易云登录过期提醒。由 systemd 单实例运行，状态目录仅 root 可读写。
set -euo pipefail
umask 077
state=/var/lib/musicd-netease-alert
sent="$state/notified"

check_login() {
    /usr/sbin/runuser -u musicd -- /usr/local/libexec/musicd-netease-check
}

notify() {
    local body="$state/mail.txt"
    cat > "$body" <<EOF
茶与金平糖 · 一起听

正式站的网易云音乐登录已失效，部分会员曲目可能无法播放。

请打开管理后台 https://music.tea-kompeito.com/admin
在「网易云音乐」卡片中点击「扫码登录网易云」，用网易云音乐 App 扫码并确认。
完成后点击「检测登录态」，确认账号已恢复。

确认时间 $(TZ=Asia/Shanghai date '+%Y-%m-%d %H:%M:%S')（北京时间）
EOF
    # 在检查子进程结束后才载入日报的 SMTP 配置，避免检查程序继承邮件凭据。
    set -a
    source /etc/security-digest/mail.conf
    set +a
    if [[ ! ${MAIL_TO:-} =~ ^[[:alnum:]_.+-]+@qq\.com$ ]]; then
        echo "Expected one QQ recipient in the daily digest configuration" >&2
        return 1
    fi
    export SMTP_NAME='茶与金平糖 · 一起听'
    if ! /usr/bin/python3 /usr/local/bin/security-digest-mail.py "$body" '【一起听】网易云登录已失效，请重新扫码' >/dev/null 2>&1; then
        echo "Mail failed, retry on next check" >&2
        return 1
    fi
    mv -f "$body" "$sent"
    echo "Expiry alert sent"
}

for attempt in 1 2; do
    result=$(check_login)
    case "$result" in
        valid|unconfigured)
            rm -f "$sent"
            echo "Login status: $result"
            exit 0
            ;;
        expired)
            if [[ -f "$sent" ]]; then
                echo "Already notified"
                exit 0
            fi
            if [[ $attempt == 1 ]]; then sleep 60; fi
            ;;
        *)
            echo "Login status inconclusive, skipping mail" >&2
            exit 1
            ;;
    esac
done
notify
