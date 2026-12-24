# Optional extras

Not needed for FTMS Bridge. These made the tested console more usable. All of
it needs [root access](ACCESS.md).

## Root certificates

Android 5.1 does not know Let's Encrypt's current roots, so many HTTPS sites and
apps fail.

1. Download **ISRG Root X1** and **X2** in PEM format from
   [letsencrypt.org/certificates](https://letsencrypt.org/certificates/).
2. Name each file by its old-style subject hash:

       openssl x509 -in isrgrootx1.pem -noout -subject_hash_old   # 6187b673 -> 6187b673.0

3. Remount `/system` read-write, copy the files to
   `/system/etc/security/cacerts/`, set mode `644` and owner `root:root`,
   remount read-only and reboot.

To undo, delete the two files again.

## Disable unused services

This freed a few hundred MB of the console's 1 GB of RAM. Use `pm disable
<package>`; `pm enable <package>` brings it back.

| What | Packages |
|---|---|
| Google Play services and Store (too old to be of use here) | `com.google.android.gms`, `com.android.vending`, `com.google.android.gsf`, `com.google.android.gsf.login`, `com.google.android.partnersetup`, `com.google.android.configupdater`, `com.google.android.onetimeinitializer`, `com.google.android.backuptransport`, `com.google.android.feedback` |
| Firmware update poller | `android.rockchip.update.service` |
| Factory stress test | `com.cghs.stresstest` |
| Chinese keyboards | `com.google.android.apps.inputmethod.zhuyin`, `com.google.android.inputmethod.pinyin` |

- Apps that need Google services will stop working.
- Before disabling keyboards, check that another one is enabled.
- Package lists differ between consoles (`pm list packages`). Do not disable
  `com.zhongyang.*`: the treadmill needs them.

## AirPlay mirroring with HappyCast

HappyCast (`com.hpplay.happyplay.aw`) turns the console into an AirPlay
receiver. It is a closed-source third-party app with a Chinese interface, and
protected (DRM) video does not work.

**Requires the patched console app.** The stock Apps screen only lists the
vendor's own selection; the [patcher](INSTALL.md#2-patch-the-console-app) makes
all installed apps appear there. This applies to any app you add yourself.

1. Get the TV APK from the vendor:
   [hpplay.com.cn/download.html](https://www.hpplay.com.cn/download.html).
   Version 8.18.28 runs on Android 5.1.
2. `adb install <file>.apk`.
3. Stop it from running in the background, where it uses much memory and sends
   constant network traffic:

       adb shell
       for c in .BootReceiver com.hpplay.happyplay.bootBroadcast .PresentReceiver \
                com.netease.nimlib.service.NimReceiver .app.AppAddReceiver; do
           pm disable "com.hpplay.happyplay.aw/$c"
       done

To remove it: `adb uninstall com.hpplay.happyplay.aw`.
