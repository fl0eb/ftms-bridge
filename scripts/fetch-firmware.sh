#!/bin/sh
# Downloads the Realtek RTL8761BU firmware from linux-firmware. It has its own
# licence (see LICENCE.rtlwifi_firmware.txt there) and is not part of this repo.
set -eu
dir="$(dirname "$0")/../daemon/cmd/ftms-ble/firmware"
url=https://git.kernel.org/pub/scm/linux/kernel/git/firmware/linux-firmware.git/plain/rtl_bt
mkdir -p "$dir"
for f in rtl8761bu_fw.bin rtl8761bu_config.bin; do
    curl -fsSL -o "$dir/$f" "$url/$f"
done
# versions this project was tested with
(cd "$dir" && sha256sum -c - <<SUMS) || echo "warning: firmware differs from the tested version" >&2
1d7a9597349ad89344fa16c1913d3e39e9a12e966e417ca16871bc79bbe59edb  rtl8761bu_fw.bin
6c28a3f07c6a30ed208c4b64862a23f02b7d93543ea980edd24df16bab45095f  rtl8761bu_config.bin
SUMS
