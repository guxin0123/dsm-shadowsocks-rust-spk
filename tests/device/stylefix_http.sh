#!/bin/sh
base=http://127.0.0.1:5000/webman/3rdparty/ShadowsocksRust
tmp=/tmp/ssrust-style-check
for file in index.html app.css app.js dsm-wrapper.js config; do
    code=$(curl -sS --max-time 10 -o "$tmp" -w '%{http_code}' "$base/$file")
    bytes=$(wc -c < "$tmp")
    printf '%-16s HTTP %s bytes=%s\n' "$file" "$code" "$bytes"
done
printf 'address_preset_mentions='; curl -sS "$base/app.js" | grep -c address-preset
printf 'dsm_blue_mentions='; curl -sS "$base/app.css" | grep -c '0067e6'
printf 'native_window_config='; curl -sS "$base/config" | grep -c 'com.dsmssrust.ShadowsocksRust.AppInstance'
rm -f "$tmp"
