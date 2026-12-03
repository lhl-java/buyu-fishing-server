package player

import (
	"errors"
	"fmt"
	"time"
)

const (
	VoluntaryAdDailyCap     = 5
	VoluntaryAdRewardCoins  = int64(1500)
	VoluntaryAdRewardShards = uint32(5)
)

// EthicalPolicy codifies the 4 player-experience red lines ("不肝、不氪、不像上班、随时玩")
// and tiered fair monetization guarantees exported to all clients.
type EthicalPolicy struct {
	PayToWin            bool   `json:"pay_to_win"`
	GachaForStats       bool   `json:"gacha_for_stats"`
	ForcedInterstitials bool   `json:"forced_interstitials"`
	StaminaLock         bool   `json:"stamina_lock"`
	SeasonWipePass      bool   `json:"season_wipe_pass"`
	Summary             string `json:"summary"`
}

// CosmeticItem is a direct-buy, 0-stat pure visual cosmetic (NO gacha, NO P2W).
type CosmeticItem struct {
	ID             string `json:"id"`
	Slot           string `json:"slot"` // "frame" | "room_theme" | "chat_bubble" | "title" | "cannon_aura"
	Title          string `json:"title"`
	Description    string `json:"description"`
	IconID         string `json:"icon_id"`
	Currency       string `json:"currency"` // "jade" | "shells"
	Price          int64  `json:"price"`
	CombatBonus    int    `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
	StatBonus      string `json:"stat_bonus"`
	SharedForTable bool   `json:"shared_for_table,omitempty"`
	BadgeText      string `json:"badge_text,omitempty"`
}

// CosmeticBundle is a discounted direct-buy collection of 0-stat pure cosmetics
// with automatic proration for items already owned.
type CosmeticBundle struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	IconID        string   `json:"icon_id"`
	Currency      string   `json:"currency"` // "jade" | "shells"
	OriginalPrice int64    `json:"original_price"`
	BundlePrice   int64    `json:"bundle_price"`
	DiscountPct   int      `json:"discount_pct"` // e.g. 20 = 20% off (8折)
	CombatBonus   int      `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
	CosmeticIDs   []string `json:"cosmetic_ids"`
}

// TravelPassTier defines one milestone on the never-expiring leisure Travel Pass.
type TravelPassTier struct {
	Tier             int    `json:"tier"`
	RequiredXP       uint32 `json:"required_xp"`
	FreeTitle        string `json:"free_title"`
	FreeCoins        int64  `json:"free_coins,omitempty"`
	FreeShards       uint32 `json:"free_shards,omitempty"`
	FreeShells       uint32 `json:"free_shells,omitempty"`
	FreeItemID       string `json:"free_item_id,omitempty"`
	FreeItemCount    uint32 `json:"free_item_count,omitempty"`
	FreeCosmeticID   string `json:"free_cosmetic_id,omitempty"`
	DeluxeTitle      string `json:"deluxe_title"`
	DeluxeJade       int64  `json:"deluxe_jade,omitempty"`
	DeluxeCosmeticID string `json:"deluxe_cosmetic_id,omitempty"`
}

// EntitlementOffer describes a platform-tiered fair entitlement (PC/Console DLC,
// Mini-Game/Web Permanent Ad-Free Card, or Never-Expiring Travel Pass Deluxe).
type EntitlementOffer struct {
	ID              string   `json:"id"`
	TierScope       string   `json:"tier_scope"` // "minigame_web" | "pc_console_dlc" | "all_platform"
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	PriceDisplay    string   `json:"price_display"`
	IconID          string   `json:"icon_id"`
	CombatBonus     int      `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
	NeverExpires    bool     `json:"never_expires"`
	GrantCosmetics  []string `json:"grant_cosmetics,omitempty"`
	GrantBonusJade  int64    `json:"grant_bonus_jade,omitempty"`
	SkipsRewardedAd bool     `json:"skips_rewarded_ad,omitempty"`
}

type MonetizationCatalogPayload struct {
	Policy       EthicalPolicy      `json:"policy"`
	Cosmetics    []CosmeticItem     `json:"cosmetics"`
	Bundles      []CosmeticBundle   `json:"bundles"`
	TravelPass   []TravelPassTier   `json:"travel_pass"`
	Entitlements []EntitlementOffer `json:"entitlements"`
	AdDailyCap   int                `json:"voluntary_ad_daily_cap"`
}

var CurrentEthicalPolicy = EthicalPolicy{
	PayToWin:            false,
	GachaForStats:       false,
	ForcedInterstitials: false,
	StaminaLock:         false,
	SeasonWipePass:      false,
	Summary:             "不肝不氪、不像上班、随时玩：零数值售卖、零抽卡赌数值、零强制插屏广告、零体力卡死；游历通行证永不过期；纯外观明码直购。",
}

var CosmeticCatalog = []CosmeticItem{
	{
		ID:          "cos_frame_fortune_gold",
		Slot:        "frame",
		Title:       "招财金元宝头像框",
		Description: "道家 Q 版新春招财祥云元宝头像框，仙港大厅与 4 人渔桌座位同步展示",
		IconID:      "ui/monetization-v1/fortune-portrait-frame",
		Currency:    "jade",
		Price:       60,
		StatBonus:   "0 数值加成（纯外观）",
	},
	{
		ID:             "cos_room_spring_banquet",
		Slot:           "room_theme",
		Title:          "新春聚宝海宴 · 同桌共享主题",
		Description:    "装备后进入任意 4 人渔桌，全桌道友自动共享新春福灯彩带与暖金招财氛围！",
		IconID:         "ui/spring-festival-v1/harbor-festive-garland",
		Currency:       "jade",
		Price:          120,
		StatBonus:      "0 数值加成（全桌共享视觉）",
		SharedForTable: true,
	},
	{
		ID:          "cos_bubble_spring_lantern",
		Slot:        "chat_bubble",
		Title:       "新春花灯聊天气泡",
		Description: "渔桌快捷战术表情与同桌喊话自带福灯招财装饰风格",
		IconID:      "icons/multiplayer-v3/table-red-packet",
		Currency:    "shells",
		Price:       25,
		StatBonus:   "0 数值加成（纯外观）",
	},
	{
		ID:          "cos_title_fortune_master",
		Slot:        "title",
		Title:       "限定称号 · 八方来财",
		Description: "佩戴后在仙港名片与渔桌名牌旁展示「八方来财」祥瑞称号",
		IconID:      "icons/multiplayer-v3/fishing-race-crown",
		Currency:    "shells",
		Price:       30,
		StatBonus:   "0 数值加成（纯外观）",
		BadgeText:   "八方来财",
	},
	{
		ID:          "cos_title_fishing_sage",
		Slot:        "title",
		Title:       "赛事荣耀称号 · 灵海渔圣",
		Description: "公平晋级大奖赛夺冠或晋升「灵海渔圣」段位免费解锁，亦可用灵贝直接兑换",
		IconID:      "icons/tournament-v1/tournament-cup-emblem",
		Currency:    "shells",
		Price:       60,
		StatBonus:   "0 数值加成（纯外观荣耀）",
		BadgeText:   "灵海渔圣",
	},
	{
		ID:          "cos_trail_gold_jade",
		Slot:        "cannon_aura",
		Title:       "玉金流光炮台光环",
		Description: "炮台底座流转青玉暖金瑞气，仅改变视觉特效不影响捕获概率",
		IconID:      "icons/cannon-skin",
		Currency:    "jade",
		Price:       90,
		StatBonus:   "0 数值加成（纯外观）",
	},
}

// TravelPassCatalog is permanently valid and NEVER resets by season.
var TravelPassCatalog = []TravelPassTier{
	{
		Tier: 1, RequiredXP: 50,
		FreeTitle: "灵币 +2,500", FreeCoins: 2500,
		DeluxeTitle: "灵玉 +30", DeluxeJade: 30,
	},
	{
		Tier: 2, RequiredXP: 150,
		FreeTitle: "冰封符×3 + 灵玉碎片×10", FreeShards: 10, FreeItemID: "ice", FreeItemCount: 3,
		DeluxeTitle: "纯外观：新春花灯聊天气泡", DeluxeCosmeticID: "cos_bubble_spring_lantern",
	},
	{
		Tier: 3, RequiredXP: 300,
		FreeTitle: "灵币 +5,000 + 灵贝×10", FreeCoins: 5000, FreeShells: 10,
		DeluxeTitle: "灵玉 +50", DeluxeJade: 50,
	},
	{
		Tier: 4, RequiredXP: 500,
		FreeTitle: "雷网符×3 + 灵玉碎片×20", FreeShards: 20, FreeItemID: "thunder", FreeItemCount: 3,
		DeluxeTitle: "纯外观：招财金元宝头像框", DeluxeCosmeticID: "cos_frame_fortune_gold",
	},
	{
		Tier: 5, RequiredXP: 800,
		FreeTitle: "仙海宝箱×2 + 灵币 +8,000", FreeCoins: 8000, FreeItemID: "chest", FreeItemCount: 2,
		DeluxeTitle: "纯外观：玉金流光炮台光环", DeluxeCosmeticID: "cos_trail_gold_jade",
	},
	{
		Tier: 6, RequiredXP: 1200,
		FreeTitle: "免费纯外观称号：八方来财 + 灵币 +12,000", FreeCoins: 12000, FreeCosmeticID: "cos_title_fortune_master",
		DeluxeTitle: "全桌共享主题：新春聚宝海宴", DeluxeCosmeticID: "cos_room_spring_banquet",
	},
}

var EntitlementCatalog = []EntitlementOffer{
	{
		ID:              "ad_free_forever",
		TierScope:       "minigame_web",
		Title:           "永久免广告特权卡",
		Description:     "小游戏/网页端一次性低价买断：永久跳过全部自愿激励视频广告，直接一键领取福礼（全游戏永无强制插屏）！",
		PriceDisplay:    "¥18 一次性永久",
		IconID:          "icons/monetization-v1/ad-free-card",
		NeverExpires:    true,
		GrantBonusJade:  60,
		SkipsRewardedAd: true,
	},
	{
		ID:           "travel_pass_deluxe",
		TierScope:    "all_platform",
		Title:        "永不过期 · 游历通行证典藏轨",
		Description:  "一次解锁永久有效、绝不赛季清零逼肝！随时上线捕鱼累积游历值即可领满招财头像框与全桌共享主题。",
		PriceDisplay: "¥12 永不过期",
		IconID:       "icons/monetization-v1/travel-pass-emblem",
		NeverExpires: true,
	},
	{
		ID:             "dlc_spring_palace_pack",
		TierScope:      "pc_console_dlc",
		Title:          "新春招财海宴扩展包 (PC/主机 DLC)",
		Description:    "买断端内容扩展包：立即解锁「新春聚宝海宴」全桌共享主题 + 招财金元宝头像框 + 180 灵玉纪念礼（0 数值加成）。",
		PriceDisplay:   "¥15 内容 DLC",
		IconID:         "ui/spring-festival-v1/harbor-festive-garland",
		NeverExpires:   true,
		GrantCosmetics: []string{"cos_room_spring_banquet", "cos_frame_fortune_gold"},
		GrantBonusJade: 180,
	},
	{
		ID:             "dlc_classics_wardrobe",
		TierScope:      "pc_console_dlc",
		Title:          "三界名将祥瑞外观礼盒 (PC/主机 DLC)",
		Description:    "买断端纯外观典藏包：解锁新春花灯气泡 + 八方来财称号 + 玉金流光光环（0 数值加成，公平联机）。",
		PriceDisplay:   "¥12 内容 DLC",
		IconID:         "ui/monetization-v1/fortune-portrait-frame",
		NeverExpires:   true,
		GrantCosmetics: []string{"cos_bubble_spring_lantern", "cos_title_fortune_master", "cos_trail_gold_jade"},
		GrantBonusJade: 80,
	},
}

var CosmeticBundleCatalog = []CosmeticBundle{
	{
		ID:            "bundle_spring_fortune_set",
		Title:         "新春招财全套外观组合包（8折）",
		Description:   "内含招财金元宝头像框 + 全桌共享「新春聚宝海宴」主题 + 玉金流光炮台光环；已拥有单品自动折减差价，0 数值加成！",
		IconID:        "ui/spring-festival-v1/harbor-festive-garland",
		Currency:      "jade",
		OriginalPrice: 270,
		BundlePrice:   216,
		DiscountPct:   20,
		CombatBonus:   0,
		CosmeticIDs:   []string{"cos_frame_fortune_gold", "cos_room_spring_banquet", "cos_trail_gold_jade"},
	},
	{
		ID:            "bundle_social_joy_pack",
		Title:         "同桌欢聚祥瑞装饰包（8折）",
		Description:   "内含新春花灯聊天气泡 + 限定称号「八方来财」；已拥有单品自动扣减，0 数值加成！",
		IconID:        "icons/multiplayer-v3/table-red-packet",
		Currency:      "shells",
		OriginalPrice: 55,
		BundlePrice:   44,
		DiscountPct:   20,
		CombatBonus:   0,
		CosmeticIDs:   []string{"cos_bubble_spring_lantern", "cos_title_fortune_master"},
	},
}

func ValidateEthicalMonetizationInvariants() error {
	if CurrentEthicalPolicy.PayToWin ||
		CurrentEthicalPolicy.GachaForStats ||
		CurrentEthicalPolicy.ForcedInterstitials ||
		CurrentEthicalPolicy.StaminaLock ||
		CurrentEthicalPolicy.SeasonWipePass {
		return errors.New("ethical monetization policy red line violated")
	}
	for _, c := range CosmeticCatalog {
		if c.CombatBonus != 0 {
			return fmt.Errorf("cosmetic %s violates combat_bonus == 0 invariant (got %d)", c.ID, c.CombatBonus)
		}
	}
	for _, b := range CosmeticBundleCatalog {
		if b.CombatBonus != 0 {
			return fmt.Errorf("bundle %s violates combat_bonus == 0 invariant (got %d)", b.ID, b.CombatBonus)
		}
		if b.BundlePrice <= 0 || b.BundlePrice >= b.OriginalPrice {
			return fmt.Errorf("bundle %s must have strict discount (%d < %d)", b.ID, b.BundlePrice, b.OriginalPrice)
		}
		for _, cid := range b.CosmeticIDs {
			if findCosmetic(cid) == nil {
				return fmt.Errorf("bundle %s references unknown cosmetic %s", b.ID, cid)
			}
		}
	}
	for _, e := range EntitlementCatalog {
		if e.CombatBonus != 0 {
			return fmt.Errorf("entitlement %s violates combat_bonus == 0 invariant (got %d)", e.ID, e.CombatBonus)
		}
		if !e.NeverExpires {
			return fmt.Errorf("entitlement %s must be never-expiring", e.ID)
		}
	}
	return nil
}

func BuildMonetizationCatalog() MonetizationCatalogPayload {
	return MonetizationCatalogPayload{
		Policy:       CurrentEthicalPolicy,
		Cosmetics:    CosmeticCatalog,
		Bundles:      CosmeticBundleCatalog,
		TravelPass:   TravelPassCatalog,
		Entitlements: EntitlementCatalog,
		AdDailyCap:   VoluntaryAdDailyCap,
	}
}

func findCosmetic(id string) *CosmeticItem {
	for i := range CosmeticCatalog {
		if CosmeticCatalog[i].ID == id {
			return &CosmeticCatalog[i]
		}
	}
	return nil
}

func findEntitlement(id string) *EntitlementOffer {
	for i := range EntitlementCatalog {
		if EntitlementCatalog[i].ID == id {
			return &EntitlementCatalog[i]
		}
	}
	return nil
}

func hasString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func hasInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func ensureMonetizationFieldsLocked(p *Profile) {
	if p.EquippedCosmetics == nil {
		p.EquippedCosmetics = make(map[string]string)
	}
	if p.Entitlements == nil {
		p.Entitlements = make(map[string]bool)
	}
}

func grantCosmeticLocked(p *Profile, cosmeticID string) {
	if cosmeticID == "" {
		return
	}
	if !hasString(p.OwnedCosmetics, cosmeticID) {
		p.OwnedCosmetics = append(p.OwnedCosmetics, cosmeticID)
	}
	if item := findCosmetic(cosmeticID); item != nil && p.EquippedCosmetics[item.Slot] == "" {
		p.EquippedCosmetics[item.Slot] = item.ID
	}
}

// GetEquippedCosmetics returns active pure-cosmetic IDs for seat & table sync.
func (s *Store) GetEquippedCosmetics(playerID uint64) (frameID, roomThemeID, titleBadge string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok || p.EquippedCosmetics == nil {
		return "", "", ""
	}
	frameID = p.EquippedCosmetics["frame"]
	roomThemeID = p.EquippedCosmetics["room_theme"]
	if titleID := p.EquippedCosmetics["title"]; titleID != "" {
		if c := findCosmetic(titleID); c != nil && c.BadgeText != "" {
			titleBadge = c.BadgeText
		}
	}
	return frameID, roomThemeID, titleBadge
}

// BuyCosmetic directly purchases a 0-stat pure cosmetic item (NO gacha, NO P2W).
func (s *Store) BuyCosmetic(playerID uint64, cosmeticID string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	item := findCosmetic(cosmeticID)
	if item == nil {
		return Profile{}, "", errors.New("外观商品不存在")
	}
	if hasString(p.OwnedCosmetics, item.ID) {
		p.EquippedCosmetics[item.Slot] = item.ID
		s.persistLocked()
		return cloneProfile(p), fmt.Sprintf("您已拥有「%s」，已自动为您佩戴！", item.Title), nil
	}
	switch item.Currency {
	case "jade":
		if p.Jade < item.Price {
			return Profile{}, "", fmt.Errorf("灵玉不足（需要 %d 灵玉）", item.Price)
		}
		p.Jade -= item.Price
	case "shells":
		if int64(p.Shells) < item.Price {
			return Profile{}, "", fmt.Errorf("灵贝不足（需要 %d 灵贝）", item.Price)
		}
		p.Shells -= uint32(item.Price)
		if p.Bag["shell"] >= uint32(item.Price) {
			p.Bag["shell"] -= uint32(item.Price)
		}
	default:
		return Profile{}, "", errors.New("不支持的货币类型")
	}
	p.OwnedCosmetics = append(p.OwnedCosmetics, item.ID)
	p.EquippedCosmetics[item.Slot] = item.ID
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已直购并佩戴纯外观「%s」（0 数值加成）！", item.Title), nil
}

// EquipCosmetic equips an owned cosmetic on its slot, or unequips if cosmeticID is empty.
func (s *Store) EquipCosmetic(playerID uint64, slot, cosmeticID string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	if cosmeticID == "" {
		if slot == "" {
			return Profile{}, "", errors.New("slot is required to unequip")
		}
		delete(p.EquippedCosmetics, slot)
		s.persistLocked()
		return cloneProfile(p), "已卸下该外观装饰", nil
	}
	item := findCosmetic(cosmeticID)
	if item == nil {
		return Profile{}, "", errors.New("外观不存在")
	}
	if !hasString(p.OwnedCosmetics, item.ID) {
		return Profile{}, "", errors.New("尚未拥有该外观，请先在纯外观商城解锁")
	}
	p.EquippedCosmetics[item.Slot] = item.ID
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已佩戴外观「%s」！", item.Title), nil
}

// ClaimTravelPassTier claims a Free or Deluxe tier from the never-expiring Travel Pass.
func (s *Store) ClaimTravelPassTier(playerID uint64, tier int, deluxe bool) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	var found *TravelPassTier
	for i := range TravelPassCatalog {
		if TravelPassCatalog[i].Tier == tier {
			found = &TravelPassCatalog[i]
			break
		}
	}
	if found == nil {
		return Profile{}, "", errors.New("无效游历通行证等级")
	}
	if p.TravelPassXP < found.RequiredXP {
		return Profile{}, "", fmt.Errorf("游历值不足（当前 %d / 需要 %d，捕鱼随时累计永不清零）", p.TravelPassXP, found.RequiredXP)
	}
	if deluxe {
		if !p.Entitlements["travel_pass_deluxe"] {
			return Profile{}, "", errors.New("尚未解锁「永不过期·游历通行证典藏轨」")
		}
		if hasInt(p.TravelPassDeluxeClaimed, tier) {
			return Profile{}, "", errors.New("该档典藏奖励已领取")
		}
		p.TravelPassDeluxeClaimed = append(p.TravelPassDeluxeClaimed, tier)
		if found.DeluxeJade > 0 {
			p.Jade += found.DeluxeJade
		}
		if found.DeluxeCosmeticID != "" {
			grantCosmeticLocked(p, found.DeluxeCosmeticID)
		}
		s.persistLocked()
		return cloneProfile(p), fmt.Sprintf("已领取游历通行证第 %d 档典藏奖：%s！", tier, found.DeluxeTitle), nil
	}

	if hasInt(p.TravelPassFreeClaimed, tier) {
		return Profile{}, "", errors.New("该档免费奖励已领取")
	}
	p.TravelPassFreeClaimed = append(p.TravelPassFreeClaimed, tier)
	p.Coins += found.FreeCoins
	if found.FreeShards > 0 {
		p.Shards += found.FreeShards
		p.Bag["jade-shard"] += found.FreeShards
	}
	if found.FreeShells > 0 {
		p.Shells += found.FreeShells
		p.Bag["shell"] += found.FreeShells
	}
	if found.FreeItemID != "" && found.FreeItemCount > 0 {
		p.Bag[found.FreeItemID] += found.FreeItemCount
	}
	if found.FreeCosmeticID != "" {
		grantCosmeticLocked(p, found.FreeCosmeticID)
	}
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已领取游历通行证第 %d 档免费奖：%s！", tier, found.FreeTitle), nil
}

// ClaimVoluntaryAdReward handles pure voluntary rewarded video ad bonuses on
// Mini-Game/Web platforms. Players owning "ad_free_forever" bypass the ad cleanly.
func (s *Store) ClaimVoluntaryAdReward(playerID uint64, placement string) (Profile, bool, int, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, false, 0, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	today := time.Now().Format("2006-01-02")
	if p.VoluntaryAdDay != today {
		p.VoluntaryAdDay = today
		p.VoluntaryAdClaimsToday = 0
	}
	if p.VoluntaryAdClaimsToday >= VoluntaryAdDailyCap {
		return cloneProfile(p), p.Entitlements["ad_free_forever"], 0, "", fmt.Errorf("今日 %d 次自愿福礼已全部领完，明日刷新", VoluntaryAdDailyCap)
	}
	p.VoluntaryAdClaimsToday++
	p.Coins += VoluntaryAdRewardCoins
	p.Shards += VoluntaryAdRewardShards
	p.Bag["jade-shard"] += VoluntaryAdRewardShards
	adSkipped := p.Entitlements["ad_free_forever"]
	rem := VoluntaryAdDailyCap - p.VoluntaryAdClaimsToday
	msg := fmt.Sprintf("自愿激励福礼到账：+%d 灵币、+%d 碎片（今日剩 %d 次）", VoluntaryAdRewardCoins, VoluntaryAdRewardShards, rem)
	if adSkipped {
		msg = fmt.Sprintf("【永久免广告特权】已直接跳过广告领取福礼：+%d 灵币、+%d 碎片（今日剩 %d 次）！", VoluntaryAdRewardCoins, VoluntaryAdRewardShards, rem)
	}
	s.persistLocked()
	return cloneProfile(p), adSkipped, rem, msg, nil
}

// UnlockEntitlement activates a verified fair entitlement (Ad-Free Card, PC/Console DLC,
// or Never-Expiring Travel Pass Deluxe) idempotently.
func (s *Store) UnlockEntitlement(playerID uint64, entitlementID, platformChannel string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	offer := findEntitlement(entitlementID)
	if offer == nil {
		return Profile{}, "", errors.New("权益礼包不存在")
	}
	if p.Entitlements[offer.ID] {
		return cloneProfile(p), fmt.Sprintf("您已永久拥有「%s」，无需重复解锁！", offer.Title), nil
	}
	p.Entitlements[offer.ID] = true
	if offer.GrantBonusJade > 0 {
		p.Jade += offer.GrantBonusJade
	}
	for _, cid := range offer.GrantCosmetics {
		grantCosmeticLocked(p, cid)
	}
	s.persistLocked()
	chLabel := platformChannel
	if chLabel == "" {
		chLabel = "全端通用"
	}
	return cloneProfile(p), fmt.Sprintf("已永久激活「%s」（渠道：%s · 永不过期 · 0 数值破坏）！", offer.Title, chLabel), nil
}

func findCosmeticBundle(id string) *CosmeticBundle {
	for i := range CosmeticBundleCatalog {
		if CosmeticBundleCatalog[i].ID == id {
			return &CosmeticBundleCatalog[i]
		}
	}
	return nil
}

// BuyCosmeticBundle purchases a discounted 0-stat pure-cosmetic bundle with automatic
// proration so players never pay twice for cosmetics they already own.
func (s *Store) BuyCosmeticBundle(playerID uint64, bundleID string) (Profile, int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, 0, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	bundle := findCosmeticBundle(bundleID)
	if bundle == nil {
		return Profile{}, 0, "", errors.New("组合包不存在")
	}
	if bundle.CombatBonus != 0 {
		return Profile{}, 0, "", errors.New("ethical invariant violated: bundle combat_bonus must be 0")
	}

	var missing []*CosmeticItem
	var missingOrigSum int64
	for _, cid := range bundle.CosmeticIDs {
		if hasString(p.OwnedCosmetics, cid) {
			continue
		}
		if item := findCosmetic(cid); item != nil {
			missing = append(missing, item)
			missingOrigSum += item.Price
		}
	}
	if len(missing) == 0 {
		return cloneProfile(p), 0, fmt.Sprintf("您已拥有「%s」内的全部外观，无需重复购买！", bundle.Title), nil
	}

	// Prorated bundle price = missingOriginal * (100 - discountPct) / 100 (capped at bundle.BundlePrice)
	finalPrice := missingOrigSum * int64(100-bundle.DiscountPct) / 100
	if finalPrice < 1 {
		finalPrice = 1
	}
	if len(missing) == len(bundle.CosmeticIDs) {
		finalPrice = bundle.BundlePrice
	}

	switch bundle.Currency {
	case "jade":
		if p.Jade < finalPrice {
			return Profile{}, 0, "", fmt.Errorf("灵玉不足（组合包折后需 %d 灵玉）", finalPrice)
		}
		p.Jade -= finalPrice
	case "shells":
		if int64(p.Shells) < finalPrice {
			return Profile{}, 0, "", fmt.Errorf("灵贝不足（组合包折后需 %d 灵贝）", finalPrice)
		}
		p.Shells -= uint32(finalPrice)
		if p.Bag["shell"] >= uint32(finalPrice) {
			p.Bag["shell"] -= uint32(finalPrice)
		}
	default:
		return Profile{}, 0, "", errors.New("不支持的货币类型")
	}

	for _, item := range missing {
		grantCosmeticLocked(p, item.ID)
	}
	s.persistLocked()
	curLabel := "灵玉"
	if bundle.Currency == "shells" {
		curLabel = "灵贝"
	}
	return cloneProfile(p), finalPrice, fmt.Sprintf("已以 %d 折优惠价（%d %s）购入「%s」，解锁 %d 件纯外观（0 数值加成）！",
		10-bundle.DiscountPct/10, finalPrice, curLabel, bundle.Title, len(missing)), nil
}

// GiftCosmetic sends a direct-buy 0-stat pure cosmetic to a friend (social gifting fission),
// delivering an unlock + festive gift mail to the recipient without touching any combat stats.
func (s *Store) GiftCosmetic(senderID, recipientID uint64, cosmeticID, greeting string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if senderID == 0 || recipientID == 0 || senderID == recipientID {
		return Profile{}, "", errors.New("请选择有效的受赠好友 ID（不能赠送给自己）")
	}
	sender, ok := s.players[senderID]
	if !ok {
		return Profile{}, "", errors.New("sender not found")
	}
	ensureMonetizationFieldsLocked(sender)
	item := findCosmetic(cosmeticID)
	if item == nil {
		return Profile{}, "", errors.New("外观商品不存在")
	}
	if item.CombatBonus != 0 {
		return Profile{}, "", errors.New("ethical invariant violated: cosmetic combat_bonus must be 0")
	}

	recipient, exists := s.players[recipientID]
	if !exists {
		recipient = s.newDefaultProfileLocked(recipientID, fmt.Sprintf("仙友%d", recipientID%10000), uint32(recipientID%6))
	}
	ensureMonetizationFieldsLocked(recipient)
	if hasString(recipient.OwnedCosmetics, item.ID) {
		return cloneProfile(sender), "", fmt.Errorf("道友「%s」已拥有「%s」，请换赠其他纯外观！", recipient.DisplayName, item.Title)
	}

	switch item.Currency {
	case "jade":
		if sender.Jade < item.Price {
			return Profile{}, "", fmt.Errorf("灵玉不足（赠礼需 %d 灵玉）", item.Price)
		}
		sender.Jade -= item.Price
	case "shells":
		if int64(sender.Shells) < item.Price {
			return Profile{}, "", fmt.Errorf("灵贝不足（赠礼需 %d 灵贝）", item.Price)
		}
		sender.Shells -= uint32(item.Price)
		if sender.Bag["shell"] >= uint32(item.Price) {
			sender.Bag["shell"] -= uint32(item.Price)
		}
	default:
		return Profile{}, "", errors.New("不支持的货币类型")
	}

	grantCosmeticLocked(recipient, item.ID)
	if greeting == "" {
		greeting = "祝道友新春招财、同桌爆金！"
	}
	recipient.Mails = append([]MailItem{{
		MailID:    s.nextMailID.Add(1),
		Title:     fmt.Sprintf("好友赠礼 · 收到纯外观「%s」", item.Title),
		Body:      fmt.Sprintf("您的好友「%s」(#%d) 赠予了您纯外观「%s」（0 数值加成，已自动解锁入库）！寄语：%s", sender.DisplayName, sender.PlayerID, item.Title, greeting),
		SentAtSec: time.Now().Unix(),
		Claimed:   true,
	}}, recipient.Mails...)

	s.persistLocked()
	return cloneProfile(sender), fmt.Sprintf("已将纯外观「%s」赠予好友「%s」(#%d)，好友已自动收到解锁通知！", item.Title, recipient.DisplayName, recipient.PlayerID), nil
}
