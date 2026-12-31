package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"buyu_fishing/internal/platform"
	"buyu_fishing/internal/room"
	"buyu_fishing/internal/server"
)

func main() {
	httpAddr := flag.String("http", ":8081", "HTTP match, meta-game & room query listen address")
	tcpAddr := flag.String("tcp", ":19100", "Native TCP fishing battle server listen address (PC/Android/iOS)")
	wsAddr := flag.String("ws", ":19101", "Binary WebSocket fishing battle server listen address (WebGL/WeChat Mini-Game)")
	publicHost := flag.String("host", "127.0.0.1", "Public host advertised to clients")
	publicWSPort := flag.Int("public-ws-port", 0, "WebSocket port advertised to clients (0 uses the listening port)")
	publicWSTLS := flag.Bool("ws-tls", false, "Advertise wss:// to WebGL/WeChat clients (behind TLS proxy)")
	secret := flag.String("secret", os.Getenv("BUYU_TICKET_SECRET"), "HMAC-SHA256 ticket/session secret (prefer env BUYU_TICKET_SECRET; required unless -dev)")
	savePath := flag.String("save", "data/players.json", "Local JSON persistence path for player meta-game state")
	platformURL := flag.String("platform-url", "", "Optional xuanming-server-mmo platform ledger base URL")
	platformKey := flag.String("platform-key", "", "Optional outbound API key for the platform ledger")
	internalKey := flag.String("internal-key", os.Getenv("BUYU_INTERNAL_KEY"), "Inbound X-Internal-Key for /internal and payment-ops endpoints (required unless -dev)")
	channelMode := flag.String("channel-mode", "", "Optional store compliance mode: standard | cn_no_isbn_minigame | steam_pc")
	requireReceipt := flag.Bool("require-receipt", false, "Require purchase receipt tokens (always on unless -dev)")
	dev := flag.Bool("dev", false, "Local development mode: dev secret, open internal endpoints, tokenless player_id, optional receipts")
	flag.Parse()
	if *publicWSPort < 0 || *publicWSPort > 65535 {
		log.Fatal("public-ws-port must be in [0, 65535]")
	}
	if *dev && *secret == "" {
		*secret = server.DevTicketSecret
	}

	var bridge platform.Bridge
	if *platformURL != "" {
		bridge = platform.NewXuanmingHTTPBridge(*platformURL, *platformKey)
		log.Printf("using external platform ledger bridge: %s", *platformURL)
	} else {
		bridge = platform.NewMemoryBridge(room.DefaultStartCoins)
		log.Printf("using built-in standalone memory ledger (start coins=%d)", room.DefaultStartCoins)
	}

	sv := server.New(server.Config{
		HTTPAddr:     *httpAddr,
		TCPAddr:      *tcpAddr,
		WSAddr:       *wsAddr,
		PublicHost:   *publicHost,
		PublicWSTLS:  *publicWSTLS,
		PublicWSPort: uint16(*publicWSPort),
		TicketSecret: *secret,
		InternalKey:  *internalKey,
		SavePath:     *savePath,
		ChannelMode:    *channelMode,
		RequireReceipt: *requireReceipt,
		Platform:       bridge,
		Dev:            *dev,
	})
	if err := sv.Start(); err != nil {
		log.Fatalf("buyu-fishing-server failed to start: %v", err)
	}
	defer sv.Close()

	log.Printf("buyu-fishing-server (independent 5-platform multiplayer battle + meta server) listening:")
	log.Printf("  HTTP Match/Meta  : http://%s%s", *publicHost, *httpAddr)
	log.Printf("  TCP (PC/iOS/And) : tcp://%s:%d", *publicHost, sv.TCPPort())
	log.Printf("  WS listener %s, client endpoint %s:%d/ws (tls=%v)", *wsAddr, *publicHost, sv.AdvertisedWSPort(), *publicWSTLS)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Printf("buyu-fishing-server shutting down...")
}
