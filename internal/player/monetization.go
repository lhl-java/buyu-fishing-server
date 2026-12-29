package player

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultTravelPassBookID       = "pass_spring_fortune"
	VoluntaryAdDailyCap           = 5  // Legacy field preserved for backward-compatible clients
	VoluntaryAdWeeklyCap          = 35 // Anti-chore weekly pool (UTC+8 Monday 05:00 reset, 0 daily FOMO)
	VoluntaryAdRewardCoins        = int64(1500)
	VoluntaryAdRewardShards       = uint32(5)
	VoluntaryAdReliefDoubleCoins  = int64(3000)
	VoluntaryAdReliefDoubleShards = uint32(10)

	CosmeticTrialDurationMs       = int64(3600 * 1000) // 1 hour free try-before-buy
	LightCardMaxStackDays         = 180
	LightCardWeeklyTrials         = 3
	CelebrationWeeklyRecvCapCoins = int64(12000) // Anti-AFK weekly cap for receiving table firework red packets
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

// ChannelCompliance controls store/platform review safety (e.g. domestic no-ISBN mini-game hides IAP; Steam hides ads).
type ChannelCompliance struct {
	ChannelMode      string `json:"channel_mode"` // "standard" | "cn_no_isbn_minigame" | "steam_pc"
	AllowIAP         bool   `json:"allow_iap"`
	AllowGifting     bool   `json:"allow_gifting"`
	AllowVoluntaryAd bool   `json:"allow_voluntary_ad"`
}

// CosmeticItem is a direct-buy, 0-stat pure visual/audio cosmetic (NO gacha, NO P2W).
type CosmeticItem struct {
	ID             string `json:"id"`
	Slot           string `json:"slot"` // "frame" | "room_theme" | "chat_bubble" | "title" | "cannon_aura" | "sword_skin" | "bullet_fx" | "mvp_banner" | "voice_pack" | "sfx_pack"
	Title          string `json:"title"`
	Description    string `json:"description"`
	IconID         string `json:"icon_id"`
	Currency       string `json:"currency"` // "jade" | "shells"
	Price          int64  `json:"price"`
	CombatBonus    int    `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
	StatBonus      string `json:"stat_bonus"`
	SharedForTable bool   `json:"shared_for_table,omitempty"`
	BadgeText      string `json:"badge_text,omitempty"`
	TrialSupported bool   `json:"trial_supported,omitempty"`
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

// TravelPassTier defines one milestone on a never-expiring leisure Travel Pass book.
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

// TravelPassBook represents one permanent volume in the Never-Expiring Bookshelf (xuanming B1-2).
type TravelPassBook struct {
	ID                string           `json:"id"`
	VolumeNumber      int              `json:"volume_number"`
	Title             string           `json:"title"`
	Subtitle          string           `json:"subtitle"`
	IconID            string           `json:"icon_id"`
	DeluxePriceJade   int64            `json:"deluxe_price_jade"`
	PriceDisplay      string           `json:"price_display"`
	MaxXP             uint32           `json:"max_xp"`
	CombatBonus       int              `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
	NeverExpires      bool             `json:"never_expires"`
	LegacyEntitlement string           `json:"legacy_entitlement,omitempty"`
	Tiers             []TravelPassTier `json:"tiers"`
}

// TravelPassBookState is a Unity JsonUtility-friendly flat summary of a player's progress per book.
type TravelPassBookState struct {
	BookID        string `json:"book_id"`
	XP            uint32 `json:"xp"`
	MaxXP         uint32 `json:"max_xp"`
	DeluxeOwned   bool   `json:"deluxe_owned"`
	IsActive      bool   `json:"is_active"`
	FreeClaimed   []int  `json:"free_claimed"`
	DeluxeClaimed []int  `json:"deluxe_claimed"`
}

// ActiveCosmeticTrial is a temporary 1-hour try-before-buy slot (NEVER permanent).
type ActiveCosmeticTrial struct {
	CosmeticID  string `json:"cosmetic_id"`
	Slot        string `json:"slot"`
	ExpiresAtMs int64  `json:"expires_at_ms"`
}

// LightCardPlan is a 30d/90d convenience card with ZERO daily login claim pressure (xuanming B1-3).
type LightCardPlan struct {
	ID                  string `json:"id"`
	Title               string `json:"title"`
	Description         string `json:"description"`
	DurationDays        int    `json:"duration_days"`
	PriceJade           int64  `json:"price_jade"`
	PriceDisplay        string `json:"price_display"`
	InstantBonusJade    int64  `json:"instant_bonus_jade"`
	InstantCosmeticID   string `json:"instant_cosmetic_id,omitempty"`
	WeeklyFreeTrials    int    `json:"weekly_free_trials"`
	CombatBonus         int    `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
	ZeroDailyCheckIn    bool   `json:"zero_daily_check_in"`
	IconID              string `json:"icon_id"`
}

// SeasonalChoiceBox is an unattended scheduled 4-choose-1 cosmetic box (xuanming Spirit Shop V2).
type SeasonalChoiceBox struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	IconID        string   `json:"icon_id"`
	Currency      string   `json:"currency"` // "jade"
	OriginalPrice int64    `json:"original_price"`
	Price         int64    `json:"price"`
	LimitCount    int      `json:"limit_count"`
	StartTimeMs   int64    `json:"start_time_ms"` // 0 = immediate
	EndTimeMs     int64    `json:"end_time_ms"`   // 0 = never ends
	CombatBonus   int      `json:"combat_bonus"`  // Hard invariant: MUST ALWAYS be 0
	ChoiceIDs     []string `json:"choice_ids"`    // 2..4 direct-grant cosmetic IDs
}

// TableCelebrationItem is a repeatable social atmosphere consumable for 4-player tables (xuanming B2-2).
type TableCelebrationItem struct {
	ID                  string `json:"id"`
	Title               string `json:"title"`
	Description         string `json:"description"`
	IconID              string `json:"icon_id"`
	PriceJade           int64  `json:"price_jade"`
	TeammatePacketCoins int64  `json:"teammate_packet_coins"`
	BannerText          string `json:"banner_text"`
	CombatBonus         int    `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0
}

// VoluntaryAdPlacementSpec describes an opt-in, zero-forced-interstitial rewarded ad placement.
type VoluntaryAdPlacementSpec struct {
	PlacementID string `json:"placement_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	RewardText  string `json:"reward_text"`
	NeedsTarget bool   `json:"needs_target,omitempty"`
}

// ReceivedGiftRecord & GiftLedgerEntry support fraud/chargeback revocation without harming third-party coins.
type ReceivedGiftRecord struct {
	GiftID     string `json:"gift_id"`
	SenderID   uint64 `json:"sender_id"`
	TargetKind string `json:"target_kind"` // "cosmetic" | "travel_pass"
	TargetID   string `json:"target_id"`
	SentAtSec  int64  `json:"sent_at_sec"`
	Revoked    bool   `json:"revoked,omitempty"`
}

type GiftLedgerEntry struct {
	GiftID      string
	SenderID    uint64
	RecipientID uint64
	TargetKind  string
	TargetID    string
	SentAtSec   int64
	Revoked     bool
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
	SharesForTable  bool     `json:"shares_for_table,omitempty"`
}

type MonetizationCatalogPayload struct {
	Policy                EthicalPolicy              `json:"policy"`
	Compliance            ChannelCompliance          `json:"compliance"`
	ServerTimeMs          int64                      `json:"server_time_ms"`
	Cosmetics             []CosmeticItem             `json:"cosmetics"`
	Bundles               []CosmeticBundle           `json:"bundles"`
	TravelPass            []TravelPassTier           `json:"travel_pass"`       // Legacy Vol 1 view
	TravelPassBooks       []TravelPassBook           `json:"travel_pass_books"` // V2 5-Book Never-Expiring Bookshelf
	LightCards            []LightCardPlan            `json:"light_cards"`
	ChoiceBoxes           []SeasonalChoiceBox        `json:"choice_boxes"`
	TableCelebrations     []TableCelebrationItem     `json:"table_celebrations"`
	VoluntaryAdPlacements []VoluntaryAdPlacementSpec `json:"voluntary_ad_placements"`
	Entitlements          []EntitlementOffer         `json:"entitlements"`
	CodexMilestones       []CodexMilestoneSpec       `json:"codex_milestones"`
	AdDailyCap            int                        `json:"voluntary_ad_daily_cap"`
	AdWeeklyCap           int                        `json:"voluntary_ad_weekly_cap"`
	CelebrationWeeklyCap  int64                      `json:"celebration_weekly_recv_cap"`
}

var CurrentEthicalPolicy = EthicalPolicy{
	PayToWin:            false,
	GachaForStats:       false,
	ForcedInterstitials: false,
	StaminaLock:         false,
	SeasonWipePass:      false,
	Summary:             "不肝不氪、不像上班、随时玩：零数值售卖、零抽卡赌数值、零强制插屏广告、零每日打卡；5卷游历书架永不过期；外观先免费试穿再明码直购。",
}

var CosmeticCatalog = []CosmeticItem{
	{
		ID:             "cos_frame_fortune_gold",
		Slot:           "frame",
		Title:          "招财金元宝头像框",
		Description:    "道家 Q 版新春招财祥云元宝头像框，仙港大厅与 4 人渔桌座位同步展示",
		IconID:         "ui/monetization-v1/fortune-portrait-frame",
		Currency:       "jade",
		Price:          60,
		StatBonus:      "0 数值加成（纯外观）",
		TrialSupported: true,
	},
	{
		ID:             "cos_room_spring_banquet",
		Slot:           "room_theme",
		Title:          "新春聚宝海宴 · 同桌共享主题",
		Description:    "装备后进入任意 4 人渔桌，全桌道友自动共享新春福灯彩带与暖金招财氛围！",
		IconID:         "icons/multiplayer-v3/table-red-packet",
		Currency:       "jade",
		Price:          120,
		StatBonus:      "0 数值加成（全桌共享视觉）",
		SharedForTable: true,
		TrialSupported: true,
	},
	{
		ID:             "cos_bubble_spring_lantern",
		Slot:           "chat_bubble",
		Title:          "新春花灯聊天气泡",
		Description:    "渔桌快捷战术表情与同桌喊话自带福灯招财装饰风格",
		IconID:         "icons/multiplayer-v3/table-red-packet",
		Currency:       "shells",
		Price:          25,
		StatBonus:      "0 数值加成（纯外观）",
		TrialSupported: true,
	},
	{
		ID:             "cos_title_fortune_master",
		Slot:           "title",
		Title:          "限定称号 · 八方来财",
		Description:    "佩戴后在仙港名片与渔桌名牌旁展示「八方来财」祥瑞称号",
		IconID:         "icons/multiplayer-v3/fishing-race-crown",
		Currency:       "shells",
		Price:          30,
		StatBonus:      "0 数值加成（纯外观）",
		BadgeText:      "八方来财",
		TrialSupported: true,
	},
	{
		ID:             "cos_title_fishing_sage",
		Slot:           "title",
		Title:          "赛事荣耀称号 · 灵海渔圣",
		Description:    "公平晋级大奖赛夺冠或晋升「灵海渔圣」段位免费解锁，亦可用灵贝直接兑换",
		IconID:         "icons/tournament-v1/tournament-cup-emblem",
		Currency:       "shells",
		Price:          60,
		StatBonus:      "0 数值加成（纯外观荣耀）",
		BadgeText:      "灵海渔圣",
		TrialSupported: true,
	},
	{
		ID:             "cos_trail_gold_jade",
		Slot:           "cannon_aura",
		Title:          "玉金流光炮台光环",
		Description:    "炮台底座流转青玉暖金瑞气，仅改变视觉特效不影响捕获概率",
		IconID:         "icons/cannon-skin",
		Currency:       "jade",
		Price:          90,
		StatBonus:      "0 数值加成（纯外观）",
		TrialSupported: true,
	},
	// V2 High-Exposure, Low-Art-Cost Fishing-Native Cosmetics (0 Combat Bonus)
	{
		ID:             "cos_sword_ruyi_staff",
		Slot:           "sword_skin",
		Title:          "大招换肤 · 齐天金箍棒",
		Description:    "释放免费「贯海仙剑」时化作金焰如意金箍棒满屏弹射终爆，全桌 4 人可见（0 数值）",
		IconID:         "characters/classics-v1/sun-wukong-portrait",
		Currency:       "jade",
		Price:          120,
		StatBonus:      "0 数值加成（全桌可见大招皮肤）",
		TrialSupported: true,
	},
	{
		ID:             "cos_sword_fire_spear",
		Slot:           "sword_skin",
		Title:          "大招换肤 · 哪吒火尖枪",
		Description:    "释放「贯海仙剑」时化作赤红风火尖枪穿海爆燃，全桌 4 人可见（0 数值）",
		IconID:         "characters/classics-v2/ne-zha-portrait",
		Currency:       "jade",
		Price:          120,
		StatBonus:      "0 数值加成（全桌可见大招皮肤）",
		TrialSupported: true,
	},
	{
		ID:             "cos_sword_green_dragon",
		Slot:           "sword_skin",
		Title:          "大招换肤 · 青龙偃月刀",
		Description:    "释放「贯海仙剑」时化作青玉龙吟偃月刀破浪斩海，全桌 4 人可见（0 数值）",
		IconID:         "characters/classics-v1/guan-yu-portrait",
		Currency:       "jade",
		Price:          120,
		StatBonus:      "0 数值加成（全桌可见大招皮肤）",
		TrialSupported: true,
	},
	{
		ID:             "cos_fx_gold_ingot_rain",
		Slot:           "bullet_fx",
		Title:          "招财元宝雨 · 弹道与爆金套件",
		Description:    "开炮自带暖金祥云拖尾，大鱼爆金触发满屏招财元宝雨视觉反馈（0 数值）",
		IconID:         "icons/multiplayer-v3/table-red-packet",
		Currency:       "jade",
		Price:          90,
		StatBonus:      "0 数值加成（弹道与爆金特效）",
		TrialSupported: true,
	},
	{
		ID:             "cos_fx_jade_lightning",
		Slot:           "bullet_fx",
		Title:          "青玉剑气 · 弹道与渔网套件",
		Description:    "开炮呈现青玉道韵光弧，命中爆裂呈现清透碧玉灵光（0 数值）",
		IconID:         "icons/thunder",
		Currency:       "jade",
		Price:          90,
		StatBonus:      "0 数值加成（弹道与渔网特效）",
		TrialSupported: true,
	},
	{
		ID:             "cos_mvp_dragon_slayer",
		Slot:           "mvp_banner",
		Title:          "斩龙荣耀 · 全桌结算横幅",
		Description:    "斩杀海域 Boss 或大奖赛夺冠时，全桌 4 人展示专属金龙荣耀横幅与战报边框（0 数值）",
		IconID:         "ui/spring-festival-v1/celebration-banner",
		Currency:       "jade",
		Price:          80,
		StatBonus:      "0 数值加成（全桌播报排面）",
		TrialSupported: true,
	},
	{
		ID:             "cos_voice_spring_festive",
		Slot:           "voice_pack",
		Title:          "名著拜年整活表情语音包",
		Description:    "渔桌战术喊话升级为名著招财金句（「大师兄快冰封」「此鱼与我有缘」「恭喜发财」等，0 数值）",
		IconID:         "icons/multiplayer-v3/fishing-race-crown",
		Currency:       "shells",
		Price:          40,
		StatBonus:      "0 数值加成（同桌社交整活）",
		TrialSupported: true,
	},
	{
		ID:             "cos_sfx_guzheng_gold",
		Slot:           "sfx_pack",
		Title:          "脆玉古筝 · 招财爆金音效包",
		Description:    "将连击爆金与斩龙音效切换为清脆玉佩古筝＋新春喜庆锣鼓韵律（0 数值）",
		IconID:         "icons/pearl",
		Currency:       "jade",
		Price:          60,
		StatBonus:      "0 数值加成（爽感打击音效）",
		TrialSupported: true,
	},
	{
		ID:             "cos_room_dragon_palace_feast",
		Slot:           "room_theme",
		Title:          "东海龙宫盛宴 · 全桌共享主题",
		Description:    "一人拥有进入任意 4 人渔桌，免费带全桌好友共享碧玉金宫华灯氛围（0 数值）",
		IconID:         "scenes/scene-palace",
		Currency:       "jade",
		Price:          150,
		StatBonus:      "0 数值加成（全桌共享视觉）",
		SharedForTable: true,
		TrialSupported: true,
	},
	// 36-Fish Encyclopedia Collector Free 0-Stat Milestone Cosmetics
	{
		ID:             "cos_title_fish_scholar",
		Slot:           "title",
		Title:          "图鉴称号 · 灵海博物客",
		Description:    "图鉴收集 12 种灵鱼免费获赠的永久称号，0 数值加成",
		IconID:         "icons/book",
		Currency:       "free_codex",
		Price:          0,
		StatBonus:      "0 数值加成（图鉴免费里程碑）",
		BadgeText:      "灵海博物客",
		TrialSupported: false,
	},
	{
		ID:             "cos_frame_coral_collector",
		Slot:           "frame",
		Title:          "图鉴头像框 · 珊瑚御海框",
		Description:    "图鉴收集 24 种灵鱼免费获赠的永久祥瑞头像框，0 数值加成",
		IconID:         "icons/pearl",
		Currency:       "free_codex",
		Price:          0,
		StatBonus:      "0 数值加成（图鉴免费里程碑）",
		TrialSupported: false,
	},
	{
		ID:             "cos_title_sea_encyclopedia",
		Slot:           "title",
		Title:          "全图鉴称号 · 四海图鉴宗师",
		Description:    "集齐全部 36 种灵鱼免费获赠的荣耀称号，0 数值加成",
		IconID:         "icons/achievement",
		Currency:       "free_codex",
		Price:          0,
		StatBonus:      "0 数值加成（全图鉴免费荣誉）",
		BadgeText:      "四海图鉴宗师",
		TrialSupported: false,
	},
}

// TravelPassCatalog is Vol 1 (kept exported for legacy clients & tests; permanently valid and NEVER resets by season).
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

// TravelPassBookCatalog implements the 5-Volume Never-Expiring Bookshelf (xuanming B1-2).
// Players switch active volume at 0 cost / 0 cooldown; completed volumes auto-rollover XP to the next incomplete volume.
var TravelPassBookCatalog = []TravelPassBook{
	{
		ID:                DefaultTravelPassBookID,
		VolumeNumber:      1,
		Title:             "第 1 卷 · 新春招财游历手记",
		Subtitle:          "终奖：全桌共享「新春聚宝海宴」主题",
		IconID:            "icons/monetization-v1/travel-pass-emblem",
		DeluxePriceJade:   120,
		PriceDisplay:      "120 灵玉 / ¥12 永不过期",
		MaxXP:             1200,
		NeverExpires:      true,
		LegacyEntitlement: "travel_pass_deluxe",
		Tiers:             TravelPassCatalog,
	},
	{
		ID:              "pass_three_kingdoms",
		VolumeNumber:    2,
		Title:           "第 2 卷 · 三国水战游历手记",
		Subtitle:        "终奖：大招换肤「青龙偃月刀」",
		IconID:          "characters/classics-v1/guan-yu-portrait",
		DeluxePriceJade: 120,
		PriceDisplay:    "120 灵玉 / ¥12 永不过期",
		MaxXP:           1200,
		NeverExpires:    true,
		Tiers: []TravelPassTier{
			{Tier: 1, RequiredXP: 50, FreeTitle: "灵币 +3,000", FreeCoins: 3000, DeluxeTitle: "灵玉 +25", DeluxeJade: 25},
			{Tier: 2, RequiredXP: 150, FreeTitle: "冰封符×3 + 灵贝×8", FreeShells: 8, FreeItemID: "ice", FreeItemCount: 3, DeluxeTitle: "灵玉 +35", DeluxeJade: 35},
			{Tier: 3, RequiredXP: 300, FreeTitle: "灵币 +6,000 + 碎片×15", FreeCoins: 6000, FreeShards: 15, DeluxeTitle: "纯外观：青玉剑气弹道套件", DeluxeCosmeticID: "cos_fx_jade_lightning"},
			{Tier: 4, RequiredXP: 500, FreeTitle: "雷网符×3 + 灵贝×12", FreeShells: 12, FreeItemID: "thunder", FreeItemCount: 3, DeluxeTitle: "灵玉 +40", DeluxeJade: 40},
			{Tier: 5, RequiredXP: 800, FreeTitle: "仙海宝箱×2 + 灵币 +8,000", FreeCoins: 8000, FreeItemID: "chest", FreeItemCount: 2, DeluxeTitle: "纯外观：脆玉古筝爆金音效包", DeluxeCosmeticID: "cos_sfx_guzheng_gold"},
			{Tier: 6, RequiredXP: 1200, FreeTitle: "灵币 +15,000 + 碎片×30", FreeCoins: 15000, FreeShards: 30, DeluxeTitle: "大招换肤：青龙偃月刀", DeluxeCosmeticID: "cos_sword_green_dragon"},
		},
	},
	{
		ID:              "pass_liangshan",
		VolumeNumber:    3,
		Title:           "第 3 卷 · 梁山聚义游历手记",
		Subtitle:        "终奖：全桌结算横幅「御海斩龙」",
		IconID:          "characters/classics-v1/lu-zhishen-portrait",
		DeluxePriceJade: 120,
		PriceDisplay:    "120 灵玉 / ¥12 永不过期",
		MaxXP:           1200,
		NeverExpires:    true,
		Tiers: []TravelPassTier{
			{Tier: 1, RequiredXP: 50, FreeTitle: "灵币 +3,000", FreeCoins: 3000, DeluxeTitle: "灵玉 +25", DeluxeJade: 25},
			{Tier: 2, RequiredXP: 150, FreeTitle: "冰封符×4 + 碎片×12", FreeShards: 12, FreeItemID: "ice", FreeItemCount: 4, DeluxeTitle: "纯外观：名著拜年整活语音包", DeluxeCosmeticID: "cos_voice_spring_festive"},
			{Tier: 3, RequiredXP: 300, FreeTitle: "灵币 +6,000 + 灵贝×12", FreeCoins: 6000, FreeShells: 12, DeluxeTitle: "灵玉 +35", DeluxeJade: 35},
			{Tier: 4, RequiredXP: 500, FreeTitle: "雷网符×4 + 碎片×20", FreeShards: 20, FreeItemID: "thunder", FreeItemCount: 4, DeluxeTitle: "纯外观：招财元宝雨弹道套件", DeluxeCosmeticID: "cos_fx_gold_ingot_rain"},
			{Tier: 5, RequiredXP: 800, FreeTitle: "仙海宝箱×2 + 灵币 +9,000", FreeCoins: 9000, FreeItemID: "chest", FreeItemCount: 2, DeluxeTitle: "灵玉 +50", DeluxeJade: 50},
			{Tier: 6, RequiredXP: 1200, FreeTitle: "灵币 +15,000 + 灵贝×25", FreeCoins: 15000, FreeShells: 25, DeluxeTitle: "全桌荣耀横幅：御海斩龙", DeluxeCosmeticID: "cos_mvp_dragon_slayer"},
		},
	},
	{
		ID:              "pass_journey_west",
		VolumeNumber:    4,
		Title:           "第 4 卷 · 大圣闹海游历手记",
		Subtitle:        "终奖：大招换肤「齐天金箍棒」",
		IconID:          "characters/classics-v1/sun-wukong-portrait",
		DeluxePriceJade: 120,
		PriceDisplay:    "120 灵玉 / ¥12 永不过期",
		MaxXP:           1200,
		NeverExpires:    true,
		Tiers: []TravelPassTier{
			{Tier: 1, RequiredXP: 50, FreeTitle: "灵币 +3,500", FreeCoins: 3500, DeluxeTitle: "灵玉 +30", DeluxeJade: 30},
			{Tier: 2, RequiredXP: 150, FreeTitle: "雷网符×3 + 碎片×15", FreeShards: 15, FreeItemID: "thunder", FreeItemCount: 3, DeluxeTitle: "灵玉 +30", DeluxeJade: 30},
			{Tier: 3, RequiredXP: 300, FreeTitle: "灵币 +7,000 + 灵贝×12", FreeCoins: 7000, FreeShells: 12, DeluxeTitle: "大招换肤：哪吒火尖枪", DeluxeCosmeticID: "cos_sword_fire_spear"},
			{Tier: 4, RequiredXP: 500, FreeTitle: "冰封符×4 + 碎片×20", FreeShards: 20, FreeItemID: "ice", FreeItemCount: 4, DeluxeTitle: "灵玉 +40", DeluxeJade: 40},
			{Tier: 5, RequiredXP: 800, FreeTitle: "仙海宝箱×2 + 灵币 +10,000", FreeCoins: 10000, FreeItemID: "chest", FreeItemCount: 2, DeluxeTitle: "纯外观：招财元宝雨弹道套件", DeluxeCosmeticID: "cos_fx_gold_ingot_rain"},
			{Tier: 6, RequiredXP: 1200, FreeTitle: "灵币 +16,000 + 碎片×35", FreeCoins: 16000, FreeShards: 35, DeluxeTitle: "大招换肤：齐天金箍棒", DeluxeCosmeticID: "cos_sword_ruyi_staff"},
		},
	},
	{
		ID:              "pass_dragon_palace",
		VolumeNumber:    5,
		Title:           "第 5 卷 · 东海龙宫游历手记",
		Subtitle:        "终奖：全桌共享「东海龙宫盛宴」主题",
		IconID:          "scenes/scene-palace",
		DeluxePriceJade: 150,
		PriceDisplay:    "150 灵玉 / ¥15 永不过期",
		MaxXP:           1200,
		NeverExpires:    true,
		Tiers: []TravelPassTier{
			{Tier: 1, RequiredXP: 50, FreeTitle: "灵币 +4,000", FreeCoins: 4000, DeluxeTitle: "灵玉 +35", DeluxeJade: 35},
			{Tier: 2, RequiredXP: 150, FreeTitle: "冰封符×4 + 灵贝×12", FreeShells: 12, FreeItemID: "ice", FreeItemCount: 4, DeluxeTitle: "纯外观：脆玉古筝爆金音效包", DeluxeCosmeticID: "cos_sfx_guzheng_gold"},
			{Tier: 3, RequiredXP: 300, FreeTitle: "灵币 +8,000 + 碎片×20", FreeCoins: 8000, FreeShards: 20, DeluxeTitle: "灵玉 +45", DeluxeJade: 45},
			{Tier: 4, RequiredXP: 500, FreeTitle: "雷网符×4 + 灵贝×16", FreeShells: 16, FreeItemID: "thunder", FreeItemCount: 4, DeluxeTitle: "纯外观：全桌荣耀横幅·御海斩龙", DeluxeCosmeticID: "cos_mvp_dragon_slayer"},
			{Tier: 5, RequiredXP: 800, FreeTitle: "仙海宝箱×3 + 灵币 +12,000", FreeCoins: 12000, FreeItemID: "chest", FreeItemCount: 3, DeluxeTitle: "灵玉 +50", DeluxeJade: 50},
			{Tier: 6, RequiredXP: 1200, FreeTitle: "灵币 +20,000 + 碎片×40", FreeCoins: 20000, FreeShards: 40, DeluxeTitle: "全桌共享主题：东海龙宫盛宴", DeluxeCosmeticID: "cos_room_dragon_palace_feast"},
		},
	},
}

var LightCardCatalog = []LightCardPlan{
	{
		ID:                "light_card_monthly",
		Title:             "仙渔轻享月卡 · 30 天（零每日打卡）",
		Description:       "绝不拆成每天上线领！开卡一次性直赠 60 灵玉 + 每周 3 次全衣柜 1 小时随心试穿 + 开黑房主自选主题权（0 数值加成）。",
		DurationDays:      30,
		PriceJade:         150,
		PriceDisplay:      "150 灵玉 / ¥15 (30天)",
		InstantBonusJade:  60,
		InstantCosmeticID: "cos_frame_fortune_gold",
		WeeklyFreeTrials:  LightCardWeeklyTrials,
		ZeroDailyCheckIn:  true,
		IconID:            "icons/monetization-v1/ad-free-card",
	},
	{
		ID:                "light_card_quarterly",
		Title:             "仙渔轻享季卡 · 90 天（省 70 灵玉）",
		Description:       "90 天高性价比轻享特权（可叠加至 180 天）：开卡一次直赠 180 灵玉 + 永久「八方来财」称号 + 每周 3 次全衣柜随心试穿（0 数值）。",
		DurationDays:      90,
		PriceJade:         380,
		PriceDisplay:      "380 灵玉 / ¥38 (90天)",
		InstantBonusJade:  180,
		InstantCosmeticID: "cos_title_fortune_master",
		WeeklyFreeTrials:  LightCardWeeklyTrials,
		ZeroDailyCheckIn:  true,
		IconID:            "icons/monetization-v1/travel-pass-emblem",
	},
}

var SeasonalChoiceBoxCatalog = []SeasonalChoiceBox{
	{
		ID:            "choice_spring_four_select",
		Title:         "新春纯外观四选一自选匣（7.3折）",
		Description:   "无凑数、免开箱！直接任选 1 款高曝光纯外观永久入库（齐天金箍棒 / 哪吒火尖枪 / 招财元宝雨 / 御海斩龙横幅，0 数值）。",
		IconID:        "icons/multiplayer-v3/table-red-packet",
		Currency:      "jade",
		OriginalPrice: 120,
		Price:         88,
		LimitCount:    2,
		StartTimeMs:   0,
		EndTimeMs:     0,
		ChoiceIDs:     []string{"cos_sword_ruyi_staff", "cos_sword_fire_spear", "cos_fx_gold_ingot_rain", "cos_mvp_dragon_slayer"},
	},
	{
		ID:            "choice_future_festival_preview",
		Title:         "2028 中秋仙海典藏四选一匣（定时潜伏样例）",
		Description:   "提前配表无值守上架：未到时间窗自动隐藏且服务端拒购，到点零停服自动开售（0 数值）。",
		IconID:        "icons/chest",
		Currency:      "jade",
		OriginalPrice: 150,
		Price:         98,
		LimitCount:    1,
		StartTimeMs:   1853971200000, // 2028-10-01 00:00 UTC
		EndTimeMs:     1855267200000, // 2028-10-16 00:00 UTC
		ChoiceIDs:     []string{"cos_room_dragon_palace_feast", "cos_sword_green_dragon", "cos_fx_jade_lightning", "cos_sfx_guzheng_gold"},
	},
}

var TableCelebrationCatalog = []TableCelebrationItem{
	{
		ID:                  "cel_sky_lantern",
		Title:               "天海祈福灵灯（全桌特效+红包）",
		Description:         "在 4 人渔桌放飞祈福天灯：全桌共享浪漫灵灯演出，同桌道友各领 +300 绑定灵币喜气红包（0 数值，设周领上限防蹲点）。",
		IconID:              "icons/multiplayer-v3/table-red-packet",
		PriceJade:           20,
		TeammatePacketCoins: 300,
		BannerText:          "放飞【天海祈福灵灯】，邀全桌道友共沾福气！",
	},
	{
		ID:                  "cel_fortune_fireworks",
		Title:               "财神元宝烟花（全桌特效+红包）",
		Description:         "斩龙/开黑必点！全桌绽放新春财神元宝烟花，同桌道友各领 +800 绑定灵币喜气红包（0 数值，设周领上限防挂机）。",
		IconID:              "ui/spring-festival-v1/celebration-banner",
		PriceJade:           50,
		TeammatePacketCoins: 800,
		BannerText:          "燃放【新春财神烟花】，请全桌道友抢招财红包！",
	},
	{
		ID:                  "cel_immortal_tea",
		Title:               "仙港请茶席（全桌豪礼+红包）",
		Description:         "开黑社牛排面！在桌摆开仙港招财茶席，全桌道友各领 +1,000 绑定灵币喜气红包（0 数值）。",
		IconID:              "icons/pearl",
		PriceJade:           60,
		TeammatePacketCoins: 1000,
		BannerText:          "摆开【仙港招财茶席】，请全桌道友共饮爆金茶！",
	},
}

var VoluntaryAdPlacementsCatalog = []VoluntaryAdPlacementSpec{
	{
		PlacementID: "harbor_bonus",
		Title:       "仙港自愿福礼（周池 35 次 · 不逼日清）",
		Description: "纯自愿观看或持「永久免广卡」直接秒领，按周刷新绝无每日打卡压力",
		RewardText:  "+1,500 灵币 + 5 灵玉碎片",
	},
	{
		PlacementID: "cosmetic_trial_1h",
		Title:       "衣柜续时试穿（1 小时免费体验）",
		Description: "对任意未拥有纯外观延长 1 小时实机试用（绝不送永久权，先爽再决定是否买）",
		RewardText:  "指定纯外观 1 小时试用",
		NeedsTarget: true,
	},
	{
		PlacementID: "relief_double",
		Title:       "灵泉救济加码彩礼（常规房）",
		Description: "正常游历或灵币偏少时自愿加码补给（不影响公平晋级赛筹码）",
		RewardText:  "+3,000 灵币 + 10 灵玉碎片",
	},
}

var EntitlementCatalog = []EntitlementOffer{
	{
		ID:              "ad_free_forever",
		TierScope:       "minigame_web",
		Title:           "永久免广告特权卡",
		Description:     "小游戏/网页端一次性低价买断：永久跳过全部 3 类自愿激励视频广告，直接一键秒领福礼与试穿（全游戏永无强制插屏）！",
		PriceDisplay:    "¥18 一次性永久",
		IconID:          "icons/monetization-v1/ad-free-card",
		NeverExpires:    true,
		GrantBonusJade:  60,
		SkipsRewardedAd: true,
	},
	{
		ID:           "travel_pass_deluxe",
		TierScope:    "all_platform",
		Title:        "永不过期 · 游历手记第 1 卷典藏轨",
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
		IconID:         "icons/gift",
		NeverExpires:   true,
		GrantCosmetics: []string{"cos_room_spring_banquet", "cos_frame_fortune_gold"},
		GrantBonusJade: 180,
		SharesForTable: true,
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
	{
		ID:             "dlc_host_party_pack",
		TierScope:      "pc_console_dlc",
		Title:          "东海开黑支持者典藏包 · 一人买断全桌同游 (Steam/PC DLC)",
		Description:    "房主拥有即可带 3 位免费好友共享「东海龙宫盛宴」全桌主题，并赠「齐天金箍棒」大招皮肤 +「御海斩龙」全桌横幅 + 240 灵玉（0 数值）。",
		PriceDisplay:   "¥28 支持者 DLC",
		IconID:         "scenes/scene-palace",
		NeverExpires:   true,
		GrantCosmetics: []string{"cos_room_dragon_palace_feast", "cos_sword_ruyi_staff", "cos_mvp_dragon_slayer"},
		GrantBonusJade: 240,
		SharesForTable: true,
	},
}

var CosmeticBundleCatalog = []CosmeticBundle{
	{
		ID:            "bundle_spring_fortune_set",
		Title:         "新春招财全套外观组合包（8折）",
		Description:   "内含招财金元宝头像框 + 全桌共享「新春聚宝海宴」主题 + 玉金流光炮台光环；已拥有单品自动折减差价，0 数值加成！",
		IconID:        "icons/gift",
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
	{
		ID:            "bundle_sword_master_pack",
		Title:         "三界神兵大招换肤组合包（8折）",
		Description:   "一次集齐齐天金箍棒 + 哪吒火尖枪 + 青龙偃月刀三款贯海仙剑换肤；已拥有自动折减，0 数值加成！",
		IconID:        "characters/classics-v1/sun-wukong-portrait",
		Currency:      "jade",
		OriginalPrice: 360,
		BundlePrice:   288,
		DiscountPct:   20,
		CombatBonus:   0,
		CosmeticIDs:   []string{"cos_sword_ruyi_staff", "cos_sword_fire_spear", "cos_sword_green_dragon"},
	},
	{
		ID:            "bundle_festive_fx_pack",
		Title:         "招财爆金视听排面组合包（8折）",
		Description:   "内含招财元宝雨弹道 + 御海斩龙全桌横幅 + 脆玉古筝爆金音效包；已拥有自动扣减，0 数值加成！",
		IconID:        "ui/spring-festival-v1/celebration-banner",
		Currency:      "jade",
		OriginalPrice: 230,
		BundlePrice:   184,
		DiscountPct:   20,
		CombatBonus:   0,
		CosmeticIDs:   []string{"cos_fx_gold_ingot_rain", "cos_mvp_dragon_slayer", "cos_sfx_guzheng_gold"},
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
	for _, it := range ShopCatalog {
		// Jade is bought with real money: it may only buy cosmetics, never shards/coins/keys that feed cannon power.
		if it.Currency == "jade" {
			return fmt.Errorf("shop item %s is jade-priced but grants gameplay items (pay-to-win)", it.ID)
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
	for _, book := range TravelPassBookCatalog {
		if book.CombatBonus != 0 {
			return fmt.Errorf("travel pass book %s violates combat_bonus == 0", book.ID)
		}
		if !book.NeverExpires {
			return fmt.Errorf("travel pass book %s must be never-expiring", book.ID)
		}
		for _, tr := range book.Tiers {
			if tr.FreeCosmeticID != "" && findCosmetic(tr.FreeCosmeticID) == nil {
				return fmt.Errorf("book %s tier %d unknown free cosmetic %s", book.ID, tr.Tier, tr.FreeCosmeticID)
			}
			if tr.DeluxeCosmeticID != "" && findCosmetic(tr.DeluxeCosmeticID) == nil {
				return fmt.Errorf("book %s tier %d unknown deluxe cosmetic %s", book.ID, tr.Tier, tr.DeluxeCosmeticID)
			}
		}
	}
	for _, lc := range LightCardCatalog {
		if lc.CombatBonus != 0 || !lc.ZeroDailyCheckIn {
			return fmt.Errorf("light card %s violates ethical invariants", lc.ID)
		}
		if lc.InstantCosmeticID != "" && findCosmetic(lc.InstantCosmeticID) == nil {
			return fmt.Errorf("light card %s references unknown cosmetic %s", lc.ID, lc.InstantCosmeticID)
		}
	}
	for _, cb := range SeasonalChoiceBoxCatalog {
		if cb.CombatBonus != 0 {
			return fmt.Errorf("choice box %s violates combat_bonus == 0", cb.ID)
		}
		if len(cb.ChoiceIDs) < 2 || cb.Price <= 0 || cb.Price >= cb.OriginalPrice {
			return fmt.Errorf("choice box %s invalid options or discount", cb.ID)
		}
		if cb.StartTimeMs > 0 && cb.EndTimeMs > 0 && cb.EndTimeMs <= cb.StartTimeMs {
			return fmt.Errorf("choice box %s invalid schedule window", cb.ID)
		}
		for _, cid := range cb.ChoiceIDs {
			if findCosmetic(cid) == nil {
				return fmt.Errorf("choice box %s unknown cosmetic %s", cb.ID, cid)
			}
		}
	}
	for _, cel := range TableCelebrationCatalog {
		if cel.CombatBonus != 0 || cel.PriceJade <= 0 || cel.TeammatePacketCoins <= 0 {
			return fmt.Errorf("table celebration %s violates invariants", cel.ID)
		}
	}
	for _, e := range EntitlementCatalog {
		if e.CombatBonus != 0 {
			return fmt.Errorf("entitlement %s violates combat_bonus == 0 invariant (got %d)", e.ID, e.CombatBonus)
		}
		if !e.NeverExpires {
			return fmt.Errorf("entitlement %s must be never-expiring", e.ID)
		}
		for _, cid := range e.GrantCosmetics {
			if findCosmetic(cid) == nil {
				return fmt.Errorf("entitlement %s references unknown cosmetic %s", e.ID, cid)
			}
		}
	}
	for _, cm := range CodexMilestoneCatalog {
		if cm.CombatBonus != 0 {
			return fmt.Errorf("codex milestone %d violates combat_bonus == 0", cm.TargetSpecies)
		}
		if findCosmetic(cm.CosmeticID) == nil {
			return fmt.Errorf("codex milestone %d references unknown cosmetic %s", cm.TargetSpecies, cm.CosmeticID)
		}
	}
	return nil
}

func BuildMonetizationCatalog() MonetizationCatalogPayload {
	return BuildMonetizationCatalogForChannel("standard", time.Now().UnixMilli())
}

// BuildMonetizationCatalogForChannel enforces store/platform review isolation (xuanming B5):
//   - "cn_no_isbn_minigame": hides all real-money IAP/gifting/DLC/LightCard; keeps voluntary IAA + free shells cosmetics
//   - "steam_pc": hides voluntary ads; enables transparent DLC, cosmetics, bookshelf, light cards
//   - "standard": full ethical catalog
func BuildMonetizationCatalogForChannel(channelMode string, nowMs int64) MonetizationCatalogPayload {
	mode := strings.TrimSpace(strings.ToLower(channelMode))
	if mode == "" {
		mode = "standard"
	}
	comp := ChannelCompliance{
		ChannelMode:      mode,
		AllowIAP:         mode != "cn_no_isbn_minigame",
		AllowGifting:     mode != "cn_no_isbn_minigame",
		AllowVoluntaryAd: mode != "steam_pc",
	}

	// Only expose currently open Seasonal Choice Boxes (unattended time-window gating)
	var activeChoiceBoxes []SeasonalChoiceBox
	if comp.AllowIAP {
		for _, cb := range SeasonalChoiceBoxCatalog {
			if isChoiceBoxOpenAt(cb, nowMs) {
				activeChoiceBoxes = append(activeChoiceBoxes, cb)
			}
		}
	}

	var entitlements []EntitlementOffer
	if comp.AllowIAP {
		for _, e := range EntitlementCatalog {
			if mode == "steam_pc" && e.TierScope == "minigame_web" {
				continue
			}
			entitlements = append(entitlements, e)
		}
	}

	var lightCards []LightCardPlan
	var celebrations []TableCelebrationItem
	if comp.AllowIAP {
		lightCards = append(lightCards, LightCardCatalog...)
		celebrations = append(celebrations, TableCelebrationCatalog...)
	}

	var adPlacements []VoluntaryAdPlacementSpec
	if comp.AllowVoluntaryAd {
		adPlacements = append(adPlacements, VoluntaryAdPlacementsCatalog...)
	}

	return MonetizationCatalogPayload{
		Policy:                CurrentEthicalPolicy,
		Compliance:            comp,
		ServerTimeMs:          nowMs,
		Cosmetics:             CosmeticCatalog,
		Bundles:               CosmeticBundleCatalog,
		TravelPass:            TravelPassCatalog,
		TravelPassBooks:       TravelPassBookCatalog,
		LightCards:            lightCards,
		ChoiceBoxes:           activeChoiceBoxes,
		TableCelebrations:     celebrations,
		VoluntaryAdPlacements: adPlacements,
		Entitlements:          entitlements,
		CodexMilestones:       CodexMilestoneCatalog,
		AdDailyCap:            VoluntaryAdDailyCap,
		AdWeeklyCap:           VoluntaryAdWeeklyCap,
		CelebrationWeeklyCap:  CelebrationWeeklyRecvCapCoins,
	}
}

func isChoiceBoxOpenAt(cb SeasonalChoiceBox, nowMs int64) bool {
	if cb.StartTimeMs > 0 && nowMs < cb.StartTimeMs {
		return false
	}
	if cb.EndTimeMs > 0 && nowMs >= cb.EndTimeMs {
		return false
	}
	return true
}

func findCosmetic(id string) *CosmeticItem {
	for i := range CosmeticCatalog {
		if CosmeticCatalog[i].ID == id {
			return &CosmeticCatalog[i]
		}
	}
	return nil
}

func findTravelPassBook(id string) *TravelPassBook {
	for i := range TravelPassBookCatalog {
		if TravelPassBookCatalog[i].ID == id {
			return &TravelPassBookCatalog[i]
		}
	}
	return nil
}

func findLightCard(id string) *LightCardPlan {
	for i := range LightCardCatalog {
		if LightCardCatalog[i].ID == id {
			return &LightCardCatalog[i]
		}
	}
	return nil
}

func findChoiceBox(id string) *SeasonalChoiceBox {
	for i := range SeasonalChoiceBoxCatalog {
		if SeasonalChoiceBoxCatalog[i].ID == id {
			return &SeasonalChoiceBoxCatalog[i]
		}
	}
	return nil
}

func FindTableCelebration(id string) *TableCelebrationItem {
	for i := range TableCelebrationCatalog {
		if TableCelebrationCatalog[i].ID == id {
			return &TableCelebrationCatalog[i]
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

func removeString(list []string, target string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s != target {
			out = append(out, s)
		}
	}
	return out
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
	if p.ActiveTravelPassID == "" || findTravelPassBook(p.ActiveTravelPassID) == nil {
		p.ActiveTravelPassID = DefaultTravelPassBookID
	}
	if p.TravelPassBookXP == nil {
		p.TravelPassBookXP = make(map[string]uint32)
	}
	if p.TravelPassBookFreeClaimed == nil {
		p.TravelPassBookFreeClaimed = make(map[string][]int)
	}
	if p.TravelPassBookDeluxeClaimed == nil {
		p.TravelPassBookDeluxeClaimed = make(map[string][]int)
	}
	if p.TravelPassBookDeluxeOwned == nil {
		p.TravelPassBookDeluxeOwned = make(map[string]bool)
	}
	if p.ActiveCosmeticTrials == nil {
		p.ActiveCosmeticTrials = make(map[string]int64)
	}
	if p.ChoiceBoxBought == nil {
		p.ChoiceBoxBought = make(map[string]int)
	}
	// Seamless migration of legacy Vol 1 progress & entitlement
	if p.TravelPassXP > p.TravelPassBookXP[DefaultTravelPassBookID] {
		p.TravelPassBookXP[DefaultTravelPassBookID] = p.TravelPassXP
	}
	if p.Entitlements["travel_pass_deluxe"] {
		p.TravelPassBookDeluxeOwned[DefaultTravelPassBookID] = true
	}
	for _, t := range p.TravelPassFreeClaimed {
		if !hasInt(p.TravelPassBookFreeClaimed[DefaultTravelPassBookID], t) {
			p.TravelPassBookFreeClaimed[DefaultTravelPassBookID] = append(p.TravelPassBookFreeClaimed[DefaultTravelPassBookID], t)
		}
	}
	for _, t := range p.TravelPassDeluxeClaimed {
		if !hasInt(p.TravelPassBookDeluxeClaimed[DefaultTravelPassBookID], t) {
			p.TravelPassBookDeluxeClaimed[DefaultTravelPassBookID] = append(p.TravelPassBookDeluxeClaimed[DefaultTravelPassBookID], t)
		}
	}
}

func syncLegacyVol1PassFieldsLocked(p *Profile) {
	p.TravelPassXP = p.TravelPassBookXP[DefaultTravelPassBookID]
	p.TravelPassFreeClaimed = append([]int(nil), p.TravelPassBookFreeClaimed[DefaultTravelPassBookID]...)
	p.TravelPassDeluxeClaimed = append([]int(nil), p.TravelPassBookDeluxeClaimed[DefaultTravelPassBookID]...)
	if p.TravelPassBookDeluxeOwned[DefaultTravelPassBookID] {
		p.Entitlements["travel_pass_deluxe"] = true
	}
}

// addTravelPassXPLocked adds XP strictly to the single active book (xuanming M-1 anti-multi-fill),
// automatically rolling over to the next incomplete book when the current book hits MaxXP!
func addTravelPassXPLocked(p *Profile, xp uint32) {
	if xp == 0 {
		return
	}
	ensureMonetizationFieldsLocked(p)
	book := findTravelPassBook(p.ActiveTravelPassID)
	if book == nil {
		book = &TravelPassBookCatalog[0]
		p.ActiveTravelPassID = book.ID
	}
	if p.TravelPassBookXP[book.ID] >= book.MaxXP {
		for i := range TravelPassBookCatalog {
			cand := &TravelPassBookCatalog[i]
			if p.TravelPassBookXP[cand.ID] < cand.MaxXP {
				book = cand
				p.ActiveTravelPassID = cand.ID
				break
			}
		}
	}
	next := p.TravelPassBookXP[book.ID] + xp
	if next > book.MaxXP {
		next = book.MaxXP
	}
	p.TravelPassBookXP[book.ID] = next
	syncLegacyVol1PassFieldsLocked(p)
}

func buildTravelPassBookStates(p *Profile) []TravelPassBookState {
	out := make([]TravelPassBookState, 0, len(TravelPassBookCatalog))
	activeID := p.ActiveTravelPassID
	if activeID == "" {
		activeID = DefaultTravelPassBookID
	}
	for _, b := range TravelPassBookCatalog {
		xp := p.TravelPassBookXP[b.ID]
		if b.ID == DefaultTravelPassBookID && p.TravelPassXP > xp {
			xp = p.TravelPassXP
		}
		deluxeOwned := p.TravelPassBookDeluxeOwned[b.ID]
		if b.LegacyEntitlement != "" && p.Entitlements[b.LegacyEntitlement] {
			deluxeOwned = true
		}
		out = append(out, TravelPassBookState{
			BookID:        b.ID,
			XP:            xp,
			MaxXP:         b.MaxXP,
			DeluxeOwned:   deluxeOwned,
			IsActive:      b.ID == activeID,
			FreeClaimed:   append([]int(nil), p.TravelPassBookFreeClaimed[b.ID]...),
			DeluxeClaimed: append([]int(nil), p.TravelPassBookDeluxeClaimed[b.ID]...),
		})
	}
	return out
}

func grantCosmeticLocked(p *Profile, cosmeticID string) {
	if cosmeticID == "" {
		return
	}
	if !hasString(p.OwnedCosmetics, cosmeticID) {
		p.OwnedCosmetics = append(p.OwnedCosmetics, cosmeticID)
	}
	delete(p.ActiveCosmeticTrials, cosmeticID)
	clearRevokedGiftHardGateIfPurchasedLocked(p, cosmeticID)
	if item := findCosmetic(cosmeticID); item != nil && p.EquippedCosmetics[item.Slot] == "" {
		p.EquippedCosmetics[item.Slot] = item.ID
	}
}

func resolveEffectiveSlotCosmeticLocked(p *Profile, slot string, nowMs int64) string {
	// Active 1-match trial takes top priority while seated in a match (auto-reclaimed on leave).
	if mcid := p.ActiveMatchTrials[slot]; mcid != "" {
		return mcid
	}
	// Active 1h trial overrides slot temporarily so players experience the cosmetic live in rooms!
	for cid, exp := range p.ActiveCosmeticTrials {
		if exp > nowMs {
			if c := findCosmetic(cid); c != nil && c.Slot == slot {
				return cid
			}
		}
	}
	cid := p.EquippedCosmetics[slot]
	if cid == DefaultFreeCompanionPetID && slot == SlotCompanionPet {
		return DefaultFreeCompanionPetID
	}
	if cid != "" && hasString(p.OwnedCosmetics, cid) && !isBlockedByRevokedGiftHardGateLocked(p, cid) {
		return cid
	}
	if slot == SlotCompanionPet {
		return DefaultFreeCompanionPetID
	}
	return ""
}

// GetEquippedCosmetics returns active pure-cosmetic IDs (including active 1h trials) for seat & table sync.
func (s *Store) GetEquippedCosmetics(playerID uint64) (frameID, roomThemeID, titleBadge string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return "", "", ""
	}
	ensureMonetizationFieldsLocked(p)
	nowMs := time.Now().UnixMilli()
	frameID = resolveEffectiveSlotCosmeticLocked(p, "frame", nowMs)
	roomThemeID = resolveEffectiveSlotCosmeticLocked(p, "room_theme", nowMs)
	if titleID := resolveEffectiveSlotCosmeticLocked(p, "title", nowMs); titleID != "" {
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
	case "free_codex":
		return Profile{}, "", errors.New("该纯外观为图鉴收集免费里程碑奖励，无需购买，解锁对应鱼种即可在图鉴中免费领取！")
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
	delete(p.ActiveCosmeticTrials, item.ID)
	clearRevokedGiftHardGateIfPurchasedLocked(p, item.ID)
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
	if isBlockedByRevokedGiftHardGateLocked(p, item.ID) {
		return Profile{}, "", errors.New("该受赠外观因赠礼方支付撤单已被风控位图锁定回收，如需穿戴请自行解锁")
	}
	if item.ID != DefaultFreeCompanionPetID && !hasString(p.OwnedCosmetics, item.ID) {
		return Profile{}, "", errors.New("尚未拥有该外观，请先免费试穿或在纯外观商城解锁")
	}
	p.EquippedCosmetics[item.Slot] = item.ID
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已佩戴外观「%s」！", item.Title), nil
}

// StartCosmeticTrial grants a 1-hour try-before-buy preview of an unowned cosmetic (NEVER permanent!).
// Each cosmetic gets 1 free lifetime trial; active Light Card holders also receive 3 weekly re-trials.
func (s *Store) StartCosmeticTrial(playerID uint64, cosmeticID string) (Profile, int64, string, error) {
	return s.startCosmeticTrialAt(playerID, cosmeticID, time.Now().UnixMilli(), false)
}

func (s *Store) startCosmeticTrialAt(playerID uint64, cosmeticID string, nowMs int64, fromVoluntaryAd bool) (Profile, int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, 0, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	item := findCosmetic(cosmeticID)
	if item == nil {
		return Profile{}, 0, "", errors.New("外观不存在")
	}
	if hasString(p.OwnedCosmetics, item.ID) {
		return cloneProfile(p), 0, "", errors.New("您已永久拥有该外观，直接佩戴即可，无需试用")
	}

	usedBefore := hasString(p.CosmeticTrialUsed, item.ID)
	sourceLabel := "首次免费试穿"
	if usedBefore && !fromVoluntaryAd {
		// Check Light Card weekly 3x flexible trials (UTC+8 Monday 05:00 reset, anti-clock-rollback)
		if p.LightCardExpiresAtMs <= nowMs {
			return cloneProfile(p), 0, "", errors.New("该外观已完成首次免费试穿；可观看自愿激励视频续试，或开通仙渔轻享卡每周享 3 次随心试穿")
		}
		weekStart := ResolveWeekStartMs(uint64(nowMs))
		if weekStart > p.LightCardTrialWeekStartMs {
			p.LightCardTrialWeekStartMs = weekStart
			p.LightCardTrialUsed = 0
		}
		if p.LightCardTrialUsed >= LightCardWeeklyTrials {
			return cloneProfile(p), 0, "", fmt.Errorf("本周轻享卡 %d 次随心试穿已用完（下周一 05:00 刷新）", LightCardWeeklyTrials)
		}
		p.LightCardTrialUsed++
		sourceLabel = fmt.Sprintf("轻享卡本周随心试穿 (%d/%d)", p.LightCardTrialUsed, LightCardWeeklyTrials)
	} else if !usedBefore && !fromVoluntaryAd {
		p.CosmeticTrialUsed = append(p.CosmeticTrialUsed, item.ID)
	} else if fromVoluntaryAd {
		sourceLabel = "自愿激励续时试穿"
	}

	// Replace any existing trial on the same slot so only 1 trial per slot is active
	for cid := range p.ActiveCosmeticTrials {
		if c := findCosmetic(cid); c != nil && c.Slot == item.Slot {
			delete(p.ActiveCosmeticTrials, cid)
		}
	}
	expMs := nowMs + CosmeticTrialDurationMs
	p.ActiveCosmeticTrials[item.ID] = expMs
	s.persistLocked()
	return cloneProfile(p), expMs, fmt.Sprintf("已开启「%s」1 小时实机试用（%s · 到期自动还原，0 数值）！", item.Title, sourceLabel), nil
}

// SelectActiveTravelPass switches the active volume on the Never-Expiring Bookshelf at 0 cost / 0 cooldown.
func (s *Store) SelectActiveTravelPass(playerID uint64, bookID string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	book := findTravelPassBook(bookID)
	if book == nil {
		return Profile{}, "", errors.New("游历手记卷宗不存在")
	}
	p.ActiveTravelPassID = book.ID
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已免费切换在研卷宗为「%s」（0 消耗、永不过期，后续捕鱼游历值将注入本卷）！", book.Title), nil
}

// UnlockTravelPassBookDeluxe unlocks a specific book's never-expiring Deluxe track using Jade.
func (s *Store) UnlockTravelPassBookDeluxe(playerID uint64, bookID string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	if bookID == "" {
		bookID = p.ActiveTravelPassID
	}
	book := findTravelPassBook(bookID)
	if book == nil {
		return Profile{}, "", errors.New("游历手记卷宗不存在")
	}
	if p.TravelPassBookDeluxeOwned[book.ID] {
		return cloneProfile(p), fmt.Sprintf("您已永久解锁「%s」典藏轨！", book.Title), nil
	}
	if p.Jade < book.DeluxePriceJade {
		return Profile{}, "", fmt.Errorf("灵玉不足（解锁「%s」典藏轨需 %d 灵玉）", book.Title, book.DeluxePriceJade)
	}
	p.Jade -= book.DeluxePriceJade
	p.TravelPassBookDeluxeOwned[book.ID] = true
	if book.LegacyEntitlement != "" {
		p.Entitlements[book.LegacyEntitlement] = true
	}
	syncLegacyVol1PassFieldsLocked(p)
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已永久解锁「%s」典藏轨（永不过期、先玩后买、0 数值加成）！", book.Title), nil
}

// ClaimTravelPassTier claims a Free or Deluxe tier from Vol 1 (legacy compatible) or active book.
func (s *Store) ClaimTravelPassTier(playerID uint64, tier int, deluxe bool) (Profile, string, error) {
	return s.ClaimTravelPassBookTier(playerID, DefaultTravelPassBookID, tier, deluxe)
}

// ClaimTravelPassBookTier claims a Free or Deluxe tier from any book on the Never-Expiring Bookshelf.
func (s *Store) ClaimTravelPassBookTier(playerID uint64, bookID string, tier int, deluxe bool) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	if bookID == "" {
		bookID = p.ActiveTravelPassID
	}
	book := findTravelPassBook(bookID)
	if book == nil {
		return Profile{}, "", errors.New("无效游历手记卷宗")
	}
	var found *TravelPassTier
	for i := range book.Tiers {
		if book.Tiers[i].Tier == tier {
			found = &book.Tiers[i]
			break
		}
	}
	if found == nil {
		return Profile{}, "", errors.New("无效游历通行证等级")
	}
	curXP := p.TravelPassBookXP[book.ID]
	if curXP < found.RequiredXP {
		return Profile{}, "", fmt.Errorf("本卷游历值不足（当前 %d / 需要 %d，捕鱼随时累计永不清零）", curXP, found.RequiredXP)
	}
	if deluxe {
		hasDeluxe := p.TravelPassBookDeluxeOwned[book.ID] || (book.LegacyEntitlement != "" && p.Entitlements[book.LegacyEntitlement])
		if !hasDeluxe {
			return Profile{}, "", fmt.Errorf("尚未解锁「%s」典藏轨", book.Title)
		}
		if hasInt(p.TravelPassBookDeluxeClaimed[book.ID], tier) {
			return Profile{}, "", errors.New("该档典藏奖励已领取")
		}
		p.TravelPassBookDeluxeClaimed[book.ID] = append(p.TravelPassBookDeluxeClaimed[book.ID], tier)
		if found.DeluxeJade > 0 {
			p.Jade += found.DeluxeJade
		}
		if found.DeluxeCosmeticID != "" {
			grantCosmeticLocked(p, found.DeluxeCosmeticID)
		}
		syncLegacyVol1PassFieldsLocked(p)
		s.persistLocked()
		return cloneProfile(p), fmt.Sprintf("已领取「%s」第 %d 档典藏奖：%s！", book.Title, tier, found.DeluxeTitle), nil
	}

	if hasInt(p.TravelPassBookFreeClaimed[book.ID], tier) {
		return Profile{}, "", errors.New("该档免费奖励已领取")
	}
	p.TravelPassBookFreeClaimed[book.ID] = append(p.TravelPassBookFreeClaimed[book.ID], tier)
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
	syncLegacyVol1PassFieldsLocked(p)
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已领取「%s」第 %d 档免费奖：%s！", book.Title, tier, found.FreeTitle), nil
}

// BuyLightCard purchases a 30d Monthly or 90d Quarterly Light Card (0 daily check-in, max 180d stack).
func (s *Store) BuyLightCard(playerID uint64, planID string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	plan := findLightCard(planID)
	if plan == nil {
		return Profile{}, "", errors.New("轻享卡套餐不存在")
	}
	nowMs := time.Now().UnixMilli()
	baseMs := nowMs
	if p.LightCardExpiresAtMs > baseMs {
		baseMs = p.LightCardExpiresAtMs
	}
	maxCapMs := nowMs + int64(LightCardMaxStackDays)*int64(DayMs)
	addMs := int64(plan.DurationDays) * int64(DayMs)
	if baseMs+addMs > maxCapMs {
		return cloneProfile(p), "", fmt.Errorf("轻享卡剩余有效期叠加不可超过 %d 天", LightCardMaxStackDays)
	}
	if p.Jade < plan.PriceJade {
		return Profile{}, "", fmt.Errorf("灵玉不足（开通「%s」需 %d 灵玉）", plan.Title, plan.PriceJade)
	}
	p.Jade -= plan.PriceJade
	p.LightCardExpiresAtMs = baseMs + addMs
	// One-time immediate gift — NEVER split into forced daily check-in claims!
	p.Jade += plan.InstantBonusJade
	if plan.InstantCosmeticID != "" {
		grantCosmeticLocked(p, plan.InstantCosmeticID)
	}
	s.persistLocked()
	remDays := int((p.LightCardExpiresAtMs - nowMs) / int64(DayMs))
	return cloneProfile(p), fmt.Sprintf("已开通「%s」（当前剩余 %d 天，一次性直赠 +%d 灵玉，每周享 %d 次随心试穿，绝无每日打卡）！",
		plan.Title, remDays, plan.InstantBonusJade, plan.WeeklyFreeTrials), nil
}

// BuyChoiceBox atomically unlocks a player's chosen cosmetic from a scheduled 4-choose-1 box (xuanming Spirit Shop V2).
func (s *Store) BuyChoiceBox(playerID uint64, boxID string, chosenIndex int, nowMs int64) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	box := findChoiceBox(boxID)
	if box == nil {
		return Profile{}, "", errors.New("自选匣不存在")
	}
	if !isChoiceBoxOpenAt(*box, nowMs) {
		return Profile{}, "", errors.New("该节庆自选匣暂未开售或活动已结束")
	}
	if chosenIndex < 0 || chosenIndex >= len(box.ChoiceIDs) {
		return Profile{}, "", errors.New("所选自选外观下标无效")
	}
	if box.LimitCount > 0 && p.ChoiceBoxBought[box.ID] >= box.LimitCount {
		return Profile{}, "", fmt.Errorf("「%s」已达限购上限（%d 份）", box.Title, box.LimitCount)
	}
	targetID := box.ChoiceIDs[chosenIndex]
	item := findCosmetic(targetID)
	if item == nil {
		return Profile{}, "", errors.New("候选项外观无效")
	}
	if hasString(p.OwnedCosmetics, item.ID) {
		return cloneProfile(p), "", fmt.Errorf("您已永久拥有「%s」，请换选匣内其他外观！", item.Title)
	}
	if p.Jade < box.Price {
		return Profile{}, "", fmt.Errorf("灵玉不足（自选匣特惠需 %d 灵玉）", box.Price)
	}
	p.Jade -= box.Price
	p.ChoiceBoxBought[box.ID]++
	grantCosmeticLocked(p, item.ID)
	p.EquippedCosmetics[item.Slot] = item.ID
	s.persistLocked()
	return cloneProfile(p), fmt.Sprintf("已购入「%s」，直接解锁并佩戴「%s」（0 数值加成）！", box.Title, item.Title), nil
}

// SpendTableCelebration deducts Jade for casting a 4-player table celebration firework/lantern/tea feast.
func (s *Store) SpendTableCelebration(playerID uint64, celebrationID string) (Profile, *TableCelebrationItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, nil, errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)
	cel := FindTableCelebration(celebrationID)
	if cel == nil {
		return Profile{}, nil, errors.New("同桌欢庆道具不存在")
	}
	if p.Jade < cel.PriceJade {
		return Profile{}, nil, fmt.Errorf("灵玉不足（燃放「%s」需 %d 灵玉）", cel.Title, cel.PriceJade)
	}
	p.Jade -= cel.PriceJade
	s.persistLocked()
	return cloneProfile(p), cel, nil
}

// CheckAndRecordCelebrationRecv enforces the anti-AFK weekly bound coin cap (12,000/week) for firework packets.
func (s *Store) CheckAndRecordCelebrationRecv(playerID uint64, coins int64, nowMs uint64) (allowedCoins int64, capped bool) {
	if coins <= 0 {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return coins, false
	}
	weekStart := ResolveWeekStartMs(nowMs)
	if weekStart > p.CelebrationRecvWeekStartMs {
		p.CelebrationRecvWeekStartMs = weekStart
		p.CelebrationRecvCoinsWeek = 0
	}
	rem := CelebrationWeeklyRecvCapCoins - p.CelebrationRecvCoinsWeek
	if rem <= 0 {
		return 0, true
	}
	grant := coins
	if grant > rem {
		grant = rem
	}
	p.CelebrationRecvCoinsWeek += grant
	s.persistLocked()
	return grant, grant < coins
}

// ClaimVoluntaryAdReward handles pure voluntary rewarded video ad bonuses (weekly pool 35/week,
// zero daily check-in pressure; ad_free_forever skips the ad cleanly on all 3 placements).
func (s *Store) ClaimVoluntaryAdReward(playerID uint64, placement string) (Profile, bool, int, string, error) {
	prof, adSkipped, _, rem, msg, err := s.ClaimVoluntaryAdPlacement(playerID, placement, "")
	return prof, adSkipped, rem, msg, err
}

// ClaimVoluntaryAdPlacement supports all 3 on-demand placements:
//   - "harbor_bonus" / "shop_fair_tab": +1,500 coins + 5 shards
//   - "cosmetic_trial_1h": grants 1h live preview of targetID (NEVER permanent!)
//   - "relief_double": +3,000 coins + 10 shards (casual recovery bonus, never tournament chips)
func (s *Store) ClaimVoluntaryAdPlacement(playerID uint64, placement, targetID string) (Profile, bool, int64, int, string, error) {
	nowMs := uint64(time.Now().UnixMilli())
	s.mu.Lock()
	p, ok := s.players[playerID]
	if !ok {
		s.mu.Unlock()
		return Profile{}, false, 0, 0, "", errors.New("player not found")
	}
	ensureMonetizationFieldsLocked(p)

	weekStart := ResolveWeekStartMs(nowMs)
	if weekStart > p.VoluntaryAdWeekStartMs {
		p.VoluntaryAdWeekStartMs = weekStart
		p.VoluntaryAdClaimsThisWeek = 0
	}
	today := time.Now().Format("2006-01-02")
	if p.VoluntaryAdDay != today {
		p.VoluntaryAdDay = today
		p.VoluntaryAdClaimsToday = 0
	}
	adSkipped := p.Entitlements["ad_free_forever"]
	if p.VoluntaryAdClaimsThisWeek >= VoluntaryAdWeeklyCap {
		cp := cloneProfile(p)
		s.mu.Unlock()
		return cp, adSkipped, 0, 0, "", fmt.Errorf("本周 %d 次自愿激励福礼已领完（下周一 05:00 刷新，不逼每日打卡）", VoluntaryAdWeeklyCap)
	}

	switch placement {
	case "cosmetic_trial_1h":
		if targetID == "" {
			s.mu.Unlock()
			return Profile{}, adSkipped, 0, VoluntaryAdWeeklyCap - p.VoluntaryAdClaimsThisWeek, "", errors.New("请指定要试穿的纯外观 ID")
		}
		if findCosmetic(targetID) == nil {
			s.mu.Unlock()
			return Profile{}, adSkipped, 0, VoluntaryAdWeeklyCap - p.VoluntaryAdClaimsThisWeek, "", errors.New("指定试穿外观不存在")
		}
		if hasString(p.OwnedCosmetics, targetID) {
			s.mu.Unlock()
			return cloneProfile(p), adSkipped, 0, VoluntaryAdWeeklyCap - p.VoluntaryAdClaimsThisWeek, "", errors.New("您已永久拥有该外观，无需试穿")
		}
		p.VoluntaryAdClaimsThisWeek++
		p.VoluntaryAdClaimsToday++
		rem := VoluntaryAdWeeklyCap - p.VoluntaryAdClaimsThisWeek
		s.mu.Unlock()
		prof, _, trialMsg, err := s.startCosmeticTrialAt(playerID, targetID, int64(nowMs), true)
		if err != nil {
			return prof, adSkipped, 0, rem, "", err
		}
		if adSkipped {
			trialMsg = "【永久免广告特权】" + trialMsg
		}
		return prof, adSkipped, 0, rem, trialMsg, nil

	case "relief_double":
		p.VoluntaryAdClaimsThisWeek++
		p.VoluntaryAdClaimsToday++
		p.Coins += VoluntaryAdReliefDoubleCoins
		p.Shards += VoluntaryAdReliefDoubleShards
		p.Bag["jade-shard"] += VoluntaryAdReliefDoubleShards
		rem := VoluntaryAdWeeklyCap - p.VoluntaryAdClaimsThisWeek
		msg := fmt.Sprintf("灵泉加码彩礼到账：+%d 灵币、+%d 碎片（本周剩 %d 次）", VoluntaryAdReliefDoubleCoins, VoluntaryAdReliefDoubleShards, rem)
		if adSkipped {
			msg = fmt.Sprintf("【永久免广告特权】直接跳过广告领取灵泉加码彩礼：+%d 灵币、+%d 碎片（本周剩 %d 次）！", VoluntaryAdReliefDoubleCoins, VoluntaryAdReliefDoubleShards, rem)
		}
		s.persistLocked()
		cp := cloneProfile(p)
		s.mu.Unlock()
		return cp, adSkipped, VoluntaryAdReliefDoubleCoins, rem, msg, nil

	default:
		p.VoluntaryAdClaimsThisWeek++
		p.VoluntaryAdClaimsToday++
		p.Coins += VoluntaryAdRewardCoins
		p.Shards += VoluntaryAdRewardShards
		p.Bag["jade-shard"] += VoluntaryAdRewardShards
		rem := VoluntaryAdWeeklyCap - p.VoluntaryAdClaimsThisWeek
		msg := fmt.Sprintf("自愿激励福礼到账：+%d 灵币、+%d 碎片（本周剩 %d 次）", VoluntaryAdRewardCoins, VoluntaryAdRewardShards, rem)
		if adSkipped {
			msg = fmt.Sprintf("【永久免广告特权】已直接跳过广告领取福礼：+%d 灵币、+%d 碎片（本周剩 %d 次）！", VoluntaryAdRewardCoins, VoluntaryAdRewardShards, rem)
		}
		s.persistLocked()
		cp := cloneProfile(p)
		s.mu.Unlock()
		return cp, adSkipped, VoluntaryAdRewardCoins, rem, msg, nil
	}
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
	if offer.ID == "travel_pass_deluxe" {
		p.TravelPassBookDeluxeOwned[DefaultTravelPassBookID] = true
	}
	if offer.GrantBonusJade > 0 {
		p.Jade += offer.GrantBonusJade
	}
	for _, cid := range offer.GrantCosmetics {
		grantCosmeticLocked(p, cid)
	}
	syncLegacyVol1PassFieldsLocked(p)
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

// GiftCosmetic sends a direct-buy 0-stat pure cosmetic OR a never-expiring Travel Pass Book deluxe pass
// to a friend, recording an auditable gift_id for chargeback revocation safety (xuanming M-4).
func (s *Store) GiftCosmetic(senderID, recipientID uint64, targetID, greeting string) (Profile, string, error) {
	prof, _, msg, err := s.GiftCosmeticWithID(senderID, recipientID, targetID, greeting)
	return prof, msg, err
}

func (s *Store) GiftCosmeticWithID(senderID, recipientID uint64, targetID, greeting string) (Profile, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if senderID == 0 || recipientID == 0 || senderID == recipientID {
		return Profile{}, "", "", errors.New("请选择有效的受赠好友 ID（不能赠送给自己）")
	}
	sender, ok := s.players[senderID]
	if !ok {
		return Profile{}, "", "", errors.New("sender not found")
	}
	ensureMonetizationFieldsLocked(sender)

	recipient, exists := s.players[recipientID]
	if !exists {
		recipient = s.newDefaultProfileLocked(recipientID, fmt.Sprintf("仙友%d", recipientID%10000), uint32(recipientID%6))
	}
	ensureMonetizationFieldsLocked(recipient)

	if greeting == "" {
		greeting = "祝道友新春招财、同桌爆金！"
	}
	nowSec := time.Now().Unix()
	giftID := fmt.Sprintf("GIFT-%d", s.nextGiftID.Add(1))

	// Branch A: Gift a Never-Expiring Travel Pass Book Deluxe Pass (e.g. "pass_three_kingdoms")
	if book := findTravelPassBook(targetID); book != nil {
		if recipient.TravelPassBookDeluxeOwned[book.ID] {
			return cloneProfile(sender), "", "", fmt.Errorf("道友「%s」已拥有「%s」典藏轨，请换赠其他卷宗！", recipient.DisplayName, book.Title)
		}
		if sender.Jade < book.DeluxePriceJade {
			return Profile{}, "", "", fmt.Errorf("灵玉不足（赠礼需 %d 灵玉）", book.DeluxePriceJade)
		}
		sender.Jade -= book.DeluxePriceJade
		recipient.TravelPassBookDeluxeOwned[book.ID] = true
		if book.LegacyEntitlement != "" {
			recipient.Entitlements[book.LegacyEntitlement] = true
		}
		syncLegacyVol1PassFieldsLocked(recipient)
		rec := ReceivedGiftRecord{GiftID: giftID, SenderID: senderID, TargetKind: "travel_pass", TargetID: book.ID, SentAtSec: nowSec}
		recipient.ReceivedGifts = append(recipient.ReceivedGifts, rec)
		s.giftLog[giftID] = GiftLedgerEntry{GiftID: giftID, SenderID: senderID, RecipientID: recipientID, TargetKind: "travel_pass", TargetID: book.ID, SentAtSec: nowSec}
		recipient.Mails = append([]MailItem{{
			MailID:    s.nextMailID.Add(1),
			Title:     fmt.Sprintf("好友赠礼 · 收到「%s」典藏轨", book.Title),
			Body:      fmt.Sprintf("您的好友「%s」(#%d) 赠予了您永不过期「%s」典藏轨（0 数值加成，已自动激活）！寄语：%s", sender.DisplayName, sender.PlayerID, book.Title, greeting),
			SentAtSec: nowSec,
			Claimed:   true,
		}}, recipient.Mails...)
		s.persistLocked()
		return cloneProfile(sender), giftID, fmt.Sprintf("已将「%s」典藏轨赠予好友「%s」(#%d)！", book.Title, recipient.DisplayName, recipient.PlayerID), nil
	}

	// Branch B: Gift a 0-stat pure cosmetic item
	item := findCosmetic(targetID)
	if item == nil {
		return Profile{}, "", "", errors.New("外观或手记商品不存在")
	}
	if item.CombatBonus != 0 {
		return Profile{}, "", "", errors.New("ethical invariant violated: cosmetic combat_bonus must be 0")
	}
	if hasString(recipient.OwnedCosmetics, item.ID) {
		return cloneProfile(sender), "", "", fmt.Errorf("道友「%s」已拥有「%s」，请换赠其他纯外观！", recipient.DisplayName, item.Title)
	}

	switch item.Currency {
	case "free_codex":
		return Profile{}, "", "", errors.New("该纯外观为图鉴收集免费里程碑专属，无法赠送，解锁鱼种即可免费领取！")
	case "jade":
		if sender.Jade < item.Price {
			return Profile{}, "", "", fmt.Errorf("灵玉不足（赠礼需 %d 灵玉）", item.Price)
		}
		sender.Jade -= item.Price
	case "shells":
		if int64(sender.Shells) < item.Price {
			return Profile{}, "", "", fmt.Errorf("灵贝不足（赠礼需 %d 灵贝）", item.Price)
		}
		sender.Shells -= uint32(item.Price)
		if sender.Bag["shell"] >= uint32(item.Price) {
			sender.Bag["shell"] -= uint32(item.Price)
		}
	default:
		return Profile{}, "", "", errors.New("不支持的货币类型")
	}

	grantCosmeticLocked(recipient, item.ID)
	rec := ReceivedGiftRecord{GiftID: giftID, SenderID: senderID, TargetKind: "cosmetic", TargetID: item.ID, SentAtSec: nowSec}
	recipient.ReceivedGifts = append(recipient.ReceivedGifts, rec)
	s.giftLog[giftID] = GiftLedgerEntry{GiftID: giftID, SenderID: senderID, RecipientID: recipientID, TargetKind: "cosmetic", TargetID: item.ID, SentAtSec: nowSec}

	recipient.Mails = append([]MailItem{{
		MailID:    s.nextMailID.Add(1),
		Title:     fmt.Sprintf("好友赠礼 · 收到纯外观「%s」", item.Title),
		Body:      fmt.Sprintf("您的好友「%s」(#%d) 赠予了您纯外观「%s」（0 数值加成，已自动解锁入库）！寄语：%s", sender.DisplayName, sender.PlayerID, item.Title, greeting),
		SentAtSec: nowSec,
		Claimed:   true,
	}}, recipient.Mails...)

	s.persistLocked()
	return cloneProfile(sender), giftID, fmt.Sprintf("已将纯外观「%s」赠予好友「%s」(#%d)，好友已自动收到解锁通知！", item.Title, recipient.DisplayName, recipient.PlayerID), nil
}

// RevokeGiftedCosmetic cleanly reclaims a gifted cosmetic or deluxe pass on payment chargeback/fraud (xuanming M-4).
func (s *Store) RevokeGiftedCosmetic(giftID, reason string) (Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.giftLog[giftID]
	if !ok {
		return Profile{}, "", errors.New("赠礼记录不存在")
	}
	if entry.Revoked {
		if rp, exists := s.players[entry.RecipientID]; exists {
			return cloneProfile(rp), "该笔赠礼已撤销，无需重复操作", nil
		}
		return Profile{}, "该笔赠礼已撤销", nil
	}
	recip, exists := s.players[entry.RecipientID]
	if !exists {
		return Profile{}, "", errors.New("受赠账号不存在")
	}
	ensureMonetizationFieldsLocked(recip)
	entry.Revoked = true
	s.giftLog[giftID] = entry
	for i := range recip.ReceivedGifts {
		if recip.ReceivedGifts[i].GiftID == giftID {
			recip.ReceivedGifts[i].Revoked = true
		}
	}

	markRevokedGiftHardGateLocked(recip, entry.TargetID)
	if entry.TargetKind == "travel_pass" {
		delete(recip.TravelPassBookDeluxeOwned, entry.TargetID)
		if b := findTravelPassBook(entry.TargetID); b != nil && b.LegacyEntitlement != "" {
			delete(recip.Entitlements, b.LegacyEntitlement)
		}
		syncLegacyVol1PassFieldsLocked(recip)
	} else {
		recip.OwnedCosmetics = removeString(recip.OwnedCosmetics, entry.TargetID)
		if item := findCosmetic(entry.TargetID); item != nil && recip.EquippedCosmetics[item.Slot] == item.ID {
			delete(recip.EquippedCosmetics, item.Slot)
		}
	}
	if reason == "" {
		reason = "赠礼方支付撤单/风控回收"
	}
	recip.Mails = append([]MailItem{{
		MailID:    s.nextMailID.Add(1),
		Title:     "赠礼撤单回收通知",
		Body:      fmt.Sprintf("因 %s，赠礼单 %s 对应纯外观/手记典藏权益已按规则回收，不影响您的正常灵币与战绩。", reason, giftID),
		SentAtSec: time.Now().Unix(),
		Claimed:   true,
	}}, recip.Mails...)
	s.persistLocked()
	return cloneProfile(recip), fmt.Sprintf("已回收赠礼 %s（受赠方 #%d 的 %s 权益已清零）", giftID, entry.RecipientID, entry.TargetID), nil
}
