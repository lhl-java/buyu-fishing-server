package server

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"buyu_fishing/internal/player"
	"buyu_fishing/internal/room"
)

// ============================================================================
// 1. Custom PVE Tactical Templates Workshop (6-char Share Codes) & Slow-Brain Status
// ============================================================================

func (s *Server) handleWorkshopList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"code":      0,
		"templates": s.manager.ListWorkshopTemplates(),
	})
}

func (s *Server) handleWorkshopSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID             uint64  `json:"player_id"`
		DisplayName          string  `json:"display_name"`
		Title                string  `json:"title"`
		SeaZone              uint32  `json:"sea_zone"`
		BotPersonality       string  `json:"bot_personality"`
		TidePaceMult         float64 `json:"tide_pace_mult"`
		BossRageMult         float64 `json:"boss_rage_mult"`
		SuperWeaponMult      float64 `json:"super_weapon_mult"`
		EnableFreeLLMAdvisor bool    `json:"enable_free_llm_advisor"`
		FunMutator           string  `json:"fun_mutator"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof := s.store.GetOrCreate(req.PlayerID, req.DisplayName, 0)
	tpl, err := s.manager.SaveWorkshopTemplate(req.PlayerID, prof.DisplayName, room.PveWorkshopTemplate{
		Title:                req.Title,
		SeaZone:              req.SeaZone,
		BotPersonality:       req.BotPersonality,
		TidePaceMult:         req.TidePaceMult,
		BossRageMult:         req.BossRageMult,
		SuperWeaponMult:      req.SuperWeaponMult,
		EnableFreeLLMAdvisor: req.EnableFreeLLMAdvisor,
		FunMutator:           req.FunMutator,
	})
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	s.guard.Audit("workshop_save", req.PlayerID, extractClientIP(r), tpl.Code, "", "OK", tpl.Title)
	writeJSON(w, map[string]any{
		"code":          0,
		"template_code": tpl.Code,
		"template":      tpl,
		"message":       fmt.Sprintf("已生成 6 位工坊分享码【%s】！发给好友或直播间观众即可一键开黑挑战", tpl.Code),
	})
}

func (s *Server) handlePreviewShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ShareCode string `json:"share_code"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	kind, sea, ok := s.manager.PreviewShare(req.ShareCode)
	if !ok {
		writeJSON(w, map[string]any{"code": 404, "error": "分享码无效或房间已结束"})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "share_kind": kind, "sea_zone": sea})
}

func (s *Server) handleJoinBySixCharCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		DisplayName   string `json:"display_name"`
		PortraitIndex uint32 `json:"portrait_index"`
		ShareCode     string `json:"share_code"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, kind, msg, err := s.manager.JoinBySixCharCode(
		r.Context(), req.PlayerID, req.DisplayName, req.PortraitIndex, req.ShareCode,
		s.cfg.PublicHost, s.TCPPort(), s.AdvertisedWSPort(),
	)
	if err != nil {
		writeJSON(w, map[string]any{"code": 404, "error": err.Error()})
		return
	}
	duration := uint64(0)
	if kind == "seed_duel" {
		duration = room.BlitzDurationMs / 1000
	}
	writeJSON(w, map[string]any{
		"code":                0,
		"share_kind":          kind,
		"duration_sec":        duration,
		"message":             msg,
		"room_id":             res.RoomId,
		"room_code":           s.manager.GetRoomCode(res.RoomId),
		"sea_zone":            uint32(res.SeaZone),
		"seat_index":          res.SeatIndex,
		"battle_host":         res.BattleHost,
		"battle_tcp_port":     res.BattleTcpPort,
		"battle_ws_port":      res.BattleWsPort,
		"battle_ws_tls":       s.cfg.PublicWSTLS,
		"ticket_payload":      base64.StdEncoding.EncodeToString(res.TicketPayload),
		"ticket_signature":    base64.StdEncoding.EncodeToString(res.TicketSignature),
		"ticket_deadline_sec": res.TicketDeadlineSec,
	})
}

func (s *Server) handleTriggerCoopUltimate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		RoomID   uint64 `json:"room_id"`
		PlayerID uint64 `json:"player_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, err := s.manager.TriggerDragonSoulCoopUltimate(req.RoomID, req.PlayerID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{
		"code":    0,
		"result":  res,
		"message": fmt.Sprintf("【四海龙魂合击阵】爆发！%s，横扫 %d 条灵鱼，斩获 +%d 灵币！", res.PartnerSummary, res.SweptFishCount, res.TotalBonusCoins),
	})
}

func (s *Server) handleBlitzStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID      uint64 `json:"player_id"`
		DisplayName   string `json:"display_name"`
		PortraitIndex uint32 `json:"portrait_index"`
		SeaZone       uint32 `json:"sea_zone"`
		DuelCode      string `json:"duel_code"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, duel, roomCode, err := s.manager.StartBlitzClimaxRoom(
		r.Context(), req.PlayerID, req.DisplayName, req.PortraitIndex, req.SeaZone, req.DuelCode,
		s.cfg.PublicHost, s.TCPPort(), s.AdvertisedWSPort(),
	)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{
		"code":                0,
		"room_id":             res.RoomId,
		"room_code":           roomCode,
		"sea_zone":            uint32(res.SeaZone),
		"seat_index":          res.SeatIndex,
		"duration_sec":        room.BlitzDurationMs / 1000,
		"duel_challenger":     duel.ChallengerName,
		"duel_target_score":   duel.TargetScore,
		"battle_host":         res.BattleHost,
		"battle_tcp_port":     res.BattleTcpPort,
		"battle_ws_port":      res.BattleWsPort,
		"battle_ws_tls":       s.cfg.PublicWSTLS,
		"ticket_payload":      base64.StdEncoding.EncodeToString(res.TicketPayload),
		"ticket_signature":    base64.StdEncoding.EncodeToString(res.TicketSignature),
		"ticket_deadline_sec": res.TicketDeadlineSec,
	})
}

func (s *Server) handleBlitzSettle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		RoomID   uint64 `json:"room_id"`
		PlayerID uint64 `json:"player_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, err := s.manager.SettleBlitzAndIssueDuelCode(req.RoomID, req.PlayerID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	expiredTrials := s.store.ExpireMatchTrials(req.PlayerID)
	writeJSON(w, map[string]any{
		"code":                 0,
		"result":               res,
		"duel_code":            res.DuelCode,
		"expired_match_trials": expiredTrials,
		"profile":              s.store.GetOrCreate(req.PlayerID, "", 0),
	})
}

func (s *Server) handleFreeLLMStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"code":      0,
		"providers": s.manager.FreeLLMStatus(),
	})
}

// ============================================================================
// 2. Companion Pets 1-Match Trial, 8.5-Fold Bundle Quote & 45s Tutorial Persistence
// ============================================================================

func (s *Server) handleStartMatchTrial(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID   uint64 `json:"player_id"`
		CosmeticID string `json:"cosmetic_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, msg, err := s.store.StartMatchTrial(req.PlayerID, req.CosmeticID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error(), "profile": prof})
		return
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

func (s *Server) handleBundleQuote(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	bundleID := strings.TrimSpace(r.URL.Query().Get("bundle_id"))
	if pid == 0 || bundleID == "" {
		writeJSON(w, map[string]any{"code": 400, "error": "player_id and bundle_id are required"})
		return
	}
	quote, err := s.store.QuoteCosmeticBundle(pid, bundleID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "quote": quote})
}

func (s *Server) handlePlayerTutorialUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID    uint64 `json:"player_id"`
		Action      string `json:"action"` // "skip" | "complete" | "replay" | "step" | "prefs"
		Step        uint32 `json:"step"`
		Theme       string `json:"theme"`
		Orientation string `json:"orientation"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	prof, msg, err := s.store.UpdateTutorialAndPrefs(req.PlayerID, req.Action, req.Step, req.Theme, req.Orientation)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
}

// ============================================================================
// 3. Real Channel SDK Auth, Payment Order/Webhook Verification & Ad S2S Callback
// ============================================================================

func (s *Server) handleChannelLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Channel       string `json:"channel"`      // "wechat" | "douyin" | "steam" | "apple" | "google"
		AuthCode      string `json:"auth_code"`    // js_code / code / steam_ticket / id_token
		DisplayName   string `json:"display_name"`
		PortraitIndex uint32 `json:"portrait_index"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	ident, err := s.channelGW.VerifyChannelLogin(req.Channel, req.AuthCode, req.DisplayName)
	if err != nil {
		s.guard.Audit("channel_login", 0, extractClientIP(r), req.Channel, "", "AUTH_FAILED", err.Error())
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]any{"code": 401, "error": err.Error()})
		return
	}
	prof := s.store.GetOrCreate(ident.PlayerID, ident.DisplayName, req.PortraitIndex)
	tok := s.issueSessionToken(ident.PlayerID)
	s.guard.Audit("channel_login", ident.PlayerID, extractClientIP(r), ident.Channel, "", "OK", ident.AuthMode)
	writeJSON(w, map[string]any{
		"code":          0,
		"session_token": tok,
		"identity":      ident,
		"profile":       prof,
		"server_time":   time.Now().UnixMilli(),
	})
}

func (s *Server) handlePayCreateOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	if s.effectiveChannelMode(r) == "cn_no_isbn_minigame" {
		writeJSON(w, map[string]any{"code": 403, "error": "当前无版号小游戏模式已物理关闭真钱充值与下单"})
		return
	}
	var req struct {
		PlayerID        uint64 `json:"player_id"`
		ProductKind     string `json:"product_kind"` // "entitlement" | "pass_book" | "light_card"
		ProductID       string `json:"product_id"`
		Channel         string `json:"channel"`
		ClientRequestID string `json:"client_request_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	orderID := strings.TrimSpace(req.ClientRequestID)
	if orderID == "" {
		orderID = fmt.Sprintf("ORD-%d-%d", req.PlayerID, time.Now().UnixMilli())
	}
	signPayload := fmt.Sprintf("%s:%d:%s:%s:%s", orderID, req.PlayerID, req.Channel, req.ProductKind, req.ProductID)
	s.guard.Audit("pay_create_order", req.PlayerID, extractClientIP(r), req.ProductID, orderID, "CREATED", req.Channel)
	resp := map[string]any{
		"code":        0,
		"order_id":    orderID,
		"pay_mode":    string(s.channelGW.PayMode),
		"player_id":   req.PlayerID,
		"product_id":  req.ProductID,
		"channel":     req.Channel,
		"created_sec": time.Now().Unix(),
	}
	if s.cfg.Dev {
		resp["sandbox_callback_payload"] = signPayload
		resp["sandbox_signature"] = s.channelGW.ComputeWebhookSignature(signPayload)
	}
	writeJSON(w, resp)
}

func (s *Server) handlePayWebhookCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		OrderID      string `json:"order_id"`
		PlayerID     uint64 `json:"player_id"`
		Channel      string `json:"channel"`
		ProductKind  string `json:"product_kind"` // "entitlement" | "pass_book" | "light_card" | "refund"
		ProductID    string `json:"product_id"`
		ReceiptToken string `json:"receipt_token"`
		RefundReason string `json:"refund_reason,omitempty"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	signPayload := fmt.Sprintf("%s:%d:%s:%s:%s", req.OrderID, req.PlayerID, req.Channel, req.ProductKind, req.ProductID)
	if err := s.channelGW.VerifyWebhookSignature(signPayload, r.Header.Get("X-Channel-Signature")); err != nil {
		s.guard.Audit("pay_webhook", req.PlayerID, extractClientIP(r), req.ProductID, req.OrderID, "SIG_REJECTED", err.Error())
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]any{"code": 401, "error": err.Error()})
		return
	}
	if req.ProductKind == "refund" {
		prof, msg, err := s.store.ReversePaymentOrder(req.OrderID, req.RefundReason)
		if err != nil {
			writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
			return
		}
		s.manager.RefreshLiveSeatCosmetics(prof.PlayerID)
		s.guard.Audit("pay_refund_webhook", prof.PlayerID, extractClientIP(r), req.ProductID, req.OrderID, "OK", msg)
		writeJSON(w, map[string]any{"code": 0, "message": msg, "profile": prof})
		return
	}
	if req.ReceiptToken == "" {
		req.ReceiptToken = "wh-verified-" + req.OrderID
	}
	ok := s.settlePaidOrder(w, paidOrder{
		playerID: req.PlayerID, requestID: req.OrderID, action: "webhook_" + req.ProductKind,
		productID: req.ProductID, channel: req.Channel, receipt: req.ReceiptToken,
	}, func() (player.Profile, string, string, error) {
		switch req.ProductKind {
		case "pass_book":
			p, m, err := s.store.UnlockTravelPassBookDeluxe(req.PlayerID, req.ProductID)
			return p, m, req.ProductID, err
		case "light_card":
			p, m, err := s.store.BuyLightCard(req.PlayerID, req.ProductID)
			return p, m, req.ProductID, err
		default:
			p, m, err := s.store.UnlockEntitlement(req.PlayerID, req.ProductID, req.Channel)
			return p, m, req.ProductID, err
		}
	})
	if ok {
		s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
		s.guard.Audit("pay_webhook", req.PlayerID, extractClientIP(r), req.ProductID, req.OrderID, "OK", req.Channel)
	}
}

func (s *Server) handlePayReconcile(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	orderID := strings.TrimSpace(r.URL.Query().Get("order_id"))
	if pid == 0 || orderID == "" {
		writeJSON(w, map[string]any{"code": 400, "error": "player_id and order_id are required"})
		return
	}
	rec, prof, found := s.store.LookupIdempotentOrder(pid, orderID)
	if !found || rec == nil || rec.PlayerID != pid {
		writeJSON(w, map[string]any{"code": 404, "settled": false, "error": "order not found"})
		return
	}
	writeJSON(w, map[string]any{
		"code":    0,
		"settled": rec.Status == "SETTLED",
		"status":  rec.Status,
		"order":   rec,
		"profile": prof,
	})
}

func (s *Server) handleRewardedAdCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		AdTransID string `json:"ad_trans_id"`
		PlayerID  uint64 `json:"player_id"`
		Placement string `json:"placement"`
		TargetID  string `json:"target_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	// Check permanent Ad-Free Privilege Card first: skips ad verification cleanly!
	profCheck := s.store.GetOrCreate(req.PlayerID, "", 0)
	hasAdFree := profCheck.Entitlements["ad_free_forever"]
	if !hasAdFree {
		signPayload := fmt.Sprintf("ad:%s:%d:%s", req.AdTransID, req.PlayerID, req.Placement)
		if err := s.channelGW.VerifyWebhookSignature(signPayload, r.Header.Get("X-Channel-Signature")); err != nil {
			s.guard.Audit("ad_callback", req.PlayerID, extractClientIP(r), req.Placement, req.AdTransID, "SIG_REJECTED", err.Error())
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]any{"code": 401, "error": err.Error()})
			return
		}
	}
	prof, adSkipped, deltaCoins, rem, msg, err := s.store.ClaimVoluntaryAdPlacement(req.PlayerID, req.Placement, req.TargetID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error(), "profile": prof})
		return
	}
	if deltaCoins > 0 {
		s.manager.CreditLiveSeatCoins(req.PlayerID, deltaCoins)
	}
	s.manager.RefreshLiveSeatCosmetics(req.PlayerID)
	s.guard.Audit("ad_callback", req.PlayerID, extractClientIP(r), req.Placement, req.AdTransID, "OK", fmt.Sprintf("skipped=%v", adSkipped))
	writeJSON(w, map[string]any{
		"code":        0,
		"ad_skipped":  adSkipped,
		"remaining":   rem,
		"delta_coins": deltaCoins,
		"message":     msg,
		"profile":     prof,
	})
}
