#!/system/bin/sh
# Self-healing watchdog for ftms-bridge on Android 5.1 (RK3128)
DIR=/data/local/ftms-bridge
BIN=$DIR/ftms-bridge
LOG=$DIR/ftms-bridge.log
PIDFILE=$DIR/watchdog.pid

if [ -f "$PIDFILE" ]; then
    OLD=$(cat "$PIDFILE" 2>/dev/null)
    if [ -n "$OLD" ] && [ -d "/proc/$OLD" ] && [ "$OLD" != "$$" ] && busybox-meefik grep -q watchdog.sh "/proc/$OLD/cmdline"; then
        exit 0
    fi
fi
echo $$ > "$PIDFILE"

while true; do
    if [ -f "$LOG" ]; then
        SZ=$(busybox-meefik wc -c < "$LOG" 2>/dev/null || echo 0)
        if [ "$SZ" -gt 102400 ]; then
            mv "$LOG" "$LOG.old" 2>/dev/null
        fi
    fi
    if [ -x "$BIN" ]; then
        "$BIN" --config "$DIR/config.json" --mcu 127.0.0.1:9999 --port 36866 --api 127.0.0.1:9998 >> "$LOG" 2>&1
    fi
    sleep 3
done
