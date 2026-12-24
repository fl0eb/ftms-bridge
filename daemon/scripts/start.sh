#!/system/bin/sh
# Launch watchdog detached (uses busybox-meefik setsid since Android 5.1 toolbox lacks nohup)
if [ -x /data/local/ftms-bridge/watchdog.sh ]; then
    busybox-meefik setsid /system/bin/sh /data/local/ftms-bridge/watchdog.sh </dev/null >/dev/null 2>&1 &
fi
if [ -x /data/local/ftms-bridge/ble-watchdog.sh ]; then
    busybox-meefik setsid /system/bin/sh /data/local/ftms-bridge/ble-watchdog.sh </dev/null >/dev/null 2>&1 &
fi
