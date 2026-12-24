package main

import (
	_ "embed"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ftms-bridge/internal/config"
)

//go:embed firmware/rtl8761bu_fw.bin
var firmware []byte

//go:embed firmware/rtl8761bu_config.bin
var fwConfig []byte

var (
	errStop    = errors.New("stopped")
	errChanged = errors.New("settings changed")
)

// settings are the config values that change what a central sees.
type settings struct {
	Bluetooth, FTMSControl, Wahoo, SpeedControl, BroadcastHR bool
	Name, Manufacturer, Model                                string
}

func readSettings(path string) settings {
	c := config.NewStore(path).Get()
	return settings{c.Bluetooth, c.FTMSControl, c.Wahoo, c.SpeedControl, c.BroadcastHR, c.Name, c.Manufacturer, c.Model}
}

func main() {
	daemon := flag.String("dircon", "127.0.0.1:36866", "ftms-bridge address")
	cfg := flag.String("config", "/data/local/ftms-bridge/config.json", "bridge config")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(os.Stdout)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	current := func() settings { return readSettings(*cfg) }

	last := ""
	var wait backoff
	for {
		set := current()
		started := time.Now()
		var err error
		if set.Bluetooth {
			var u *usb
			if u, err = openUSB(); err == nil {
				localName = config.Config{Name: set.Name, Wahoo: set.Wahoo}.AdvertisedName()
				err = run(u, *daemon, stop, set, current)
			}
		}
		if err == errStop {
			return
		}
		if err == errChanged {
			last = "" // report a failure of the next start again
		}
		// only a missing stick repeats silently
		if err != nil && err != errChanged && (err.Error() != last || !errors.Is(err, errNoStick)) { // don't fill the log while unplugged
			log.Printf("[ble] %v; retrying", err)
			last = err.Error()
		}
		select {
		case <-stop:
			return
		case <-time.After(wait.after(err, time.Since(started))):
		}
	}
}
