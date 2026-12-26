#!/bin/sh
base=http://127.0.0.1:5000/webman/3rdparty/ShadowsocksRust
tmp=/tmp/ssrust-focus-check
curl -sS "$base/app.js?v=1.0.0-0010" -o "$tmp"
printf 'app.js bytes=%s raise_calls=%s mousedown_capture=%s touchstart_capture=%s\n' \
    "$(wc -c < "$tmp")" "$(grep -c 'function raiseDsmWindow' "$tmp")" \
    "$(grep -c 'addEventListener("mousedown", raiseDsmWindow, true)' "$tmp")" \
    "$(grep -c 'addEventListener("touchstart", raiseDsmWindow, true)' "$tmp")"
curl -sS "$base/dsm-wrapper.js" -o "$tmp"
printf 'wrapper bytes=%s raise_method=%s host_pointer=%s\n' \
    "$(wc -c < "$tmp")" "$(grep -c 'raiseWindow: function' "$tmp")" \
    "$(grep -c 'SYNO.SDS.ShadowsocksRustWindow = this' "$tmp")"
curl -sS "$base/index.html" -o "$tmp"
printf 'index bytes=%s versioned_js=%s\n' "$(wc -c < "$tmp")" "$(grep -c 'app.js?v=1.0.0-0010' "$tmp")"
rm -f "$tmp"
