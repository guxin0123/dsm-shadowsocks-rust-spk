#!/bin/sh
# Read-only DSM web integration diagnostics. Run as root through the test harness.

printf '=== webman package link ===\n'
ls -la /usr/syno/synoman/webman/3rdparty/ShadowsocksRust 2>&1
readlink -f /usr/syno/synoman/webman/3rdparty/ShadowsocksRust 2>&1

printf '\n=== nginx files mentioning CGI or third-party paths ===\n'
grep -R -l ShadowsocksRust /etc/nginx /usr/local/etc/nginx 2>/dev/null | sed -n '1,20p'
find /etc/nginx /usr/local/etc/nginx -maxdepth 3 -type f 2>/dev/null | sed -n '1,80p'
grep -R -n -E 'cgi|scgi|3rdparty' /etc/nginx 2>/dev/null | sed -n '1,100p'

printf '\n=== nginx log directory ===\n'
ls -la /var/log/nginx 2>&1 | sed -n '1,60p'
