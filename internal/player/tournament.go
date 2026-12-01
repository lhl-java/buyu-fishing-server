package player

import (
	"errors"
	"fmt"
)

// TournamentCupSpec defines a fair, anytime-entry multi-round elimination tournament.
// Every competitor enters with identical free tournament chips (zero Pay-to-Win).
type TournamentCupSpec struct {
	ID                 string   `json:"id"`
	Title              string   `json:"title"`
	Subtitle           string   `json:"subtitle"`
	Description        string   `json:"description"`
	EntryFeeCoins      int64    `json:"entry_fee_coins"`
	FairChipsPerRound  int64    `json:"fair_chips_per_round"`
	TotalRounds        uint32   `json:"total_rounds"`
	RoundDurationsSec  []uint32 `json:"round_durations_sec"`
	RoundSeaZones      []uint32 `json:"round_sea_zones"`
	ChampionCoins      int64    `json:"champion_coins"`
	ChampionShards     uint32   `json:"champion_shards"`
	ChampionShells     uint32   `json:"champion_shells"`
	ChampionTierPoints uint32   `json:"champion_tier_points"`
	IconID             string   `json:"icon_id"`
	ChampionCosmeticID string   `json:"champion_cosmetic_id,omitempty"`
}

// TournamentTierSpec defines a permanent, never-resetting, never-demoting career tier.
type TournamentTierSpec struct {
	Tier             int    `json:"tier"`
	Name             string `json:"name"`
	RequiredPoints   uint32 `json:"required_points"`
	RewardCoins      int64  `json:"reward_coins"`
	RewardShards     uint32 `json:"reward_shards"`
	RewardCosmeticID string `json:"reward_cosmetic_id,omitempty"`
}

type TournamentCatalogPayload struct {
	FairRuleSummary string               `json:"fair_rule_summary"`
	Cups            []TournamentCupSpec  `json:"cups"`
	Tiers           []TournamentTierSpec `json:"tiers"`
}

var TournamentCupCatalog = []TournamentCupSpec{
	{
		ID:                 "cup_rookie_spring",
		Title:              "青澜新秀晋级杯",
		Subtitle:           "免费报名 · 3 轮快速晋级 · 随时秒开",
		Description:        "第1轮青澜浅海(4进2) → 第2轮灵珊瑚礁(4进2) → 第3轮东海龙宫巅峰决赛；全员统一 10,000 免费赛场筹码公平竞技！",
		EntryFeeCoins:      0,
		FairChipsPerRound:  10000,
		TotalRounds:        3,
		RoundDurationsSec:  []uint32{45, 45, 60},
		RoundSeaZones:      []uint32{1, 2, 4},
		ChampionCoins:      8000,
		ChampionShards:     20,
		ChampionShells:     15,
		ChampionTierPoints: 120,
		IconID:             "icons/tournament-v1/tournament-cup-emblem",
	},
	{
		ID:                 "cup_fortune_grand",
		Title:              "新春招财大奖赛",
		Subtitle:           "报名 500 灵币 · 首次夺冠赠「灵海渔圣」称号",
		Description:        "第1轮灵珊瑚礁(4进2) → 第2轮玄渊深海(4进2) → 第3轮东海龙宫 Boss 决赛；零数值碾压，晋级即享高额招财奖池！",
		EntryFeeCoins:      500,
		FairChipsPerRound:  10000,
		TotalRounds:        3,
		RoundDurationsSec:  []uint32{45, 45, 60},
		RoundSeaZones:      []uint32{2, 3, 4},
		ChampionCoins:      20000,
		ChampionShards:     45,
		ChampionShells:     35,
		ChampionTierPoints: 250,
		IconID:             "icons/tournament-v1/tournament-cup-emblem",
		ChampionCosmeticID: "cos_title_fishing_sage",
	},
	{
		ID:                 "cup_dragon_master",
		Title:              "东海龙王大师杯",
		Subtitle:           "报名 1,500 灵币 · 高额段位积分与龙宫大奖",
		Description:        "高手云集 3 轮淘汰赛（玄渊深海 → 东海龙宫 → 龙王巅峰决战），绝不扣主灵币筹码，每轮止步均有保底丰厚返奖！",
		EntryFeeCoins:      1500,
		FairChipsPerRound:  12000,
		TotalRounds:        3,
		RoundDurationsSec:  []uint32{45, 45, 60},
		RoundSeaZones:      []uint32{3, 4, 4},
		ChampionCoins:      50000,
		ChampionShards:     80,
		ChampionShells:     60,
		ChampionTierPoints: 400,
		IconID:             "icons/tournament-v1/tournament-cup-emblem",
		ChampionCosmeticID: "cos_title_fishing_sage",
	},
}

var TournamentTierTable = []TournamentTierSpec{
	{Tier: 0, Name: "灵海新秀", RequiredPoints: 0, RewardCoins: 0, RewardShards: 0},
	{Tier: 1, Name: "碧波钓客", RequiredPoints: 150, RewardCoins: 3000, RewardShards: 10},
	{Tier: 2, Name: "蓬莱捕手", RequiredPoints: 400, RewardCoins: 6000, RewardShards: 20},
	{Tier: 3, Name: "四海宗师", RequiredPoints: 800, RewardCoins: 12000, RewardShards: 35},
	{Tier: 4, Name: "龙宫魁首", RequiredPoints: 1500, RewardCoins: 25000, RewardShards: 60},
	{Tier: 5, Name: "灵海渔圣", RequiredPoints: 2600, RewardCoins: 50000, RewardShards: 100, RewardCosmeticID: "cos_title_fishing_sage"},
}

func BuildTournamentCatalog() TournamentCatalogPayload {
	return TournamentCatalogPayload{
		FairRuleSummary: "100% 公平竞技：全员统一免费赛场筹码、零数值碾压、随时报名秒开；3 轮淘汰晋级（海选 4 进 2 → 半决赛 4 进 2 → 巅峰决赛），仙渔段位永不清零、永不掉段！",
		Cups:            TournamentCupCatalog,
		Tiers:           TournamentTierTable,
	}
}

func FindTournamentCup(cupID string) *TournamentCupSpec {
	for i := range TournamentCupCatalog {
		if TournamentCupCatalog[i].ID == cupID {
			return &TournamentCupCatalog[i]
		}
	}
	return nil
}

func ComputeTournamentTier(points uint32) TournamentTierSpec {
	best := TournamentTierTable[0]
	for _, t := range TournamentTierTable {
		if points >= t.RequiredPoints {
			best = t
		}
	}
	return best
}

func ensureTournamentProfileLocked(p *Profile) {
	spec := ComputeTournamentTier(p.TournamentPoints)
	p.TournamentTier = spec.Tier
	p.TournamentTierName = spec.Name
}

// DeductTournamentEntry validates and charges the entry fee (0 for Rookie Cup) before creating a fair bracket.
func (s *Store) DeductTournamentEntry(playerID uint64, cupID string) (*TournamentCupSpec, Profile, error) {
	cup := FindTournamentCup(cupID)
	if cup == nil {
		return nil, Profile{}, errors.New("赛事场次不存在")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		p = s.newDefaultProfileLocked(playerID, "", 0)
	}
	ensureMonetizationFieldsLocked(p)
	ensureTournamentProfileLocked(p)
	if cup.EntryFeeCoins > 0 {
		if p.Coins < cup.EntryFeeCoins {
			return nil, cloneProfile(p), fmt.Errorf("报名「%s」需要 %d 灵币（当前 %d），可先参加免费的「青澜新秀晋级杯」", cup.Title, cup.EntryFeeCoins, p.Coins)
		}
		p.Coins -= cup.EntryFeeCoins
	}
	p.TournamentPlayed++
	s.persistLocked()
	return cup, cloneProfile(p), nil
}

// RecordTournamentResult credits fair tournament rewards, updates permanent non-demoting
// career tier (sending promotion mail on rank-up), and delivers a tournament result mail.
func (s *Store) RecordTournamentResult(
	playerID uint64,
	cup *TournamentCupSpec,
	roundReached uint32,
	finalRank uint32,
	rewardCoins int64,
	rewardShards uint32,
	rewardShells uint32,
	tierPoints uint32,
	isChampion bool,
) (Profile, bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, false, ""
	}
	ensureMonetizationFieldsLocked(p)
	oldTier := p.TournamentTier

	p.Coins += rewardCoins
	if rewardShards > 0 {
		p.Shards += rewardShards
		p.Bag["jade-shard"] += rewardShards
	}
	if rewardShells > 0 {
		p.Shells += rewardShells
		p.Bag["shell"] += rewardShells
	}
	// Organic never-expiring Travel Pass XP from tournament matches
	p.TravelPassXP += 40 + roundReached*20
	if isChampion {
		p.TournamentWins++
		p.TravelPassXP += 60
		if cup != nil && cup.ChampionCosmeticID != "" {
			grantCosmeticLocked(p, cup.ChampionCosmeticID)
		}
	}
	if roundReached > p.BestTournamentRound {
		p.BestTournamentRound = roundReached
	}
	p.TournamentPoints += tierPoints

	newSpec := ComputeTournamentTier(p.TournamentPoints)
	promoted := newSpec.Tier > oldTier
	promotedName := ""
	if promoted {
		for tier := oldTier + 1; tier <= newSpec.Tier; tier++ {
			ts := TournamentTierTable[tier]
			p.Coins += ts.RewardCoins
			if ts.RewardShards > 0 {
				p.Shards += ts.RewardShards
				p.Bag["jade-shard"] += ts.RewardShards
			}
			if ts.RewardCosmeticID != "" {
				grantCosmeticLocked(p, ts.RewardCosmeticID)
			}
			p.Mails = append([]MailItem{{
				MailID:       s.nextMailID.Add(1),
				Title:        fmt.Sprintf("恭喜晋升仙渔段位【%s】！", ts.Name),
				Body:         fmt.Sprintf("道友在公平晋级赛中表现卓越，永久晋升至【%s】（永不掉段、永不清零）！特赠升段贺礼，请查收！", ts.Name),
				RewardCoins:  ts.RewardCoins,
				RewardShards: ts.RewardShards,
				Claimed:      true, // Already credited directly; mail serves as celebration receipt
			}}, p.Mails...)
		}
		promotedName = newSpec.Name
	}
	p.TournamentTier = newSpec.Tier
	p.TournamentTierName = newSpec.Name

	cupTitle := "公平晋级赛"
	if cup != nil {
		cupTitle = cup.Title
	}
	resultTitle := fmt.Sprintf("【%s】第 %d 名战报", cupTitle, finalRank)
	if isChampion {
		resultTitle = fmt.Sprintf("★ 夺冠贺报 · 【%s】总冠军！", cupTitle)
	}
	p.Mails = append([]MailItem{{
		MailID:       s.nextMailID.Add(1),
		Title:        resultTitle,
		Body:         fmt.Sprintf("本场打至第 %d 轮并斩获第 %d 名，奖励（+%d 灵币、+%d 碎片、+%d 灵贝、+%d 段位分）已直接入账！", roundReached, finalRank, rewardCoins, rewardShards, rewardShells, tierPoints),
		RewardCoins:  rewardCoins,
		RewardShards: rewardShards,
		RewardShells: rewardShells,
		Claimed:      true,
	}}, p.Mails...)

	s.persistLocked()
	return cloneProfile(p), promoted, promotedName
}
