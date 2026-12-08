package player

import "errors"

const (
	// Aligned with xuanming-server-mmo-cpp UTC+8 Monday 05:00 weekly calendar anchor.
	DayMs               = uint64(86_400_000)
	WeekMs              = 7 * DayMs // 604,800,000
	FirstMonday05Utc8Ms = 3*DayMs + 21*3_600_000 // 334,800,000 (1970-01-05 05:00:00 UTC+8)
)

type WeeklyTideSpec struct {
	AffixID      uint32 `json:"affix_id"` // 1..5 (Metal/Wood/Water/Fire/Earth)
	Element      string `json:"element"`
	Title        string `json:"title"`
	PositiveDesc string `json:"positive_desc"`
	Challenge    string `json:"challenge_desc"`
	BuildHint    string `json:"build_hint"`
}

type SeaSealSpec struct {
	SealID        uint32 `json:"seal_id"` // 1..4
	Title         string `json:"title"`
	Tag           string `json:"tag"`
	Description   string `json:"description"`
	ResonanceDesc string `json:"resonance_desc"`
	IconID        string `json:"icon_id"`
}

type RotationModeSpec struct {
	ModeID      uint32 `json:"mode_id"` // 1..4
	WeekSlot    uint32 `json:"week_slot"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	Description string `json:"description"`
	IconID      string `json:"icon_id"`
	IsFeatured  bool   `json:"is_featured"`
}

type GameplayRotationCatalog struct {
	ActiveTideAffixID   uint32             `json:"active_tide_affix_id"`
	ActiveRotationMode  uint32             `json:"active_rotation_mode"`
	NextWeeklySwitchMs  uint64             `json:"next_weekly_switch_ms"`
	FairRuleNote        string             `json:"fair_rule_note"`
	WeeklyTides         []WeeklyTideSpec   `json:"weekly_tides"`
	SeaSeals            []SeaSealSpec      `json:"sea_seals"`
	RotationModes       []RotationModeSpec `json:"rotation_modes"`
}

var WeeklyTideCatalog = []WeeklyTideSpec{
	{
		AffixID: 1, Element: "金", Title: "金潮 · 锋芒周",
		PositiveDesc: "攻击「破绽」Boss 与金鱼王收益 +20%，Boss 伤害 +15%",
		Challenge:    "海域 Boss 开局额外附带 12% 金甲护盾血量",
		BuildHint:    "推荐：破甲海印 + 关羽 / 贯海仙剑",
	},
	{
		AffixID: 2, Element: "木", Title: "木潮 · 聚宝周",
		PositiveDesc: "全桌悬赏与阵营羁绊收益 +25%，释放「聚鱼 / 护持」返还 30% 灵币",
		Challenge:    "Boss 狂暴周期额外召唤精英鱼护航",
		BuildHint:    "推荐：聚气海印 / 招财海印 + 梁山 / 西游羁绊",
	},
	{
		AffixID: 3, Element: "水", Title: "水潮 · 玄冰周",
		PositiveDesc: "「冰封 / 激流」效果强化 +25%，全部仙法灵币消耗 -20%",
		Challenge:    "常规鱼群游速小幅提升，更考验控场节奏",
		BuildHint:    "推荐：连锁海印 + 诸葛亮 / 寒晶炮",
	},
	{
		AffixID: 4, Element: "火", Title: "火潮 · 狂暴周",
		PositiveDesc: "全桌仙气蓄力 +30%，紫电连锁与灵爆溅射收益 +20%",
		Challenge:    "Boss 提前在 60% 血量进入狂暴怒态",
		BuildHint:    "推荐：聚气海印 + 哪吒 / 孙悟空 / 雷阵炮",
	},
	{
		AffixID: 5, Element: "土", Title: "土潮 · 反震周",
		PositiveDesc: "「护持」挡下 Boss 反击彩金翻倍（×200%）并额外 +20 仙气",
		Challenge:    "Boss 怒态反击间隔缩短，更频繁考验一键护持",
		BuildHint:    "推荐：聚气海印 + 鲁智深 / 武松",
	},
}

var SeaSealCatalog = []SeaSealSpec{
	{
		SealID: 1, Title: "破甲海印", Tag: "斩王爆发",
		Description:   "对海域 Boss 基础伤害 +12%（零氪免费、随时切换）",
		ResonanceDesc: "共鸣：使用「追踪」锁定或「贯海仙剑」命中 Boss 额外 +15% 破甲伤害",
		IconID:        "icons/cannon",
	},
	{
		SealID: 2, Title: "聚气海印", Tag: "反震狂暴",
		Description:   "释放「护持」或挡下 Boss 反击时返还 35% 技能灵币并额外 +18 仙气",
		ResonanceDesc: "共鸣：配合全桌「一键护持反震」极速点燃狂暴并打出全场破绽",
		IconID:        "icons/skill",
	},
	{
		SealID: 3, Title: "连锁海印", Tag: "冰雷连携",
		Description:   "释放「雷网」与紫电连锁捕获收益 +15%",
		ResonanceDesc: "共鸣：全桌处于「冰封」期间释放「雷网」自动延长冰封 1.5 秒",
		IconID:        "icons/thunder",
	},
	{
		SealID: 4, Title: "招财海印", Tag: "省弹聚宝",
		Description:   "命中全桌悬赏鱼或 ≥20 倍高倍鱼时，立即返还 20% 当发炮弹灵币",
		ResonanceDesc: "共鸣：持久高倍拉满不心疼，稳定提升悬赏与大鱼净收益",
		IconID:        "icons/coin-pouch",
	},
}

var RotationModeCatalog = []RotationModeSpec{
	{
		ModeID: 1, WeekSlot: 1, Title: "万炮同源 · 克隆狂欢",
		Subtitle:    "10 秒暗投选炮+急律仙法 · 全桌镜像公平",
		Description: "开局 10 秒全桌 4 人暗投选 1 门仙炮 + 1 招极限仙法；亮牌后全桌统一换炮，胜出仙法灵币消耗减半，保留全部纯外观皮肤！",
		IconID:      "icons/cannon-skin",
	},
	{
		ModeID: 2, WeekSlot: 2, Title: "阴阳潮汐 · 倍率易势",
		Subtitle:    "每 30 秒阳潮小鱼 2× / 阴潮大鱼 Boss 2×",
		Description: "顶部实时预告阴阳易势：阳潮期小鱼群 2 倍爆率与紫电扩散，阴潮期大鱼与 Boss 2 倍爆率且穿甲 +25%，节奏紧凑爽快。",
		IconID:      "icons/shell",
	},
	{
		ModeID: 3, WeekSlot: 3, Title: "灵鲤护航 · 协作守卫",
		Subtitle:    "4 人纯合作护送金鲤 · 3 波退敌双倍分红",
		Description: "4 人合力用冰封与一键护持保护「招财金鲤护卫」顶住 3 波海妖与 Boss 反击，每波保全即发全桌彩金与灵玉碎片分红。",
		IconID:      "icons/pearl",
	},
	{
		ModeID: 4, WeekSlot: 4, Title: "三界灵脉 · 阵营争锋",
		Subtitle:    "三国 / 水浒 / 西游阵营实时占领灵脉",
		Description: "按所选名著守护仙自动归队，无需额外等待——全桌捕鱼与诛 Boss 实时推进本阵营灵脉占领度，共赢全服荣誉与灵贝奖励。",
		IconID:      "icons/rank",
	},
}

// ResolveWeekStartMs returns the UTC ms of the current game week's Monday 05:00 UTC+8 boundary.
func ResolveWeekStartMs(nowMs uint64) uint64 {
	if nowMs < FirstMonday05Utc8Ms {
		return FirstMonday05Utc8Ms
	}
	weekIdx := (nowMs - FirstMonday05Utc8Ms) / WeekMs
	return FirstMonday05Utc8Ms + weekIdx*WeekMs
}

// ResolveWeeklyTideAffix deterministically maps wall-clock UTC ms to 1..5 (switches Monday 05:00 UTC+8).
func ResolveWeeklyTideAffix(nowMs uint64) uint32 {
	if nowMs < FirstMonday05Utc8Ms {
		return 1
	}
	weekIdx := (nowMs - FirstMonday05Utc8Ms) / WeekMs
	return uint32(weekIdx%5) + 1
}

// ResolveWeeklyRotationMode deterministically maps wall-clock UTC ms to 1..4 (4-week auto cycle).
func ResolveWeeklyRotationMode(nowMs uint64) uint32 {
	if nowMs < FirstMonday05Utc8Ms {
		return 1
	}
	weekIdx := (nowMs - FirstMonday05Utc8Ms) / WeekMs
	return uint32(weekIdx%4) + 1
}

func NextWeeklySwitchMs(nowMs uint64) uint64 {
	if nowMs < FirstMonday05Utc8Ms {
		return FirstMonday05Utc8Ms
	}
	weekIdx := (nowMs - FirstMonday05Utc8Ms) / WeekMs
	return FirstMonday05Utc8Ms + (weekIdx+1)*WeekMs
}

func FindWeeklyTideSpec(affixID uint32) WeeklyTideSpec {
	for _, t := range WeeklyTideCatalog {
		if t.AffixID == affixID {
			return t
		}
	}
	return WeeklyTideCatalog[0]
}

func FindRotationModeSpec(modeID uint32) RotationModeSpec {
	for _, m := range RotationModeCatalog {
		if m.ModeID == modeID {
			return m
		}
	}
	return RotationModeCatalog[0]
}

func BuildGameplayRotationCatalog(nowMs uint64) GameplayRotationCatalog {
	activeAffix := ResolveWeeklyTideAffix(nowMs)
	activeMode := ResolveWeeklyRotationMode(nowMs)
	modes := make([]RotationModeSpec, len(RotationModeCatalog))
	for i, m := range RotationModeCatalog {
		m.IsFeatured = m.ModeID == activeMode
		modes[i] = m
	}
	return GameplayRotationCatalog{
		ActiveTideAffixID:  activeAffix,
		ActiveRotationMode: activeMode,
		NextWeeklySwitchMs: NextWeeklySwitchMs(nowMs),
		FairRuleNote:       "全免费单槽海印 4 选 1 随时切换（0 氪 0 洗练 0 升星）；每周一 05:00 自动轮换五行潮汐与奇趣玩法，房间开局即冻结不跳变。",
		WeeklyTides:        append([]WeeklyTideSpec(nil), WeeklyTideCatalog...),
		SeaSeals:           append([]SeaSealSpec(nil), SeaSealCatalog...),
		RotationModes:      modes,
	}
}

func ensureRotationProfileLocked(p *Profile) {
	if p.EquippedSeaSeal < 1 || p.EquippedSeaSeal > 4 {
		p.EquippedSeaSeal = 1
	}
}

func (s *Store) GetEquippedSeaSeal(playerID uint64) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.players[playerID]; ok && p.EquippedSeaSeal >= 1 && p.EquippedSeaSeal <= 4 {
		return p.EquippedSeaSeal
	}
	return 1
}

func (s *Store) EquipSeaSeal(playerID uint64, sealID uint32) (Profile, string, error) {
	if playerID == 0 {
		return Profile{}, "", errors.New("invalid player_id")
	}
	if sealID < 1 || sealID > 4 {
		return Profile{}, "", errors.New("无效海印编号（仅支持 1..4 免费切换）")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		p = s.newDefaultProfileLocked(playerID, "", 0)
	}
	ensureRotationProfileLocked(p)
	p.EquippedSeaSeal = sealID
	s.persistLocked()
	spec := SeaSealCatalog[sealID-1]
	return cloneProfile(p), "已免费切换海印：「" + spec.Title + "」（" + spec.Tag + "）", nil
}
