# FTMS Bridge

Turns the Android console of some ZhongYang / MAXXUS treadmills into a standard
Bluetooth and Wi-Fi fitness machine, so training apps can read speed, incline,
cadence and heart rate and can set the incline. Works with Zwift.

## Read this first

- **Tested on one treadmill only.** Yours may differ, even with the same name.
- **You can brick the console or lose your workout data**, and you will likely
  void the warranty.
- **A treadmill is a motorised machine.** Bluetooth and Wi-Fi access are not
  paired or authenticated: anyone in range or on your network can connect.
  With *remote speed control* on (off by default), they can speed up the belt
  while you are on it. Leave it off unless you need it, and use the safety key.
- Not affiliated with or endorsed by MAXXUS, ZhongYang, Wahoo or Zwift.
  All trademarks belong to their owners. Use at your own risk, no warranty.

## Compatibility

Tested: MAXXUS RunMaxx 7.4, console board `TD1151Q-630-013`
(Rockchip RK3128, Android 5.1.1), console app `com.zhongyang.treadmill` 1.2.2.

Bluetooth needs a USB stick, because the console's built-in Bluetooth module is
not usable from Android. Wi-Fi needs no extra hardware.

The tested stick is the ASUS USB-BT500 (`0b05:190e`, Realtek RTL8761BU). Its USB
ID is currently hard-coded (`daemon/cmd/ftms-ble/usb.go`). Other sticks would
probably work, above all other RTL8761BU ones, but none has been tried: change
the ID and rebuild. Other Realtek chips would also need their own firmware.

## What you get

- `daemon/`: `ftms-bridge` (Wi-Fi via DirCon, settings, safety rules) and
  `ftms-ble` (Bluetooth LE), static ARM binaries written in Go.
- `app-patcher/`: patches **your own copy** of the console app. Adds an
  "FTMS Bridge" settings tab, the link to the motor controller, and shows your
  installed apps in the console's Apps screen. No vendor code is included here.

Services: Fitness Machine (FTMS), Running Speed and Cadence, Heart Rate,
Device Information.

## Settings

In the console's settings, tab "FTMS Bridge".

| Setting | Default |
|---|---|
| Wi-Fi, Bluetooth | on |
| Incline control, standard FTMS | on |
| Emulate Wahoo KICKR RUN | off |
| Remote speed control | off |
| Broadcast heart rate | on |
| Name | FTMS Bridge |

Some apps only send incline to a Wahoo KICKR RUN. With emulation on, the
treadmill identifies itself as one and apps see `KICKR RUN <name>`.

## Safety rules in the code

- Remote apps cannot start or stop the belt.
- Incline and speed commands only work while the belt runs.
- Incline is limited to 0-15 %, speed to 0.8-18 km/h. Check these against your
  machine before you use it.
- A console button press pauses remote control for 15 s.
- One app at a time can control the treadmill.

## Install

1. [Get root access](docs/ACCESS.md)
2. [Build and install](docs/INSTALL.md)

Optional: [root certificates, unused services, AirPlay mirroring](docs/EXTRAS.md).

## Known limits

- Cadence is derived from the console's step counter and is rough.
- Reported speed is the console's target ramp, not a measured belt speed.
- Zwift only offers incline in some modes; check its current documentation.

## Questions

Open an issue or a discussion if you want to know more, have a different
console, or got it working on other hardware.

## Credits and references

- [qdomyos-zwift](https://github.com/cagnulein/qdomyos-zwift) by Roberto Viola
  (cagnulein), GPL-3.0: the main reference for the DirCon protocol
  (`dirconmanager.cpp`, `dirconpacket.cpp`) and the FTMS control point
  (`characteristicwriteprocessor2ad9.cpp`). The Wahoo KICKR RUN incline service
  is modelled on its `virtualtreadmill.cpp`. The code here was written anew in Go; no files
  were copied.
- [Linux `btrtl.c`](https://github.com/torvalds/linux/blob/master/drivers/bluetooth/btrtl.c),
  GPL-2.0: the Realtek firmware file format and how it is loaded.
- [linux-firmware](https://git.kernel.org/pub/scm/linux/kernel/git/firmware/linux-firmware.git):
  the RTL8761BU firmware, downloaded separately under its own licence.
- Bluetooth SIG specifications: Fitness Machine, Running Speed and Cadence,
  Heart Rate and Device Information services.

## Licence

[PolyForm Noncommercial 1.0.0](LICENSE.md). Free for non-commercial use.
If you want to use it commercially, contact me through a GitHub issue first.

The Realtek firmware that `scripts/fetch-firmware.sh` downloads has its own
licence.
