#!/bin/sh
# Read-only diagnostics for the installed ShadowsocksRust technical probe.
# Intended to be invoked with root via the authorized real-device test harness.

P=/var/packages/ShadowsocksRust
VAR=/volume2/@appdata/ShadowsocksRust

printf '=== package paths ===\n'
for name in target var etc home; do
    printf '%s -> %s\n' "$name" "$(readlink -f "$P/$name" 2>/dev/null)"
done

printf '\n=== package status ===\n'
/usr/syno/bin/synopkg status ShadowsocksRust 2>&1

printf '\n=== process ===\n'
if [ -r "$VAR/run/probe.pid" ]; then
    pid=$(cat "$VAR/run/probe.pid")
    printf 'pidfile_pid=%s\n' "$pid"
    if [ -r "/proc/$pid/cmdline" ]; then
        printf 'cmdline='
        tr '\000' ' ' < "/proc/$pid/cmdline"
        printf '\n'
        grep -E '^(Name|Uid|Gid|Groups):' "/proc/$pid/status"
    else
        printf 'proc_entry=missing\n'
    fi
else
    printf 'pidfile=missing\n'
fi
ps -ef 2>&1 | grep -F ssprobe | grep -v grep || true

printf '\n=== runtime files ===\n'
ls -land "$VAR/run" "$VAR/run/"* "$VAR/logs" "$VAR/logs/"* 2>&1

printf '\n=== daemon log ===\n'
cat "$VAR/logs/probe-daemon.log" 2>/dev/null || true

printf '\n=== lifecycle log ===\n'
cat "$VAR/lifecycle.log" 2>/dev/null || true
