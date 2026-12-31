package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"buyu_fishing/internal/codec"
	"buyu_fishing/internal/platform"
	"buyu_fishing/internal/player"
	"buyu_fishing/internal/room"
	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

type Config struct {
	HTTPAddr     string
	TCPAddr      string
	WSAddr       string
	PublicHost   string
	PublicWSTLS  bool
	PublicWSPort uint16
	TicketSecret string
	InternalKey  string
	SavePath       string
	ChannelMode    string // "" / "standard" | "cn_no_isbn_minigame" | "steam_pc"
	RequireReceipt bool   // When true, production monetization endpoints require signed platform receipt tokens
	Platform       platform.Bridge
	// Dev relaxes fail-closed defaults (dev secret, empty internal key, tokenless player_id, optional receipts).
	Dev bool
}

type Server struct {
	cfg       Config
	store     *player.Store
	manager   *room.Manager
	guard     *SecurityGuard
	channelGW *platform.ChannelGateway

	httpLn net.Listener
	tcpLn  net.Listener
	wsLn   net.Listener
	httpSv *http.Server
	wsSv   *http.Server
}

func New(cfg Config) *Server {
	if err := player.ValidateEthicalMonetizationInvariants(); err != nil {
		panic(fmt.Sprintf("ethical monetization invariant check failed: %v", err))
	}
	if cfg.PublicHost == "" {
		cfg.PublicHost = "127.0.0.1"
	}
	if !cfg.Dev {
		cfg.RequireReceipt = true
	}
	store := player.NewStore(cfg.SavePath)
	auditPath := ""
	if cfg.SavePath != "" {
		auditPath = cfg.SavePath + ".audit.jsonl"
	}
	return &Server{
		cfg:       cfg,
		store:     store,
		manager:   room.NewManager(cfg.TicketSecret, cfg.Platform, store),
		guard:     NewSecurityGuard(auditPath),
		channelGW: platform.NewChannelGatewayFromEnv(cfg.Dev, cfg.TicketSecret),
	}
}

func (s *Server) Manager() *room.Manager { return s.manager }
func (s *Server) Store() *player.Store   { return s.store }

// AdvertisedWSPort keeps direct connections and ephemeral test listeners working
// while allowing the TLS proxy to listen on a different public port.
func (s *Server) AdvertisedWSPort() uint32 {
	if s.cfg.PublicWSPort != 0 {
		return uint32(s.cfg.PublicWSPort)
	}
	return s.WSPort()
}

func (s *Server) Start() error {
	if err := s.cfg.validate(); err != nil {
		return err
	}
	if err := s.manager.OpenShareArchive(s.cfg.SavePath); err != nil {
		return fmt.Errorf("restore share codes: %w", err)
	}
	var err error
	if s.httpLn, err = net.Listen("tcp", s.cfg.HTTPAddr); err != nil {
		return fmt.Errorf("listen http %s: %w", s.cfg.HTTPAddr, err)
	}
	if s.tcpLn, err = net.Listen("tcp", s.cfg.TCPAddr); err != nil {
		_ = s.httpLn.Close()
		return fmt.Errorf("listen tcp %s: %w", s.cfg.TCPAddr, err)
	}
	if s.wsLn, err = net.Listen("tcp", s.cfg.WSAddr); err != nil {
		_ = s.httpLn.Close()
		_ = s.tcpLn.Close()
		return fmt.Errorf("listen ws %s: %w", s.cfg.WSAddr, err)
	}

	httpMux := http.NewServeMux()
	httpMux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	httpMux.HandleFunc("/api/server-list", s.handleServerList)
	httpMux.HandleFunc("/api/fishing/rooms", s.handleListRoomsHTTP)
	httpMux.HandleFunc("/api/fishing/join-sea", s.handleJoinSeaHTTP)
	httpMux.HandleFunc("/api/fishing/reissue-ticket", s.handleJoinSeaHTTP)
	httpMux.HandleFunc("/api/fishing/room-theme", s.handleSetRoomTheme)
	httpMux.HandleFunc("/api/fishing/table-extras", s.handleTableExtras)
	httpMux.HandleFunc("/api/fishing/super-weapon/fire", s.handleFireSuperWeapon)
	httpMux.HandleFunc("/api/fishing/rogue-pick", s.handleRoguePick)
	httpMux.HandleFunc("/api/fishing/bonus-game/action", s.handleBonusGameAction)
	httpMux.HandleFunc("/internal/fishing/create-or-join", s.handleInternalCreateOrJoinHTTP)

	// Full Meta-Game APIs backing all 31 UI screens across PC/Android/iOS/WebGL/WeChat
	httpMux.HandleFunc("/api/player/login", s.handlePlayerLogin)
	httpMux.HandleFunc("/api/player/profile", s.handleProfileUpdate)
	httpMux.HandleFunc("/api/player/relief", s.handleReliefClaim)
	httpMux.HandleFunc("/api/cannon/unlock", s.handleCannonUnlock)
	httpMux.HandleFunc("/api/cannon/upgrade", s.handleCannonUpgrade)
	httpMux.HandleFunc("/api/bag/use", s.handleBagUse)
	httpMux.HandleFunc("/api/shop/catalog", s.handleShopCatalog)
	httpMux.HandleFunc("/api/shop/buy", s.handleShopBuy)
	httpMux.HandleFunc("/api/encyclopedia/claim", s.handleEncyclopediaClaim)
	httpMux.HandleFunc("/api/encyclopedia/milestone", s.handleEncyclopediaMilestone)
	httpMux.HandleFunc("/api/task/claim", s.handleTaskClaim)
	httpMux.HandleFunc("/api/achievement/claim", s.handleAchievementClaim)
	httpMux.HandleFunc("/api/signin/claim", s.handleSignInClaim)
	httpMux.HandleFunc("/api/event/claim", s.handleEventClaim)
	httpMux.HandleFunc("/api/mail/claim", s.handleMailClaim)
	httpMux.HandleFunc("/api/friends", s.handleFriendsList)
	httpMux.HandleFunc("/api/friends/add", s.handleFriendsAdd)
	httpMux.HandleFunc("/api/ranking", s.handleRanking)

	// Tiered Ethical Monetization & Never-Expiring Travel Pass Bookshelf V2 (0 Pay-to-Win)
	httpMux.HandleFunc("/api/monetization/catalog", s.handleMonetizationCatalog)
	httpMux.HandleFunc("/api/monetization/buy-cosmetic", s.handleMonetizationBuyCosmetic)
	httpMux.HandleFunc("/api/monetization/buy-bundle", s.handleMonetizationBuyBundle)
	httpMux.HandleFunc("/api/monetization/gift-cosmetic", s.handleMonetizationGiftCosmetic)
	httpMux.HandleFunc("/api/monetization/revoke-gift", s.handleMonetizationRevokeGift)
	httpMux.HandleFunc("/api/monetization/equip-cosmetic", s.handleMonetizationEquipCosmetic)
	httpMux.HandleFunc("/api/monetization/start-trial", s.handleMonetizationStartTrial)
	httpMux.HandleFunc("/api/monetization/select-pass", s.handleMonetizationSelectPass)
	httpMux.HandleFunc("/api/monetization/unlock-pass-book", s.handleMonetizationUnlockPassBook)
	httpMux.HandleFunc("/api/monetization/claim-pass", s.handleMonetizationClaimPass)
	httpMux.HandleFunc("/api/monetization/buy-light-card", s.handleMonetizationBuyLightCard)
	httpMux.HandleFunc("/api/monetization/buy-choice-box", s.handleMonetizationBuyChoiceBox)
	httpMux.HandleFunc("/api/monetization/table-celebrate", s.handleMonetizationTableCelebrate)
	httpMux.HandleFunc("/api/monetization/voluntary-ad-reward", s.handleMonetizationVoluntaryAd)
	httpMux.HandleFunc("/api/monetization/unlock-entitlement", s.handleMonetizationUnlockEntitlement)
	httpMux.HandleFunc("/api/monetization/payment-reversal", s.handleMonetizationPaymentReversal)

	// Fair Multi-Round Elimination Tournaments & Permanent Non-Demoting Career Tier
	httpMux.HandleFunc("/api/tournament/catalog", s.handleTournamentCatalog)
	httpMux.HandleFunc("/api/tournament/join", s.handleTournamentJoin)

	// Xuanming-inspired Gameplay Batch 1: Weekly WuXing Tide, Free 4-Choose-1 Sea Seal & 4-Week Single-Entry Rotation
	httpMux.HandleFunc("/api/gameplay/rotation", s.handleGameplayRotationCatalog)
	httpMux.HandleFunc("/api/player/sea-seal", s.handleEquipSeaSeal)

	// V6 Differentiated Gameplay (6-char Share Codes, Co-op Dragon Soul Ultimate, Custom PVE Workshop, 90s Blitz & Seed Duel, Free LLM Status)
	httpMux.HandleFunc("/api/workshop/templates", s.handleWorkshopList)
	httpMux.HandleFunc("/api/workshop/save", s.handleWorkshopSave)
	httpMux.HandleFunc("/api/fishing/preview-code", s.handlePreviewShare)
	httpMux.HandleFunc("/api/fishing/join-code", s.handleJoinBySixCharCode)
	httpMux.HandleFunc("/api/fishing/coop-ultimate", s.handleTriggerCoopUltimate)
	httpMux.HandleFunc("/api/fishing/blitz/start", s.handleBlitzStart)
	httpMux.HandleFunc("/api/fishing/blitz/settle", s.handleBlitzSettle)
	httpMux.HandleFunc("/api/llm/status", s.handleFreeLLMStatus)

	// V6 Companion Pets 1-Match Trial, 8.5-Fold Bundle Quote, 45s Interactive Tutorial & Real Channel Auth/Pay/Ad Webhooks
	httpMux.HandleFunc("/api/monetization/start-match-trial", s.handleStartMatchTrial)
	httpMux.HandleFunc("/api/monetization/bundle-quote", s.handleBundleQuote)
	httpMux.HandleFunc("/api/player/tutorial", s.handlePlayerTutorialUpdate)
	httpMux.HandleFunc("/api/auth/channel-login", s.handleChannelLogin)
	httpMux.HandleFunc("/api/pay/create-order", s.handlePayCreateOrder)
	httpMux.HandleFunc("/api/pay/callback", s.handlePayWebhookCallback)
	httpMux.HandleFunc("/api/pay/reconcile", s.handlePayReconcile)
	httpMux.HandleFunc("/api/ad/callback", s.handleRewardedAdCallback)

	s.httpSv = &http.Server{
		Handler:           withCORS(s.withRateLimitAndReplayGuard(s.withAuth(httpMux))),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	wsMux := http.NewServeMux()
	wsMux.HandleFunc("/ws", s.handleWSConnection)
	s.wsSv = &http.Server{
		Handler:           wsMux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		if err := s.httpSv.Serve(s.httpLn); err != nil && err != http.ErrServerClosed {
			log.Printf("http server stopped: %v", err)
		}
	}()
	go s.acceptTCPLoop()
	go func() {
		if err := s.wsSv.Serve(s.wsLn); err != nil && err != http.ErrServerClosed {
			log.Printf("ws server stopped: %v", err)
		}
	}()
	return nil
}

func (s *Server) HTTPAddr() string { return s.httpLn.Addr().String() }
func (s *Server) TCPPort() uint32  { return uint32(s.tcpLn.Addr().(*net.TCPAddr).Port) }
func (s *Server) WSPort() uint32   { return uint32(s.wsLn.Addr().(*net.TCPAddr).Port) }

func (s *Server) Close() {
	s.manager.Stop()
	if s.store != nil {
		s.store.Close()
	}
	if s.guard != nil {
		s.guard.Close()
	}
	if s.httpSv != nil {
		_ = s.httpSv.Close()
	}
	if s.wsSv != nil {
		_ = s.wsSv.Close()
	}
	if s.tcpLn != nil {
		_ = s.tcpLn.Close()
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With, X-Internal-Key, X-Session-Token, X-Client-Request-Id, X-Client-Nonce, X-Client-Timestamp, X-Channel-Signature")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Max-Age", "86400")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleServerList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"zones": []map[string]any{
			{"zone_id": 1, "name": "灵海一区 · 蓬莱仙港", "status": "OPEN", "load_level": "SMOOTH", "recommended": true},
		},
	})
}

func (s *Server) handleListRoomsHTTP(w http.ResponseWriter, r *http.Request) {
	var seaFilter uint32
	if raw := r.URL.Query().Get("sea_zone"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			seaFilter = uint32(v)
		}
	}
	writeJSON(w, map[string]any{"rooms": s.manager.ListRooms(seaFilter)})
}

func (s *Server) handlePlayerLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		DisplayName   string `json:"display_name"`
		PortraitIndex uint32 `json:"portrait_index"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid json"})
		return
	}
	// Identity comes from a valid session token; otherwise a fresh server-allocated guest id.
	if pid, present, ok := s.sessionPlayer(r); ok {
		req.PlayerID = pid
	} else if present || !s.cfg.Dev || req.PlayerID == 0 {
		req.PlayerID = s.allocateGuestID()
	}
	prof := s.store.GetOrCreate(req.PlayerID, req.DisplayName, req.PortraitIndex)
	nowMs := time.Now().UnixMilli()
	writeJSON(w, map[string]any{
		"code":          0,
		"player_id":     req.PlayerID,
		"session_token": s.issueSessionToken(req.PlayerID),
		"profile":       prof,
		"shop":         player.ShopCatalog,
		"monetization": player.BuildMonetizationCatalogForChannel(s.effectiveChannelMode(r), nowMs),
		"tournament":   player.BuildTournamentCatalog(),
		"rotation":     player.BuildGameplayRotationCatalog(uint64(nowMs)),
	})
}

func (s *Server) allocateGuestID() uint64 {
	for {
		if id := randomGuestID(); !s.store.Exists(id) {
			return id
		}
	}
}

func (s *Server) handleProfileUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		DisplayName   string `json:"display_name"`
		PortraitIndex uint32 `json:"portrait_index"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid json"})
		return
	}
	prof, err := s.store.UpdateProfile(req.PlayerID, req.DisplayName, req.PortraitIndex)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleReliefClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid player_id"})
		return
	}
	prof, granted, rem, err := s.store.ClaimDailyRelief(req.PlayerID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error(), "remaining_today": rem, "profile": prof})
		return
	}
	// Immediately sync relief coins into player's live table seat if currently seated!
	s.manager.CreditLiveSeatCoins(req.PlayerID, granted)
	writeJSON(w, map[string]any{
		"code":                0,
		"granted_coins":       granted,
		"remaining_today":     rem,
		"remaining_this_week": rem,
		"message":             fmt.Sprintf("已领取仙港灵泉救济金 +%d 灵币！（本周剩余 %d 次，周一 05:00 自动刷新）", granted, rem),
		"profile":             prof,
	})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid json"})
		return false
	}
	return true
}

// rejectWhileSeated blocks wallet-coin spending while those coins are live on a table seat,
// otherwise the purchase and the table result would both be applied to the same coins.
// shortcut: blocks the purchase instead of debiting the live seat, add a seat debit path if mid-battle coin shopping is wanted.
func (s *Server) rejectWhileSeated(w http.ResponseWriter, playerID uint64) bool {
	if !s.manager.HasLiveWalletSeat(playerID) {
		return false
	}
	writeJSON(w, map[string]any{"code": 409, "error": "灵币正在渔桌上使用，请先离桌再用灵币购买或升级"})
	return true
}

func (s *Server) handleCannonUnlock(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		CannonID uint32 `json:"cannon_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if s.rejectWhileSeated(w, req.PlayerID) {
		return
	}
	prof, err := s.store.UnlockCannon(req.PlayerID, req.CannonID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleCannonUpgrade(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		CannonID uint32 `json:"cannon_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if s.rejectWhileSeated(w, req.PlayerID) {
		return
	}
	prof, err := s.store.UpgradeCannon(req.PlayerID, req.CannonID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleBagUse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		ItemID   string `json:"item_id"`
		Count    uint32 `json:"count"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, msg, gainedCoins, err := s.store.UseBagItemWithCoinDelta(req.PlayerID, req.ItemID, req.Count)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	if gainedCoins > 0 {
		s.manager.CreditLiveSeatCoins(req.PlayerID, gainedCoins)
	}
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleShopCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"code": 0, "items": player.ShopCatalog})
}

func (s *Server) handleShopBuy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		ShopID   string `json:"shop_id"`
		Count    uint32 `json:"count"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	for _, it := range player.ShopCatalog {
		if it.ID == req.ShopID && it.Currency == "coins" && s.rejectWhileSeated(w, req.PlayerID) {
			return
		}
	}
	prof, err := s.store.BuyShopItem(req.PlayerID, req.ShopID, req.Count)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleEncyclopediaClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID     uint64 `json:"player_id"`
		SpeciesIndex uint32 `json:"species_index"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, err := s.store.ClaimEncyclopediaFirst(req.PlayerID, req.SpeciesIndex)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleEncyclopediaMilestone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		TargetSpecies int    `json:"target_species"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, msg, err := s.store.ClaimCodexMilestone(req.PlayerID, req.TargetSpecies)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleTaskClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		TaskID   string `json:"task_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, err := s.store.ClaimTaskOrAchievement(req.PlayerID, req.TaskID, false)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleAchievementClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		AchievementID string `json:"achievement_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, err := s.store.ClaimTaskOrAchievement(req.PlayerID, req.AchievementID, true)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleSignInClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		Day      int    `json:"day"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, err := s.store.ClaimSignIn(req.PlayerID, req.Day)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleEventClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		NodeID   int    `json:"node_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, err := s.store.ClaimEventNode(req.PlayerID, req.NodeID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleMailClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		MailID   uint64 `json:"mail_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, err := s.store.ClaimMail(req.PlayerID, req.MailID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "profile": prof})
}

func (s *Server) handleFriendsList(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	writeJSON(w, map[string]any{"code": 0, "friends": s.store.ListFriends(pid)})
}

func (s *Server) handleFriendsAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		FriendID uint64 `json:"friend_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	list, err := s.store.AddFriend(req.PlayerID, req.FriendID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "friends": list})
}

func (s *Server) handleRanking(w http.ResponseWriter, r *http.Request) {
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "coins"
	}
	writeJSON(w, map[string]any{"code": 0, "tab": tab, "entries": s.store.Ranking(tab, 20)})
}

func (s *Server) effectiveChannelMode(r *http.Request) string {
	if s.cfg.ChannelMode != "" {
		return s.cfg.ChannelMode
	}
	if r != nil && s.cfg.Dev { // prod: compliance mode comes only from server config
		if q := r.URL.Query().Get("channel_mode"); q != "" {
			return q
		}
	}
	return "standard"
}

func (s *Server) handleMonetizationCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"code":    0,
		"catalog": player.BuildMonetizationCatalogForChannel(s.effectiveChannelMode(r), time.Now().UnixMilli()),
	})
}

func (s *Server) handleMonetizationBuyCosmetic(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID   uint64 `json:"player_id"`
		CosmeticID string `json:"cosmetic_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, msg, err := s.store.BuyCosmetic(req.PlayerID, req.CosmeticID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationBuyBundle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID       uint64 `json:"player_id"`
		BundleID       string `json:"bundle_id"`
		ExpectedPrice  int64  `json:"expected_price"`
		QuoteSignature string `json:"quote_signature"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, paid, msg, err := s.store.BuyCosmeticBundleWithQuote(req.PlayerID, req.BundleID, req.ExpectedPrice, req.QuoteSignature)
	if err != nil {
		code := 400
		if strings.HasPrefix(err.Error(), "QUOTE_MISMATCH:") {
			code = 409
			w.WriteHeader(http.StatusConflict)
		}
		writeJSON(w, map[string]any{"code": code, "quoted_price": paid, "error": err.Error(), "profile": prof})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "paid_price": paid, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationGiftCosmetic(w http.ResponseWriter, r *http.Request) {
	if s.effectiveChannelMode(r) == "cn_no_isbn_minigame" {
		writeJSON(w, map[string]any{"code": 403, "error": "当前无版号小游戏模式已关闭赠礼入口以保障合规过审"})
		return
	}
	var req struct {
		SenderID    uint64 `json:"sender_id"`
		RecipientID uint64 `json:"recipient_id"`
		CosmeticID  string `json:"cosmetic_id"`
		Greeting    string `json:"greeting"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SenderID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, giftID, msg, err := s.store.GiftCosmeticWithID(req.SenderID, req.RecipientID, req.CosmeticID, req.Greeting)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.RecipientID)
	writeJSON(w, map[string]any{"code": 0, "gift_id": giftID, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationRevokeGift(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GiftID string `json:"gift_id"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.GiftID == "" {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid gift_id"})
		return
	}
	prof, msg, err := s.store.RevokeGiftedCosmetic(req.GiftID, req.Reason)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(prof.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationEquipCosmetic(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID   uint64 `json:"player_id"`
		Slot       string `json:"slot"`
		CosmeticID string `json:"cosmetic_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, msg, err := s.store.EquipCosmetic(req.PlayerID, req.Slot, req.CosmeticID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationStartTrial(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID   uint64 `json:"player_id"`
		CosmeticID string `json:"cosmetic_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, expMs, msg, err := s.store.StartCosmeticTrial(req.PlayerID, req.CosmeticID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error(), "profile": prof})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "expires_at_ms": expMs, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationSelectPass(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		BookID   string `json:"book_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, msg, err := s.store.SelectActiveTravelPass(req.PlayerID, req.BookID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationUnlockPassBook(w http.ResponseWriter, r *http.Request) {
	if s.effectiveChannelMode(r) == "cn_no_isbn_minigame" {
		writeJSON(w, map[string]any{"code": 403, "error": "当前无版号小游戏模式已关闭典藏内购入口"})
		return
	}
	var req struct {
		PlayerID        uint64 `json:"player_id"`
		BookID          string `json:"book_id"`
		ClientRequestID string `json:"client_request_id"`
		PlatformChannel string `json:"platform_channel"`
		ReceiptToken    string `json:"receipt_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	s.settlePaidOrder(w, paidOrder{req.PlayerID, req.ClientRequestID, "unlock_pass_book", req.BookID, req.PlatformChannel, req.ReceiptToken},
		func() (player.Profile, string, string, error) {
			prof, msg, err := s.store.UnlockTravelPassBookDeluxe(req.PlayerID, req.BookID)
			return prof, msg, "", err
		})
}

func (s *Server) handleMonetizationClaimPass(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID uint64 `json:"player_id"`
		BookID   string `json:"book_id"`
		Tier     int    `json:"tier"`
		Deluxe   bool   `json:"deluxe"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	bookID := req.BookID
	if bookID == "" {
		bookID = player.DefaultTravelPassBookID
	}
	prof, msg, err := s.store.ClaimTravelPassBookTier(req.PlayerID, bookID, req.Tier, req.Deluxe)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleMonetizationBuyLightCard(w http.ResponseWriter, r *http.Request) {
	if s.effectiveChannelMode(r) == "cn_no_isbn_minigame" {
		writeJSON(w, map[string]any{"code": 403, "error": "当前无版号小游戏模式已关闭轻享卡内购入口"})
		return
	}
	var req struct {
		PlayerID        uint64 `json:"player_id"`
		PlanID          string `json:"plan_id"`
		ClientRequestID string `json:"client_request_id"`
		PlatformChannel string `json:"platform_channel"`
		ReceiptToken    string `json:"receipt_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	if !s.settlePaidOrder(w, paidOrder{req.PlayerID, req.ClientRequestID, "buy_light_card", req.PlanID, req.PlatformChannel, req.ReceiptToken},
		func() (player.Profile, string, string, error) {
			prof, msg, err := s.store.BuyLightCard(req.PlayerID, req.PlanID)
			return prof, msg, "", err
		}) {
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
}

func (s *Server) handleMonetizationBuyChoiceBox(w http.ResponseWriter, r *http.Request) {
	if s.effectiveChannelMode(r) == "cn_no_isbn_minigame" {
		writeJSON(w, map[string]any{"code": 403, "error": "当前无版号小游戏模式已关闭节庆礼盒内购入口"})
		return
	}
	var req struct {
		PlayerID        uint64 `json:"player_id"`
		BoxID           string `json:"box_id"`
		ChosenIndex     int    `json:"chosen_index"`
		ClientRequestID string `json:"client_request_id"`
		PlatformChannel string `json:"platform_channel"`
		ReceiptToken    string `json:"receipt_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	if !s.settlePaidOrder(w, paidOrder{req.PlayerID, req.ClientRequestID, "buy_choice_box", req.BoxID, req.PlatformChannel, req.ReceiptToken},
		func() (player.Profile, string, string, error) {
			prof, msg, err := s.store.BuyChoiceBox(req.PlayerID, req.BoxID, req.ChosenIndex, time.Now().UnixMilli())
			var grantedCosmetic string
			for _, cb := range player.SeasonalChoiceBoxCatalog {
				if cb.ID == req.BoxID && req.ChosenIndex >= 0 && req.ChosenIndex < len(cb.ChoiceIDs) {
					grantedCosmetic = cb.ChoiceIDs[req.ChosenIndex]
					break
				}
			}
			return prof, msg, grantedCosmetic, err
		}) {
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
}

func (s *Server) handleMonetizationTableCelebrate(w http.ResponseWriter, r *http.Request) {
	if s.effectiveChannelMode(r) == "cn_no_isbn_minigame" {
		writeJSON(w, map[string]any{"code": 403, "error": "当前无版号小游戏模式已关闭灵玉燃放入口"})
		return
	}
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		RoomID        uint64 `json:"room_id"`
		CelebrationID string `json:"celebration_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	roomID := s.manager.FindPlayerRoomID(req.PlayerID, req.RoomID)
	if roomID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "当前未在渔桌房间内，请先入桌再请全桌道友放烟花"})
		return
	}
	prof, cel, err := s.store.SpendTableCelebration(req.PlayerID, req.CelebrationID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	rpID, err := s.manager.TriggerTableCelebration(roomID, req.PlayerID, cel)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error(), "profile": prof})
		return
	}
	writeJSON(w, map[string]any{
		"code":          0,
		"room_id":       roomID,
		"red_packet_id": rpID,
		"message":       fmt.Sprintf("已为全桌燃放「%s」，同桌道友可立即抢 +%d 灵币喜气红包！", cel.Title, cel.TeammatePacketCoins),
		"profile":       prof,
	})
}

func (s *Server) handleMonetizationVoluntaryAd(w http.ResponseWriter, r *http.Request) {
	if s.effectiveChannelMode(r) == "steam_pc" {
		writeJSON(w, map[string]any{"code": 403, "error": "PC/Steam 买断端纯净无广告"})
		return
	}
	var req struct {
		PlayerID  uint64 `json:"player_id"`
		Placement string `json:"placement"`
		TargetID  string `json:"target_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, adSkipped, grantedCoins, remWeek, msg, err := s.store.ClaimVoluntaryAdPlacement(req.PlayerID, req.Placement, req.TargetID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error(), "ad_skipped": adSkipped, "remaining_today": remWeek, "remaining_this_week": remWeek, "profile": prof})
		return
	}
	if grantedCoins > 0 {
		s.manager.CreditLiveSeatCoins(req.PlayerID, grantedCoins)
	}
	if req.Placement == "cosmetic_trial_1h" {
		s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	}
	writeJSON(w, map[string]any{
		"code":                0,
		"ad_skipped":          adSkipped,
		"granted_coins":       grantedCoins,
		"remaining_today":     remWeek,
		"remaining_this_week": remWeek,
		"message":             msg,
		"profile":             prof,
	})
}

func (s *Server) handleMonetizationUnlockEntitlement(w http.ResponseWriter, r *http.Request) {
	if s.effectiveChannelMode(r) == "cn_no_isbn_minigame" {
		writeJSON(w, map[string]any{"code": 403, "error": "当前无版号小游戏模式已关闭真钱权益解锁入口"})
		return
	}
	var req struct {
		PlayerID        uint64 `json:"player_id"`
		EntitlementID   string `json:"entitlement_id"`
		PlatformChannel string `json:"platform_channel"`
		ClientRequestID string `json:"client_request_id"`
		ReceiptToken    string `json:"receipt_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	if !s.settlePaidOrder(w, paidOrder{req.PlayerID, req.ClientRequestID, "unlock_entitlement", req.EntitlementID, req.PlatformChannel, req.ReceiptToken},
		func() (player.Profile, string, string, error) {
			prof, msg, err := s.store.UnlockEntitlement(req.PlayerID, req.EntitlementID, req.PlatformChannel)
			return prof, msg, "", err
		}) {
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
}

type paidOrder struct {
	playerID                                       uint64
	requestID, action, productID, channel, receipt string
}

// settlePaidOrder verifies the receipt, reserves the request id atomically, grants once and records the order.
// It writes the response and returns true only on a fresh successful grant.
func (s *Server) settlePaidOrder(w http.ResponseWriter, o paidOrder, grant func() (player.Profile, string, string, error)) bool {
	rHash, rErr := player.VerifyPurchaseReceipt(o.channel, o.productID, o.receipt, s.cfg.RequireReceipt)
	if rErr != nil {
		writeJSON(w, map[string]any{"code": 402, "error": rErr.Error()})
		return false
	}
	if strings.TrimSpace(o.requestID) == "" {
		o.requestID = fmt.Sprintf("auto-%d-%d", o.playerID, randomGuestID()) // no client retry key: still recorded for refunds
	}
	rec, before, state := s.store.ReserveIdempotentOrder(o.playerID, o.requestID, o.action, o.productID, o.channel, rHash)
	switch state {
	case player.OrderReplay:
		writeJSON(w, map[string]any{"code": 0, "idempotent_replay": true, "message": rec.Message, "profile": before})
		return false
	case player.OrderConflict:
		writeJSON(w, map[string]any{"code": 409, "error": "client_request_id 冲突或支付票据已被使用"})
		return false
	}
	prof, msg, grantedItem, err := grant()
	if err != nil {
		s.store.ReleaseIdempotentOrder(o.requestID)
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return false
	}
	var bonusJade int64
	if d := prof.Jade - before.Jade; d > 0 {
		bonusJade = d // shortcut: jade delta around the grant, a concurrent jade change for the same player in that window skews it
	}
	s.store.RecordIdempotentOrder(player.PaymentOrderRecord{
		RequestID: o.requestID, PlayerID: o.playerID, Action: o.action, TargetID: o.productID,
		GrantedItemID: grantedItem, Channel: o.channel, ReceiptHash: rHash, BonusJade: bonusJade, Message: msg,
	})
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
	return true
}

func (s *Server) handleMonetizationPaymentReversal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientRequestID string `json:"client_request_id"`
		Reason          string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ClientRequestID == "" {
		writeJSON(w, map[string]any{"code": 400, "error": "client_request_id is required"})
		return
	}
	prof, msg, err := s.store.ReversePaymentOrder(req.ClientRequestID, req.Reason)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(prof.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleSetRoomTheme(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		RoomID   uint64 `json:"room_id"`
		ThemeID  string `json:"theme_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	roomID := s.manager.FindPlayerRoomID(req.PlayerID, req.RoomID)
	if roomID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "当前未在渔桌内，请先入桌再切换全桌主题"})
		return
	}
	ownerName, allowed := s.store.CanUseTableRoomTheme(req.PlayerID, req.ThemeID)
	if !allowed {
		writeJSON(w, map[string]any{"code": 403, "error": "需拥有该主题、正在 1 小时免费试穿、持有仙渔轻享卡或开黑支持者 DLC 才可切换全桌主题"})
		return
	}
	if err := s.manager.SetRoomSharedTheme(roomID, req.PlayerID, req.ThemeID, ownerName); err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	label := "默认海景"
	switch req.ThemeID {
	case "cos_room_spring_banquet":
		label = "新春聚宝海宴"
	case "cos_room_dragon_palace_feast":
		label = "东海龙宫盛宴"
	}
	writeJSON(w, map[string]any{
		"code":     0,
		"room_id":  roomID,
		"theme_id": req.ThemeID,
		"message":  fmt.Sprintf("已为全桌切换共享主题为【%s】（0 数值加成，同桌好友即时可见）！", label),
	})
}

func (s *Server) handleTournamentCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"code":       0,
		"tournament": player.BuildTournamentCatalog(),
	})
}

func (s *Server) handleGameplayRotationCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"code":     0,
		"rotation": player.BuildGameplayRotationCatalog(uint64(time.Now().UnixMilli())),
	})
}

func (s *Server) handleEquipSeaSeal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		SealID   uint32 `json:"seal_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	prof, msg, err := s.store.EquipSeaSeal(req.PlayerID, req.SealID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleTournamentJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		DisplayName   string `json:"display_name"`
		PortraitIndex uint32 `json:"portrait_index"`
		CupID         string `json:"cup_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "invalid request"})
		return
	}
	if s.rejectWhileSeated(w, req.PlayerID) { // entry fee comes from the wallet
		return
	}
	joinResp, tournamentID, cupTitle, err := s.manager.EnrollTournament(
		r.Context(), req.PlayerID, req.DisplayName, req.PortraitIndex, req.CupID,
		s.cfg.PublicHost, s.TCPPort(), s.AdvertisedWSPort(),
	)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{
		"code":                0,
		"tournament_id":       tournamentID,
		"cup_title":           cupTitle,
		"room_id":             joinResp.RoomId,
		"sea_zone":            uint32(joinResp.SeaZone),
		"seat_index":          joinResp.SeatIndex,
		"battle_host":         joinResp.BattleHost,
		"battle_tcp_port":     joinResp.BattleTcpPort,
		"battle_ws_port":      joinResp.BattleWsPort,
		"battle_ws_tls":       s.cfg.PublicWSTLS,
		"ticket_payload":      base64.StdEncoding.EncodeToString(joinResp.TicketPayload),
		"ticket_signature":    base64.StdEncoding.EncodeToString(joinResp.TicketSignature),
		"ticket_deadline_sec": joinResp.TicketDeadlineSec,
		"profile":             s.store.GetOrCreate(req.PlayerID, req.DisplayName, req.PortraitIndex),
	})
}

type joinSeaHTTPReq struct {
	PlayerID        uint64 `json:"player_id"`
	DisplayName     string `json:"display_name"`
	PortraitIndex   uint32 `json:"portrait_index"`
	SeaZone         uint32 `json:"sea_zone"`
	PreferredRoomID uint64 `json:"preferred_room_id"`
	RotationMode    uint32 `json:"rotation_mode"`
	PrivateRoom     bool   `json:"private_room"`
	AllowBots       *bool  `json:"allow_bots,omitempty"`
}

type joinSeaHTTPResp struct {
	Code              int    `json:"code"`
	Error             string `json:"error,omitempty"`
	RoomID            uint64 `json:"room_id"`
	RoomCode          string `json:"room_code,omitempty"`
	SeaZone           uint32 `json:"sea_zone"`
	SeatIndex         uint32 `json:"seat_index"`
	IsPrivate         bool   `json:"is_private"`
	IsHost            bool   `json:"is_host"`
	AllowBots         bool   `json:"allow_bots"`
	BattleHost        string `json:"battle_host"`
	BattleTCPPort     uint32 `json:"battle_tcp_port"`
	BattleWSPort      uint32 `json:"battle_ws_port"`
	BattleWSTLS       bool   `json:"battle_ws_tls"`
	TicketPayloadB64  string `json:"ticket_payload"`
	TicketSigB64      string `json:"ticket_signature"`
	TicketDeadlineSec int64  `json:"ticket_deadline_sec"`
}

func (s *Server) handleInternalCreateOrJoinHTTP(w http.ResponseWriter, r *http.Request) {
	s.handleJoinSeaHTTP(w, r) // X-Internal-Key enforced by withAuth
}

func (s *Server) handleJoinSeaHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var body joinSeaHTTPReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.PlayerID == 0 {
		http.Error(w, "player_id required", http.StatusBadRequest)
		return
	}
	res, err := s.manager.AllocateSeatWithOptions(r.Context(), &fishingpb.JoinSeaRequest{
		PlayerId:        body.PlayerID,
		DisplayName:     body.DisplayName,
		PortraitIndex:   body.PortraitIndex,
		SeaZone:         fishingpb.FishingSeaZone(body.SeaZone),
		PreferredRoomId: body.PreferredRoomID,
		RotationMode:    fishingpb.RotationMode(body.RotationMode),
	}, room.JoinRoomOptions{
		PrivateRoom: body.PrivateRoom,
		AllowBots:   body.AllowBots,
	}, s.cfg.PublicHost, s.TCPPort(), s.AdvertisedWSPort())
	if err != nil {
		writeJSON(w, joinSeaHTTPResp{Code: 500, Error: err.Error()})
		return
	}
	isPriv, hostID, allowBots := s.manager.GetRoomMeta(res.RoomId)
	writeJSON(w, joinSeaHTTPResp{
		Code:              0,
		RoomID:            res.RoomId,
		RoomCode:          s.manager.GetRoomCode(res.RoomId),
		SeaZone:           uint32(res.SeaZone),
		SeatIndex:         res.SeatIndex,
		IsPrivate:         isPriv,
		IsHost:            hostID == body.PlayerID,
		AllowBots:         allowBots,
		BattleHost:        res.BattleHost,
		BattleTCPPort:     res.BattleTcpPort,
		BattleWSPort:      res.BattleWsPort,
		BattleWSTLS:       s.cfg.PublicWSTLS,
		TicketPayloadB64:  base64.StdEncoding.EncodeToString(res.TicketPayload),
		TicketSigB64:      base64.StdEncoding.EncodeToString(res.TicketSignature),
		TicketDeadlineSec: res.TicketDeadlineSec,
	})
}

func (s *Server) acceptTCPLoop() {
	for {
		conn, err := s.tcpLn.Accept()
		if err != nil {
			return
		}
		go s.serveTCPConn(conn)
	}
}

type tcpSender struct {
	mu   sync.Mutex
	conn net.Conn
}

func (t *tcpSender) SendProto(msg proto.Message) error {
	raw, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_ = t.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = t.conn.Write(raw)
	return err
}

func (t *tcpSender) Close() error { return t.conn.Close() }

type wsSender struct {
	ws *codec.WSConn
}

func (w *wsSender) SendProto(msg proto.Message) error {
	raw, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	return w.ws.WriteBinaryMessage(raw)
}

func (w *wsSender) Close() error { return w.ws.Close() }

const battleSessionIdleTimeout = 90 * time.Second

func (s *Server) serveTCPConn(conn net.Conn) {
	defer conn.Close()
	ip := extractAddrIP(conn.RemoteAddr())
	if !s.guard.AcquireConn(ip) {
		return
	}
	defer s.guard.ReleaseConn(ip)
	sender := &tcpSender{conn: conn}
	s.runSessionLoop(sender, func() (codec.Frame, error) {
		_ = conn.SetReadDeadline(time.Now().Add(battleSessionIdleTimeout))
		fr, err := codec.ReadStreamFrame(conn)
		if err == nil && len(fr.Payload) > MaxBattleFrameBytes {
			return codec.Frame{}, fmt.Errorf("frame payload exceeds %d bytes", MaxBattleFrameBytes)
		}
		return fr, err
	})
}

func (s *Server) handleWSConnection(w http.ResponseWriter, r *http.Request) {
	ip := extractClientIP(r)
	if !s.guard.AcquireConn(ip) {
		http.Error(w, "too many concurrent connections from IP", http.StatusTooManyRequests)
		return
	}
	defer s.guard.ReleaseConn(ip)
	ws, err := codec.UpgradeWebSocket(w, r)
	if err != nil {
		return
	}
	defer ws.Close()
	sender := &wsSender{ws: ws}
	s.runSessionLoop(sender, func() (codec.Frame, error) {
		_ = ws.SetReadDeadline(time.Now().Add(battleSessionIdleTimeout))
		msg, err := ws.ReadBinaryMessage()
		if err != nil {
			return codec.Frame{}, err
		}
		if len(msg) > MaxBattleFrameBytes {
			return codec.Frame{}, fmt.Errorf("ws message exceeds %d bytes", MaxBattleFrameBytes)
		}
		frame, _, err := codec.DecodeFrameBytes(msg)
		return frame, err
	})
}

func (s *Server) runSessionLoop(sender room.Sender, nextFrame func() (codec.Frame, error)) {
	var activeRoom *room.Room
	var seatIdx uint32
	verified := false
	explicitLeave := false
	defer func() {
		if verified {
			s.manager.Detach(activeRoom, seatIdx, sender, explicitLeave)
		}
	}()

	for {
		frame, err := nextFrame()
		if err != nil {
			return
		}

		if !verified {
			if frame.TypeName != "fishing.FishingTokenVerifyRequest" && frame.TypeName != "FishingTokenVerifyRequest" {
				_ = sender.SendProto(&fishingpb.FishingErrorNotify{Code: 401, Message: "expected FishingTokenVerifyRequest first"})
				return
			}
			var req fishingpb.FishingTokenVerifyRequest
			if err := proto.Unmarshal(frame.Payload, &req); err != nil {
				return
			}
			r, idx, resp := s.manager.VerifyAndAttach(&req, sender)
			_ = sender.SendProto(resp)
			if !resp.Success {
				return
			}
			activeRoom = r
			seatIdx = idx
			verified = true
			continue
		}

		switch frame.TypeName {
		case "fishing.FishingHeartbeatRequest", "FishingHeartbeatRequest":
			var req fishingpb.FishingHeartbeatRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				_ = sender.SendProto(&fishingpb.FishingHeartbeatResponse{
					Seq:          req.Seq,
					ServerTimeMs: uint64(time.Now().UnixMilli()),
				})
			}
		case "fishing.FishingFireRequest", "FishingFireRequest":
			var req fishingpb.FishingFireRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				if errMsg, ok := s.manager.HandleFire(activeRoom, seatIdx, &req); !ok && errMsg != nil {
					_ = sender.SendProto(errMsg)
				}
			}
		case "fishing.FishingHitRequest", "FishingHitRequest":
			var req fishingpb.FishingHitRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				s.manager.HandleHit(activeRoom, seatIdx, &req)
			}
		case "fishing.FishingSwitchCannonRequest", "FishingSwitchCannonRequest":
			var req fishingpb.FishingSwitchCannonRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				s.manager.HandleSwitchCannon(activeRoom, seatIdx, &req)
			}
		case "fishing.FishingCastSkillRequest", "FishingCastSkillRequest":
			var req fishingpb.FishingCastSkillRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				if errMsg := s.manager.HandleCastSkill(activeRoom, seatIdx, &req); errMsg != nil {
					_ = sender.SendProto(errMsg)
				}
			}
		case "fishing.FishingEmoteRequest", "FishingEmoteRequest":
			var req fishingpb.FishingEmoteRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				s.manager.HandleEmote(activeRoom, seatIdx, &req)
			}
		case "fishing.FishingFireSwordRequest", "FishingFireSwordRequest":
			var req fishingpb.FishingFireSwordRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				if errMsg := s.manager.HandleFireSword(activeRoom, seatIdx, &req); errMsg != nil {
					_ = sender.SendProto(errMsg)
				}
			}
		case "fishing.FishingSwordBurstRequest", "FishingSwordBurstRequest":
			var req fishingpb.FishingSwordBurstRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				s.manager.HandleSwordBurst(activeRoom, seatIdx, &req)
			}
		case "fishing.FishingRedPacketClaimRequest", "FishingRedPacketClaimRequest":
			var req fishingpb.FishingRedPacketClaimRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				resp := s.manager.HandleRedPacketClaim(activeRoom, seatIdx, &req)
				if resp != nil && !resp.Success {
					_ = sender.SendProto(resp)
				}
			}
		case "fishing.FishingCloneVoteRequest", "FishingCloneVoteRequest":
			var req fishingpb.FishingCloneVoteRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				s.manager.HandleCloneVote(activeRoom, seatIdx, &req)
			}
		case "fishing.FishingLeaveTableRequest", "FishingLeaveTableRequest":
			explicitLeave = true
			resp := s.manager.Detach(activeRoom, seatIdx, sender, true)
			verified = false
			_ = sender.SendProto(resp)
			return
		}
	}
}
