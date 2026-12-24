# Build and install

Belt stopped, safety key out, for every step on the treadmill.

The commands below are written from one installation. They have **not** been
replayed from scratch on a second machine: read each one before you run it.

## 1. Build the programs

Needs Go 1.22 or newer.

    scripts/fetch-firmware.sh      # Realtek firmware, not part of this repo (script never run yet)
    cd daemon
    go test ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags='-s -w' -o ../build/ftms-bridge .
    CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags='-s -w' -o ../build/ftms-ble ./cmd/ftms-ble
    cd ..

## 2. Patch the console app

Needs a JDK, apktool, baksmali, dalvik-exchange (dx), zipalign, apksigner and an
Android platform jar (Debian/Ubuntu paths are assumed, see the script).

    adb pull /system/app/ZY-Treadmill/core.apk stock-core.apk
    keytool -genkeypair -keystore my.jks -alias treadmill -keyalg RSA -validity 10000
    python3 app-patcher/patch_apk.py --input stock-core.apk --output build/core_ftms.apk \
        --keystore my.jks --ks-pass '<password>'

**Keep `my.jks`.** Without it you cannot update the app without wiping its data.

## 3. Install the programs

    adb shell mkdir -p /data/local/ftms-bridge
    for f in build/ftms-bridge build/ftms-ble daemon/scripts/*.sh; do
        adb push "$f" /data/local/ftms-bridge/
    done
    adb shell 'chmod 755 /data/local/ftms-bridge/*'

The scripts use `/system/bin/busybox-meefik`, which the tested console already
had. Check with `adb shell ls /system/bin/busybox-meefik`.

Start them at boot. The vendor service runs `/sdcard/ZY/init.sh`. Look first,
since yours may already have content:

    adb shell cat /sdcard/ZY/init.sh

Add this line to it (create the file with `#!/system/bin/sh` on top if missing):

    sh /data/local/ftms-bridge/start.sh

## 4. Install the patched app (first time)

> **Warning: the first install deletes the app's data** (users, mileage,
> statistics), because your signature differs from the vendor's. Make the
> backups from [ACCESS.md](ACCESS.md) first and check that they are not empty.

    adb shell 'mkdir -p /data/local/backup && cp -r /system/app/ZY-Treadmill /data/local/backup/ZY-Treadmill.orig'
    adb shell 'cp -r /data/data/com.zhongyang.treadmill /data/local/backup/appdata'
    adb shell 'mount -o remount,rw /system && rm -rf /system/app/ZY-Treadmill && mount -o remount,ro /system'
    adb reboot

Reconnect (run the USB stick again), then:

    adb install build/core_ftms.apk

To restore your data, start the app once, stop it, copy the files back and give
them to the app's user:

    adb shell am force-stop com.zhongyang.treadmill
    adb shell ls -ld /data/data/com.zhongyang.treadmill      # note the owner, e.g. u0_a78
    adb shell 'cp /data/local/backup/appdata/shared_prefs/*.xml /data/data/com.zhongyang.treadmill/shared_prefs/'
    adb shell 'chown <owner>:<owner> /data/data/com.zhongyang.treadmill/shared_prefs/*.xml'
    adb shell 'chmod 660 /data/data/com.zhongyang.treadmill/shared_prefs/*.xml'

Later updates signed with the same key keep the data: `adb install -r`.

## 5. Check

Reboot. Open Settings, tab "FTMS Bridge": it should say the service is running
and the motor controller is OK. Then search from your app.

## Undo

    adb shell am force-stop com.zhongyang.treadmill
    adb uninstall com.zhongyang.treadmill     # deletes app data, back it up first
    adb shell 'mount -o remount,rw /system && cp -r /data/local/backup/ZY-Treadmill.orig /system/app/ZY-Treadmill && chmod 755 /system/app/ZY-Treadmill && chmod 644 /system/app/ZY-Treadmill/core.apk && mount -o remount,ro /system'
    adb reboot

Remove the line from `/sdcard/ZY/init.sh` and delete `/data/local/ftms-bridge`.
