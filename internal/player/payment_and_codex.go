package player

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CodexMilestoneSpec defines a 0-cost, 0-stat pure cosmetic collector milestone for the 36-fish Encyclopedia.
type CodexMilestoneSpec struct {
	TargetSpecies int    `json:"target_species"` // 12, 24, 36
	Title         string `json:"title"`
	Description   string `json:"description"`
	CosmeticID    string `json:"cosmetic_id"`
	IconID        string `json:"icon_id"`
	RewardCoins   int64  `json:"reward_coins"`
	RewardShells  uint32 `json:"reward_shells"`
	CombatBonus   int    `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
}

var CodexMilestoneCatalog = []CodexMilestoneSpec{
	{
		TargetSpecies: 12,
		Title:         "图鉴 12 种 · 灵海博物客",
		Description:   "累计发现 12 种灵鱼免费领取永久纯外观称号「灵海博物客」（0 数值）",
		CosmeticID:    "cos_title_fish_scholar",
		IconID:        "icons/book",
		RewardCoins:   6000,
		RewardShells:  15,
	},
	{
		TargetSpecies: 24,
		Title:         "图鉴 24 种 · 珊瑚御海框",
		Description:   "累计发现 24 种灵鱼免费领取永久纯外观头像框「珊瑚御海框」（0 数值）",
		CosmeticID:    "cos_frame_coral_collector",
		IconID:        "icons/pearl",
		RewardCoins:   15000,
		RewardShells:  30,
	},
	{
		TargetSpecies: 36,
		Title:         "全图鉴 36 种 · 四海图鉴宗师",
		Description:   "集齐全部 36 种灵鱼免费领取永久纯外观称号「四海图鉴宗师」（0 数值）",
		CosmeticID:    "cos_title_sea_encyclopedia",
		IconID:        "icons/achievement",
		RewardCoins:   36000,
		RewardShells:  60,
	},
}

// ClaimCodexMilestone grants a free 0-stat collector cosmetic when the player discovers 12/24/36 unique species.
func (s *Store) ClaimCodexMilestone(playerID uint64, targetSpecies int) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)

	var spec *CodexMilestoneSpec
	for i := range CodexMilestoneCatalog {
		if CodexMilestoneCatalog[i].TargetSpecies == targetSpecies {
			spec = &CodexMilestoneCatalog[i]
			break
		}
	}
	if spec == nil {
		return Profile{}, "", errors.New("无效的图鉴里程碑档位")
	}
	for _, claimed := range p.CodexMilestonesClaimed {
		if claimed == targetSpecies {
			return cloneProfile(p), "", errors.New("该档图鉴里程碑奖励已领取")
		}
	}
	discovered := len(p.Encyclopedia)
	if discovered < spec.TargetSpecies {
		return Profile{}, "", fmt.Errorf("已发现 %d/%d 种灵鱼，尚差 %d 种", discovered, spec.TargetSpecies, spec.TargetSpecies-discovered)
	}

	p.CodexMilestonesClaimed = append(p.CodexMilestonesClaimed, spec.TargetSpecies)
	grantCosmeticLocked(p, spec.CosmeticID)
	p.Coins += spec.RewardCoins
	p.Shells += spec.RewardShells
	p.Bag["shell"] += spec.RewardShells
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("达成【%s】！免费获赠纯外观 + %d 灵币 + %d 灵贝（0 数值）！", spec.Title, spec.RewardCoins, spec.RewardShells), nil
}

// CanUseTableRoomTheme verifies whether a seated player may switch the live shared table visual theme.
// Granted by: owning the theme, active 1h trial, active Light Card, or PC/Steam Host Party DLC.
func (s *Store) CanUseTableRoomTheme(playerID uint64, themeID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return "", false
	}
	ensureMonetizationFieldsLocked(p)
	if themeID == "" {
		return p.DisplayName, true
	}
	item := findCosmetic(themeID)
	if item == nil || item.Slot != "room_theme" {
		return "", false
	}
	nowMs := time.Now().UnixMilli()
	if hasString(p.OwnedCosmetics, themeID) {
		return p.DisplayName, true
	}
	if exp, ok := p.ActiveCosmeticTrials[themeID]; ok && exp > nowMs {
		return p.DisplayName, true
	}
	if p.LightCardExpiresAtMs > nowMs {
		return p.DisplayName, true
	}
	if p.Entitlements["dlc_host_party_pack"] || p.Entitlements["dlc_spring_palace_pack"] {
		return p.DisplayName, true
	}
	return "", false
}

// PaymentOrderRecord tracks idempotent purchase requests & supports clean platform chargeback reversal.
type PaymentOrderRecord struct {
	RequestID      string `json:"request_id"`
	PlayerID       uint64 `json:"player_id"`
	Action         string `json:"action"` // "unlock_entitlement" | "buy_light_card" | "unlock_pass_book" | "buy_choice_box"
	TargetID       string `json:"target_id"`
	GrantedItemID  string `json:"granted_item_id,omitempty"`
	Channel        string `json:"channel,omitempty"`
	ReceiptHash    string `json:"receipt_hash,omitempty"`
	BonusJade      int64  `json:"bonus_jade,omitempty"` // jade granted with the purchase, clawed back on reversal
	Status         string `json:"status"` // "PENDING" | "SETTLED" | "REVERSED"
	Message        string `json:"message"`
	CreatedAtSec   int64  `json:"created_at_sec"`
	ReversedAtSec  int64  `json:"reversed_at_sec,omitempty"`
	ReverseReason  string `json:"reverse_reason,omitempty"`
}

// VerifyPurchaseReceipt is the unified platform receipt verification seam (Steam / Apple / Google / WeChat / Douyin).
// In local/dev sandbox mode (requireStrict=false) empty receipts are accepted; in production (-require-receipt)
// non-empty signed receipts from a known store channel are mandatory.
func VerifyPurchaseReceipt(channel, productID, receiptToken string, requireStrict bool) (string, error) {
	if strings.TrimSpace(productID) == "" {
		return "", errors.New("product_id is required")
	}
	token := strings.TrimSpace(receiptToken)
	ch := strings.ToLower(strings.TrimSpace(channel))
	if !requireStrict && token == "" {
		return "", nil
	}
	if token == "" {
		return "", errors.New("生产模式必须提交有效的平台支付票据 (receipt_token)")
	}
	// shortcut: production deployment plugs platform HTTP/JWS signature verification (Steam CheckAppOwnership, App Store Server API, Google Play Billing, WeChat Midas) here when shipping live store billing
	switch ch {
	case "steam", "wegame", "apple_iap", "google_play", "wechat_midas", "douyin", "taptap":
	case "sandbox", "":
		if requireStrict {
			return "", errors.New("生产模式不接受 sandbox/空支付渠道")
		}
	default:
		return "", fmt.Errorf("不支持的支付渠道：%s", channel)
	}
	if len(token) < 8 {
		return "", errors.New("平台支付票据格式无效（长度不足）")
	}
	sum := sha256.Sum256([]byte(ch + ":" + productID + ":" + token))
	return hex.EncodeToString(sum[:16]), nil
}

// Order reservation outcomes for ReserveIdempotentOrder.
const (
	OrderReserved = iota
	OrderReplay   // same player + request id already settled: return the stored result
	OrderConflict // request id owned by another player, still in flight, or receipt already redeemed
)

// ReserveIdempotentOrder atomically claims a request id (PENDING) before granting, and rejects
// receipts that were already redeemed, so concurrent retries can never grant twice.
func (s *Store) ReserveIdempotentOrder(playerID uint64, requestID, action, targetID, channel, receiptHash string) (*PaymentOrderRecord, Profile, int) {
	reqKey := strings.TrimSpace(requestID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.orders == nil {
		s.orders = make(map[string]*PaymentOrderRecord)
	}
	var prof Profile
	if p, ok := s.players[playerID]; ok {
		prof = cloneProfile(p)
	}
	if rec, ok := s.orders[reqKey]; ok {
		if rec.PlayerID != playerID || rec.Status == "PENDING" {
			return nil, prof, OrderConflict
		}
		cp := *rec
		return &cp, prof, OrderReplay
	}
	if receiptHash != "" {
		// shortcut: linear scan over all orders, add a receiptHash index once order volume reaches ~100k
		for _, rec := range s.orders {
			if rec.ReceiptHash == receiptHash {
				return nil, prof, OrderConflict
			}
		}
	}
	s.orders[reqKey] = &PaymentOrderRecord{
		RequestID: reqKey, PlayerID: playerID, Action: action, TargetID: targetID,
		Channel: channel, ReceiptHash: receiptHash, Status: "PENDING", CreatedAtSec: time.Now().Unix(),
	}
	return nil, prof, OrderReserved
}

// ReleaseIdempotentOrder drops a PENDING reservation whose grant failed.
func (s *Store) ReleaseIdempotentOrder(requestID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec, ok := s.orders[strings.TrimSpace(requestID)]; ok && rec.Status == "PENDING" {
		delete(s.orders, rec.RequestID)
	}
}

// LookupIdempotentOrder checks whether client_request_id was already settled for this player.
func (s *Store) LookupIdempotentOrder(playerID uint64, requestID string) (*PaymentOrderRecord, Profile, bool) {
	reqKey := strings.TrimSpace(requestID)
	if reqKey == "" {
		return nil, Profile{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.orders[reqKey]
	if !ok {
		return nil, Profile{}, false
	}
	if rec.PlayerID != playerID {
		return rec, Profile{}, true
	}
	var prof Profile
	if p, exists := s.players[playerID]; exists {
		prof = cloneProfile(p)
	}
	cp := *rec
	return &cp, prof, true
}

// RecordIdempotentOrder persists a settled purchase in the request ledger so retries never double-charge.
func (s *Store) RecordIdempotentOrder(rec PaymentOrderRecord) {
	reqKey := strings.TrimSpace(rec.RequestID)
	if reqKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.orders == nil {
		s.orders = make(map[string]*PaymentOrderRecord)
	}
	if rec.CreatedAtSec == 0 {
		rec.CreatedAtSec = time.Now().Unix()
	}
	if rec.Status == "" {
		rec.Status = "SETTLED"
	}
	cp := rec
	s.orders[reqKey] = &cp
	s.persistLedgerLocked()
}

// ReversePaymentOrder handles TX_PAYMENT_REVERSAL / store chargeback cleanly without harming normal player coins.
func (s *Store) ReversePaymentOrder(requestID, reason string) (Profile, string, error) {
	reqKey := strings.TrimSpace(requestID)
	if reqKey == "" {
		return Profile{}, "", errors.New("request_id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.orders[reqKey]
	if !ok {
		return Profile{}, "", errors.New("未找到对应订单记录")
	}
	p, exists := s.players[rec.PlayerID]
	if !exists {
		return Profile{}, "", errors.New("订单所属账号不存在")
	}
	if rec.Status == "REVERSED" {
		return cloneProfile(p), "该订单已完成撤单回收，无需重复处理", nil
	}
	ensureMonetizationFieldsLocked(p)
	if reason == "" {
		reason = "渠道退款/撤单回收"
	}

	if rec.BonusJade > 0 {
		p.Jade -= rec.BonusJade // may go negative: refunded jade that was already spent becomes debt
	}
	switch rec.Action {
	case "unlock_entitlement":
		delete(p.Entitlements, rec.TargetID)
		if offer := findEntitlement(rec.TargetID); offer != nil {
			for _, cid := range offer.GrantCosmetics {
				p.OwnedCosmetics = removeString(p.OwnedCosmetics, cid)
				if c := findCosmetic(cid); c != nil && p.EquippedCosmetics[c.Slot] == cid {
					delete(p.EquippedCosmetics, c.Slot)
				}
			}
			if rec.TargetID == "travel_pass_deluxe" {
				delete(p.TravelPassBookDeluxeOwned, DefaultTravelPassBookID)
				syncLegacyVol1PassFieldsLocked(p)
			}
		}
	case "unlock_pass_book":
		delete(p.TravelPassBookDeluxeOwned, rec.TargetID)
		if b := findTravelPassBook(rec.TargetID); b != nil && b.LegacyEntitlement != "" {
			delete(p.Entitlements, b.LegacyEntitlement)
		}
		syncLegacyVol1PassFieldsLocked(p)
	case "buy_light_card":
		p.LightCardExpiresAtMs = 0
	case "buy_choice_box":
		if rec.GrantedItemID != "" {
			p.OwnedCosmetics = removeString(p.OwnedCosmetics, rec.GrantedItemID)
			if c := findCosmetic(rec.GrantedItemID); c != nil && p.EquippedCosmetics[c.Slot] == rec.GrantedItemID {
				delete(p.EquippedCosmetics, c.Slot)
			}
		}
	}

	rec.Status = "REVERSED"
	rec.ReversedAtSec = time.Now().Unix()
	rec.ReverseReason = reason
	p.Mails = append([]MailItem{{
		MailID:    s.nextMailID.Add(1),
		Title:     "渠道退款权益回收通知",
		Body:      fmt.Sprintf("订单 %s（%s）因 %s 已完成权益回收，您的正常灵币与生涯战绩不受影响。", reqKey, rec.TargetID, reason),
		SentAtSec: rec.ReversedAtSec,
		Claimed:   true,
	}}, p.Mails...)
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("订单 %s 对应权益已干净回收（不影响正常灵币与战绩）", reqKey), nil
}
