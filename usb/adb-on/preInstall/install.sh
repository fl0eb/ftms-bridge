#!/system/bin/sh
# Turns on ADB over Wi-Fi until the next reboot. No password, root access.
setprop service.adb.tcp.port 5555
stop adbd
start adbd
