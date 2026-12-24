# Getting root access

The tested console runs an **engineering build** of Android (`rk312x-eng`,
`test-keys`, `ro.secure=0`, `ro.debuggable=1`). On such a build ADB already gives
a root shell, so nothing had to be exploited or flashed for the steps here.

It also came with SuperSU's `su` and `daemonsu` in `/system/xbin`, so no manual
rooting was needed. Other firmware versions may differ.

The vendor service `com.zhongyang.autoinstall` offers to run
`preInstall/install.sh` from a USB stick as root. This may depend on a working
`su`.

Check your console once ADB is connected:

    adb shell getprop ro.build.type    # eng on the tested console
    adb shell id                       # uid=0 means root
    adb shell ls -l /system/xbin/su

If yours differs, open an issue or a discussion.

Only do this on a treadmill you own.

## ADB over Wi-Fi

1. Connect the treadmill to your Wi-Fi. Android settings are behind a hidden
   menu: while idle, tap the invisible area on the main screen 8 times.
2. Format a USB stick as FAT32 and copy the folder `usb/adb-on/preInstall` to
   its top level.
3. Plug it into the treadmill and answer **Yes** to the script prompt.
4. From your computer:

       adb connect <treadmill-ip>:5555
       adb shell id        # expect uid=0

**ADB over the network has no password and gives root.** When you are done, run
the stick with `usb/adb-off/preInstall`, or reboot the treadmill (the setting is
not persistent).
The `adb-off` script has **never been run**; check that port 5555 is closed
afterwards, or reboot.

## Back up before you change anything

    adb pull /data/data/com.zhongyang.treadmill backup/appdata
    adb pull /system/app/ZY-Treadmill backup/ZY-Treadmill

A full image of the eMMC is the only complete safety net. This project does not
document how to restore one.

## Not covered

Consoles without the USB script prompt or without root, and rooting from scratch. Open a discussion.
