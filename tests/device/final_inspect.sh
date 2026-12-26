#!/bin/sh
# Read-only diagnostics for the final ShadowsocksRust package. Run as root.
SOCK=/var/packages/ShadowsocksRust/var/run/control.sock
VAR=/volume2/@appdata/ShadowsocksRust
printf '=== status API ===\n'
/usr/bin/curl -sS --unix-socket "$SOCK" http://localhost/status
printf '\n\n=== logs API ===\n'
/usr/bin/curl -sS --unix-socket "$SOCK" http://localhost/logs
printf '\n\n=== processes ===\n'
ps -ef | grep -E '[s]sctl|[s]sserver' || true
printf '\n=== listeners ===\n'
netstat -lntup 2>/dev/null | awk '$4 ~ /:18388$/ || $4 ~ /:18389$/ || $4 ~ /:18390$/ {print}' || true
printf '\n=== package files (permissions) ===\n'
ls -ldn /var/packages/ShadowsocksRust "$VAR" "$VAR"/config "$VAR"/run "$VAR"/logs 2>&1
ls -lan "$VAR"/config "$VAR"/run "$VAR"/logs 2>&1 | sed -n '1,60p'
printf '\n=== package binaries ===\n'
ls -ln /volume2/@appstore/ShadowsocksRust/bin /volume2/@appstore/ShadowsocksRust/ui/cgi 2>&1 | sed -n '1,25p'
