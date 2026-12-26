#!/bin/sh
base=http://127.0.0.1:5000/webman/3rdparty/ShadowsocksRust
printf '%s\n' '--- versioned index references ---'
curl -sS "$base/index.html" | grep -E 'app\.css\?v=|app\.js\?v=|qrcode\.js\?v='
printf '%s\n' '--- iframe cache key in wrapper ---'
curl -sS "$base/dsm-wrapper.js" | grep -E 'cacheKey|index\.html'
printf '%s\n' '--- versioned asset responses ---'
curl -sS -o /dev/null -w 'app.css?v=1.0.0-0006 HTTP %{http_code} bytes=%{size_download}\n' "$base/app.css?v=1.0.0-0006"
curl -sS -o /dev/null -w 'app.js?v=1.0.0-0006 HTTP %{http_code} bytes=%{size_download}\n' "$base/app.js?v=1.0.0-0006"
