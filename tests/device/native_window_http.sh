#!/bin/sh
base=http://127.0.0.1:5000/webman/3rdparty/ShadowsocksRust
printf '%s\n' '--- served ui/config ---'
curl -sS --max-time 10 "$base/config"
printf '\n%s\n' '--- assets ---'
for file in dsm-wrapper.js index.html app.js app.css; do
    curl -sS --max-time 10 -o /dev/null -w "$file HTTP %{http_code} bytes=%{size_download}\n" "$base/$file"
done
