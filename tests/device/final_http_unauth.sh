#!/bin/sh
base=http://127.0.0.1:5000/webman/3rdparty/ShadowsocksRust
printf '=== static assets ===\n'
for file in index.html app.css app.js vendor/qrcode.js images/icon_64.png config; do
    code=$(curl -sS --max-time 10 -o /tmp/ssrust-static.out -w '%{http_code}' "$base/$file")
    size=$(wc -c < /tmp/ssrust-static.out)
    printf '%-24s HTTP %s bytes=%s\n' "$file" "$code" "$size"
done
rm -f /tmp/ssrust-static.out
printf '\n=== unauthenticated CGI ===\n'
curl -ksS --max-time 10 -D /tmp/ssrust-cgi.headers -o /tmp/ssrust-cgi.body "$base/cgi/api.cgi?op=status"
sed -n '1,16p' /tmp/ssrust-cgi.headers
head -c 1200 /tmp/ssrust-cgi.body
printf '\n'
rm -f /tmp/ssrust-cgi.headers /tmp/ssrust-cgi.body
