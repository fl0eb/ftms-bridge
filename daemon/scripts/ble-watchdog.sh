#!/system/bin/sh
# Keeps ftms-ble (Bluetooth side of FTMS Bridge) running.
DIR=/data/local/ftms-bridge
BIN=$DIR/ftms-ble
LOG=$DIR/ftms-ble.log
PIDFILE=$DIR/ble-watchdog.pid

if [ -f "$PIDFILE" ]; then
    OLD=$(cat "$PIDFILE" 2>/dev/null)
    if [ -n "$OLD" ] && [ -d "/proc/$OLD" ] && [ "$OLD" != "$$" ] && busybox-meefik grep -q ble-watchdog "/proc/$OLD/cmdline"; then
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
    [ -x "$BIN" ] && "$BIN" >> "$LOG" 2>&1
    sleep 5
done
