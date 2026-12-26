#!/bin/sh
base=http://127.0.0.1:5000/webman/3rdparty/ShadowsocksRust
tmp=/tmp/ssrust-shell-check
curl -sS --max-time 10 "$base/index.html" -o "$tmp"
printf 'index_bytes=%s\n' "$(wc -c < "$tmp")"
printf 'sidebar_shell=%s\n' "$(grep -c 'class="app-shell"' "$tmp")"
printf 'nav_items=%s\n' "$(grep -c 'class="nav-item' "$tmp")"
printf 'address_presets=%s\n' "$(grep -c 'id="address-presets"' "$tmp")"
printf 'versioned_css=%s\n' "$(grep -c 'app.css?v=1.0.0-0007' "$tmp")"
printf 'versioned_js=%s\n' "$(grep -c 'app.js?v=1.0.0-0007' "$tmp")"
curl -sS "$base/app.css?v=1.0.0-0007" -o "$tmp"
printf 'css_bytes=%s sidebar_rules=%s\n' "$(wc -c < "$tmp")" "$(grep -c 'side-nav' "$tmp")"
curl -sS "$base/app.js?v=1.0.0-0007" -o "$tmp"
printf 'js_bytes=%s nav_script=%s\n' "$(wc -c < "$tmp")" "$(grep -c 'initSectionNav' "$tmp")"
rm -f "$tmp"
