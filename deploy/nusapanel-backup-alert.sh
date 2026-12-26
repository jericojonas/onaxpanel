#!/bin/sh
set -eu

if [ -z "${TELEGRAM_BOT_TOKEN:-}" ] || [ -z "${TELEGRAM_CHAT_ID:-}" ]; then
  echo "Telegram alerts are not configured; skipping notification" >&2
  exit 0
fi

if ! printf '%s' "$TELEGRAM_BOT_TOKEN" | grep -Eq '^[0-9]+:[A-Za-z0-9_-]+$'; then
  echo "Invalid Telegram bot token format" >&2
  exit 1
fi
if ! printf '%s' "$TELEGRAM_CHAT_ID" | grep -Eq '^-?[0-9]+$'; then
  echo "Invalid Telegram chat ID format" >&2
  exit 1
fi

case "${1:-}" in
  "") message="OnaxPanel: backup gagal. Periksa nusapanel-backup.service di VPS." ;;
  --test) message="OnaxPanel: ini adalah pesan uji notifikasi backup." ;;
  --health) message="OnaxPanel: pemeriksaan kesehatan gagal. Periksa nusapanel-health.service di VPS." ;;
  *) echo "Invalid alert argument" >&2; exit 1 ;;
esac

if ! response=$(
  printf 'url = "https://api.telegram.org/bot%s/sendMessage"\ndata-urlencode = "chat_id=%s"\ndata-urlencode = "text=%s"\n' \
    "$TELEGRAM_BOT_TOKEN" "$TELEGRAM_CHAT_ID" "$message" |
    curl --silent --show-error --fail --connect-timeout 10 --max-time 30 --config -
); then
  echo "Telegram notification request failed" >&2
  exit 1
fi
if ! printf '%s' "$response" | jq -e '.ok == true' >/dev/null 2>&1; then
  echo "Telegram did not confirm delivery" >&2
  exit 1
fi
