package mdns

// Identity used only while Wahoo emulation is switched on.

import "ftms-bridge/internal/config"

const wahooServiceUUID = "A026EE0E-0A7D-4AB3-97FA-F1500F9FEB8B"

func wahooIdentity(c config.Config, mac string) (instance, targetHost, advMac, serial string) {
	advMac = mac
	if len(advMac) == 17 {
		advMac = advMac[:15] + "CA"
	}
	return instanceName(c.AdvertisedName()), "kickr-run.local.", advMac, "WKR-0001"
}
