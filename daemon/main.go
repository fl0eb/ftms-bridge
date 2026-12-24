package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"ftms-bridge/internal/api"
	"ftms-bridge/internal/config"
	"ftms-bridge/internal/dircon"
	"ftms-bridge/internal/mcu"
	"ftms-bridge/internal/mdns"
)

func main() {
	cfgPath := flag.String("config", "/data/local/ftms-bridge/config.json", "Path to config JSON")
	mcuAddr := flag.String("mcu", "127.0.0.1:9999", "ControlerService TCP bridge address")
	dirconPort := flag.Int("port", 36866, "Wahoo DirCon TCP port")
	apiAddr := flag.String("api", "127.0.0.1:9998", "Local HTTP control API address")
	mock := flag.Bool("mock", false, "Use mock treadmill telemetry for testing")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.Printf("ftms-bridge starting (port=%d api=%s mcu=%s mock=%v)", *dirconPort, *apiAddr, *mcuAddr, *mock)

	cfgStore := config.NewStore(*cfgPath)
	mcuClient := mcu.NewClient(*mcuAddr, *mock)
	mcuClient.Start()

	dcServer := dircon.NewServer(*dirconPort, cfgStore, mcuClient)
	if err := dcServer.Start(); err != nil {
		log.Fatalf("dircon server failed: %v", err)
	}

	adv := mdns.NewAdvertiser(*dirconPort, cfgStore)
	adv.Start()

	apiServer := api.NewServer(*apiAddr, cfgStore, mcuClient, dcServer, adv)
	apiServer.Start()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	s := <-sig
	log.Printf("received signal %v, exiting", s)
}
