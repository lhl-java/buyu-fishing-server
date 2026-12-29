package player

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	DefaultFreeCompanionPetID = "cos_pet_default_xuangui"
	SlotCompanionPet          = "companion_pet"
)

// BundleQuotePayload provides a Steam-style prorated bundle quote with anti-race signature.
type BundleQuotePayload struct {
	BundleID         string   `json:"bundle_id"`
	Title            string   `json:"title"`
	Currency         string   `json:"currency"`
	DiscountPct      int      `json:"discount_pct"`
	OriginalTotal    int64    `json:"original_total"`
	MissingOrigTotal int64    `json:"missing_orig_total"`
	QuotedPrice      int64    `json:"quoted_price"`
	OwnedIDs         []string `json:"owned_ids"`
	MissingIDs       []string `json:"missing_ids"`
	QuoteSignature   string   `json:"quote_signature"`
}

func init() {
	// Register 0-stat Companion Pets (everyone gets free default starter pet; impulse/mid-tier pets are pure visual emotion)
	// and 8.5-fold (15% off) Steam-style prorated companion gift bundle before ethical invariants run.
	v6Cosmetics := []CosmeticItem{
		{
			ID:             DefaultFreeCompanionPetID,
			Slot:           SlotCompanionPet,
			Title:          "灵汐小玄龟 · 默认陪伴灵宠",
			Description:    "全员免费赠送的 0 数值默认陪伴灵宠！同屏驻守炮台旁喝彩，单人局更可对等协同触发四海龙魂合击阵（100% 公平）",
			IconID:         "themes/shared/pet-xuangui",
			Currency:       "jade",
			Price:          0,
			CombatBonus:    0,
			StatBonus:      "0 数值加成（全员免费默认伴宠）",
			BadgeText:      "玄龟相伴",
			TrialSupported: false,
		},
		{
			ID:             "cos_pet_fortune_koi",
			Slot:           SlotCompanionPet,
			Title:          "锦鲤团团 · 招财陪伴灵宠",
			Description:    "破冰人气 0 数值伴宠：炮台侧畔吐金泡欢呼、爆金翻跃庆祝、房间座位与结算战绩卡全程同框（支持 1 局免费试带）",
			IconID:         "themes/shared/pet-fortune-koi",
			Currency:       "jade",
			Price:          60, // ~¥6 破冰档
			CombatBonus:    0,
			StatBonus:      "0 数值加成（纯外观陪伴灵宠）",
			BadgeText:      "锦鲤伴游",
			TrialSupported: true,
		},
		{
			ID:             "cos_pet_jade_qilin",
			Slot:           SlotCompanionPet,
			Title:          "青玉小瑞麟 · 仙海陪伴灵宠",
			Description:    "道家 Q 版祥瑞 0 数值伴宠：Boss 破绽昂首助威、满屏合击踏云喝彩、结算 MVP 专属同框演出（支持 1 局免费试带）",
			IconID:         "themes/shared/pet-jade-qilin",
			Currency:       "jade",
			Price:          168, // ~¥18-28 中坚档
			CombatBonus:    0,
			StatBonus:      "0 数值加成（纯外观陪伴灵宠）",
			BadgeText:      "瑞麟呈祥",
			TrialSupported: true,
		},
		{
			ID:             "cos_pet_crystal_kun",
			Slot:           SlotCompanionPet,
			Title:          "琉璃幻海鲲 · 伴宠",
			Description:    "深海琉璃珊瑚风 0 数值伴宠：晶莹流光鳍翼随连击律动，房间座位与分享战报卡梦幻同框（支持 1 局免费试带）",
			IconID:         "themes/shared/pet-crystal-kun",
			Currency:       "jade",
			Price:          228, // ~¥38 典藏伴宠档
			CombatBonus:    0,
			StatBonus:      "0 数值加成（纯外观陪伴灵宠）",
			BadgeText:      "幻鲲同游",
			TrialSupported: true,
		},
	}
	for _, c := range v6Cosmetics {
		if findCosmetic(c.ID) == nil {
			CosmeticCatalog = append(CosmeticCatalog, c)
		}
	}

	// Steam-style 8.5-fold (DiscountPct = 15 => 85% price) Companion Pet Trio Bundle with automatic owned-item deduction
	if findCosmeticBundle("bundle_companion_pets_85") == nil {
		orig := int64(60 + 168 + 228) // 456
		CosmeticBundleCatalog = append(CosmeticBundleCatalog, CosmeticBundle{
			ID:            "bundle_companion_pets_85",
			Title:         "仙海灵宠团圆礼盒（8.5 折缺口补齐）",
			Description:   "一次集齐锦鲤团团、青玉小瑞麟、琉璃幻海鲲 3 只 0 数值陪伴灵宠；已拥有单品自动按 8.5 折扣减差价！",
			IconID:        "themes/shared/pet-fortune-koi",
			Currency:      "jade",
			OriginalPrice: orig,
			BundlePrice:   orig * 85 / 100, // 387 (exact 8.5 fold)
			DiscountPct:   15,
			CombatBonus:   0,
			CosmeticIDs:   []string{"cos_pet_fortune_koi", "cos_pet_jade_qilin", "cos_pet_crystal_kun"},
		})
	}
}

func ensureV6CompanionAndTutorialLocked(p *Profile) {
	if p.EquippedCosmetics == nil {
		p.EquippedCosmetics = make(map[string]string)
	}
	// Guarantee 100% of players have the free starter companion pet equipped by default (without polluting purchased/gifted OwnedCosmetics)
	if p.EquippedCosmetics[SlotCompanionPet] == "" {
		p.EquippedCosmetics[SlotCompanionPet] = DefaultFreeCompanionPetID
	}
	if p.ActiveMatchTrials == nil {
		p.ActiveMatchTrials = make(map[string]string)
	}
	if p.PreferredTheme == "" {
		p.PreferredTheme = "dao_q"
	}
	if p.PreferredOrientation == "" {
		p.PreferredOrientation = "landscape"
	}
}

func revokedGiftBitForTarget(targetID string) uint64 {
	sum := sha256.Sum256([]byte("gift-hardgate:" + targetID))
	bit := uint(sum[0]) % 63 // keep within positive int64/uint64 bit positions 0..62
	return uint64(1) << bit
}

func markRevokedGiftHardGateLocked(p *Profile, targetID string) {
	if targetID == "" {
		return
	}
	p.RevokedGiftBitmap |= revokedGiftBitForTarget(targetID)
	if !hasString(p.RevokedGiftTargets, targetID) {
		p.RevokedGiftTargets = append(p.RevokedGiftTargets, targetID)
	}
}

func clearRevokedGiftHardGateIfPurchasedLocked(p *Profile, targetID string) {
	if len(p.RevokedGiftTargets) == 0 {
		return
	}
	p.RevokedGiftTargets = removeString(p.RevokedGiftTargets, targetID)
	// Recompute bitmap cleanly from remaining revoked targets
	var bm uint64
	for _, tid := range p.RevokedGiftTargets {
		bm |= revokedGiftBitForTarget(tid)
	}
	p.RevokedGiftBitmap = bm
}

func isBlockedByRevokedGiftHardGateLocked(p *Profile, targetID string) bool {
	if p.RevokedGiftBitmap == 0 {
		return false
	}
	if (p.RevokedGiftBitmap & revokedGiftBitForTarget(targetID)) == 0 {
		return false
	}
	return hasString(p.RevokedGiftTargets, targetID) && !hasString(p.OwnedCosmetics, targetID)
}

// StartMatchTrial activates Axe #1: 1-match free try-on / try-bring (auto-reclaimed on settlement / table leave, NEVER permanent).
func (s *Store) StartMatchTrial(playerID uint64, cosmeticID string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	ensureV6CompanionAndTutorialLocked(p)

	item := findCosmetic(cosmeticID)
	if item == nil {
		return Profile{}, "", errors.New("外观或陪伴灵宠不存在")
	}
	if hasString(p.OwnedCosmetics, item.ID) {
		p.EquippedCosmetics[item.Slot] = item.ID
		s.persistLocked()
		return cloneProfile(p), fmt.Sprintf("您已永久拥有「%s」，已为您直接装备！", item.Title), nil
	}
	if hasString(p.MatchTrialUsed, item.ID) {
		return cloneProfile(p), "", errors.New("该外观/伴宠已体验过 1 局免费试带，可直接明码收藏或用 8.5 折礼盒补齐")
	}
	p.MatchTrialUsed = append(p.MatchTrialUsed, item.ID)
	p.ActiveMatchTrials[item.Slot] = item.ID
	p.LastExpiredMatchTrials = removeString(p.LastExpiredMatchTrials, item.ID)
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已开启「%s」本局免费试带（结算离桌自动回收，0 数值加成）！", item.Title), nil
}

// ExpireMatchTrials reclaims all active 1-match trials upon leaving table or finishing a match,
// recording the reclaimed IDs so the client can surface a polite 1-click collection prompt.
func (s *Store) ExpireMatchTrials(playerID uint64) (expiredIDs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok || len(p.ActiveMatchTrials) == 0 {
		return nil
	}
	ensureV6CompanionAndTutorialLocked(p)
	for slot, cid := range p.ActiveMatchTrials {
		expiredIDs = append(expiredIDs, cid)
		delete(p.ActiveMatchTrials, slot)
	}
	sort.Strings(expiredIDs)
	p.LastExpiredMatchTrials = append([]string(nil), expiredIDs...)
	// Restore default free companion pet if pet slot was on trial and no owned pet is equipped
	if p.EquippedCosmetics[SlotCompanionPet] == "" || !hasString(p.OwnedCosmetics, p.EquippedCosmetics[SlotCompanionPet]) {
		p.EquippedCosmetics[SlotCompanionPet] = DefaultFreeCompanionPetID
	}
	s.persistLocked()
	return expiredIDs
}

// GetEquippedCompanionPet returns the player's effective 0-stat companion pet (1-match trial > 1h trial > equipped > default free玄龟).
func (s *Store) GetEquippedCompanionPet(playerID uint64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return DefaultFreeCompanionPetID
	}
	ensureMonetizationFieldsLocked(p)
	ensureV6CompanionAndTutorialLocked(p)
	if cid := resolveEffectiveSlotCosmeticLocked(p, SlotCompanionPet, time.Now().UnixMilli()); cid != "" {
		return cid
	}
	return DefaultFreeCompanionPetID
}

func computeBundleQuoteLocked(p *Profile, bundle *CosmeticBundle) BundleQuotePayload {
	var ownedIDs, missingIDs []string
	var origTotal, missingOrig int64
	for _, cid := range bundle.CosmeticIDs {
		item := findCosmetic(cid)
		if item == nil {
			continue
		}
		origTotal += item.Price
		if hasString(p.OwnedCosmetics, cid) {
			ownedIDs = append(ownedIDs, cid)
		} else {
			missingIDs = append(missingIDs, cid)
			missingOrig += item.Price
		}
	}
	sort.Strings(ownedIDs)
	sort.Strings(missingIDs)
	if origTotal == 0 {
		origTotal = bundle.OriginalPrice
	}
	var quoted int64
	if len(missingIDs) > 0 {
		quoted = missingOrig * int64(100-bundle.DiscountPct) / 100
		if quoted < 1 {
			quoted = 1
		}
		if len(missingIDs) == len(bundle.CosmeticIDs) && bundle.BundlePrice > 0 {
			quoted = bundle.BundlePrice
		}
	}
	sigInput := fmt.Sprintf("quote:%d:%s:%d:%s", p.PlayerID, bundle.ID, quoted, strings.Join(missingIDs, ","))
	sum := sha256.Sum256([]byte(sigInput))
	return BundleQuotePayload{
		BundleID:         bundle.ID,
		Title:            bundle.Title,
		Currency:         bundle.Currency,
		DiscountPct:      bundle.DiscountPct,
		OriginalTotal:    origTotal,
		MissingOrigTotal: missingOrig,
		QuotedPrice:      quoted,
		OwnedIDs:         ownedIDs,
		MissingIDs:       missingIDs,
		QuoteSignature:   hex.EncodeToString(sum[:12]),
	}
}

// QuoteCosmeticBundle computes Axe #2: Steam-style prorated bundle quote + anti-race quote signature.
func (s *Store) QuoteCosmeticBundle(playerID uint64, bundleID string) (BundleQuotePayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return BundleQuotePayload{}, errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	ensureV6CompanionAndTutorialLocked(p)
	bundle := findCosmeticBundle(bundleID)
	if bundle == nil {
		return BundleQuotePayload{}, errors.New("组合包不存在")
	}
	return computeBundleQuoteLocked(p, bundle), nil
}

// BuyCosmeticBundleWithQuote enforces expected_price & quote_signature when provided so concurrent
// single-item unlocks never overcharge or surprise the player.
func (s *Store) BuyCosmeticBundleWithQuote(playerID uint64, bundleID string, expectedPrice int64, quoteSignature string) (Profile, int64, string, error) {
	if expectedPrice > 0 || quoteSignature != "" {
		s.mu.Lock()
		p, ok := s.players[playerID]
		if !ok {
			s.mu.Unlock()
			return Profile{}, 0, "", errors.New("player not found")
		}
		ensureMonetizationFieldsLocked(p)
		ensureV6CompanionAndTutorialLocked(p)
		bundle := findCosmeticBundle(bundleID)
		if bundle == nil {
			s.mu.Unlock()
			return Profile{}, 0, "", errors.New("组合包不存在")
		}
		liveQuote := computeBundleQuoteLocked(p, bundle)
		if (expectedPrice > 0 && liveQuote.QuotedPrice != expectedPrice) ||
			(quoteSignature != "" && liveQuote.QuoteSignature != quoteSignature) {
			cp := cloneProfile(p)
			s.mu.Unlock()
			return cp, liveQuote.QuotedPrice, "", fmt.Errorf("QUOTE_MISMATCH: 套装拥有状态已更新，最新缺口折后价为 %d（请确认最新报价后再购）", liveQuote.QuotedPrice)
		}
		s.mu.Unlock()
	}
	return s.BuyCosmeticBundle(playerID, bundleID)
}

// UpdateTutorialAndPrefs persists the 45-second non-blocking interactive tutorial state (skip / complete / replay)
// and active 3-theme / orientation preferences across devices.
func (s *Store) UpdateTutorialAndPrefs(playerID uint64, action string, step uint32, theme, orientation string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	ensureV6CompanionAndTutorialLocked(p)

	msg := "已保存引导与界面偏好"
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "skip":
		p.TutorialCompleted = true
		p.TutorialSkipped = true
		p.TutorialStep = 4
		msg = "已跳过新手引导（后续不再自动弹出，随时可在设置页重温）"
	case "complete":
		p.TutorialCompleted = true
		p.TutorialStep = 4
		msg = "已完成 45 秒仙渔实操引导！"
	case "replay", "reset":
		p.TutorialCompleted = false
		p.TutorialSkipped = false
		p.TutorialStep = 0
		msg = "已开启新手引导重温模式，进入海域即可体验 4 步非阻断实操指引"
	case "step":
		if step > p.TutorialStep {
			p.TutorialStep = step
		}
		if p.TutorialStep >= 4 {
			p.TutorialCompleted = true
		}
	}
	switch theme {
	case "dao_q", "coc_cartoon", "native":
		p.PreferredTheme = theme
	}
	switch orientation {
	case "landscape", "portrait":
		p.PreferredOrientation = orientation
	}
	s.persistLocked()
	return cloneProfile(p), msg, nil
}
