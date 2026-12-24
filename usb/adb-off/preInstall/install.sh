#!/system/bin/sh
# Turns ADB over Wi-Fi off again.
setprop service.adb.tcp.port -1
setprop persist.adb.tcp.port 0
stop adbd
start adbd
