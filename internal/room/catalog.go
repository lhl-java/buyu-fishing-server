package room

import (
	fishingpb "buyu_fishing/pb"
)

type SeaConfig struct {
	Zone       fishingpb.FishingSeaZone
	Name       string
	MinBet     uint32
	MaxBet     uint32
	DefaultBet uint32
	MinSpecies uint32
	MaxSpecies uint32
	BossIndex  uint32
}

type FishSpecies struct {
	Index      uint32
	ActorID    string
	Multiplier uint32
	IsBoss     bool
	MaxHP      uint32
	BaseRate   float64 // Server-authoritative base capture probability before RTP tuning
}

var SeaConfigs = map[fishingpb.FishingSeaZone]SeaConfig{
	fishingpb.FishingSeaZone_SEA_SHALLOW: {
		Zone: fishingpb.FishingSeaZone_SEA_SHALLOW, Name: "青澜浅海",
		MinBet: 1, MaxBet: 20, DefaultBet: 1, MinSpecies: 1, MaxSpecies: 18, BossIndex: 34,
	},
	fishingpb.FishingSeaZone_SEA_CORAL: {
		Zone: fishingpb.FishingSeaZone_SEA_CORAL, Name: "灵珊瑚礁",
		MinBet: 10, MaxBet: 100, DefaultBet: 10, MinSpecies: 6, MaxSpecies: 26, BossIndex: 34,
	},
	fishingpb.FishingSeaZone_SEA_DEEP: {
		Zone: fishingpb.FishingSeaZone_SEA_DEEP, Name: "玄渊深海",
		MinBet: 50, MaxBet: 500, DefaultBet: 50, MinSpecies: 12, MaxSpecies: 33, BossIndex: 36,
	},
	fishingpb.FishingSeaZone_SEA_PALACE: {
		Zone: fishingpb.FishingSeaZone_SEA_PALACE, Name: "东海龙宫",
		MinBet: 100, MaxBet: 1000, DefaultBet: 100, MinSpecies: 18, MaxSpecies: 33, BossIndex: 35,
	},
}

// All 36 species aligned 1:1 with buyu-image art-database.json actor IDs.
var FishCatalog = []FishSpecies{
	{1, "01-qingqi", 2, false, 1, 0.48},
	{2, "02-jinwei", 2, false, 1, 0.46},
	{3, "03-chiyu", 3, false, 1, 0.36},
	{4, "04-shenxian", 3, false, 1, 0.34},
	{5, "05-hetun", 4, false, 1, 0.28},
	{6, "06-lanque", 4, false, 1, 0.26},
	{7, "07-yinsha", 5, false, 1, 0.22},
	{8, "08-huzhao", 5, false, 1, 0.22},
	{9, "09-caidie", 6, false, 1, 0.19},
	{10, "10-xiaochou", 6, false, 1, 0.18},
	{11, "11-baideng", 8, false, 1, 0.14},
	{12, "12-jianyu", 8, false, 1, 0.14},
	{13, "13-yunwengui", 10, false, 1, 0.11},
	{14, "14-jinchan", 10, false, 1, 0.11},
	{15, "15-denglong", 12, false, 1, 0.095},
	{16, "16-feiyu", 12, false, 1, 0.095},
	{17, "17-shiziyu", 15, false, 1, 0.078},
	{18, "18-mojing", 15, false, 1, 0.076},
	{19, "19-lingjinli", 20, false, 1, 0.060},
	{20, "20-feicuixia", 20, false, 1, 0.058},
	{21, "21-qicaihe", 25, false, 1, 0.048},
	{22, "22-bixie", 25, false, 1, 0.046},
	{23, "23-fenghuangyu", 30, false, 1, 0.038},
	{24, "24-jinyinyu", 30, false, 1, 0.038},
	{25, "25-bawangxie", 35, false, 1, 0.033},
	{26, "26-zidianman", 40, false, 1, 0.029},
	{27, "27-bingjingsha", 45, false, 1, 0.026},
	{28, "28-chiyanjiao", 50, false, 1, 0.023},
	{29, "29-yulingyao", 55, false, 1, 0.021},
	{30, "30-jinjiaoyu", 60, false, 1, 0.019},
	{31, "31-baozhuwu", 70, false, 1, 0.017},
	{32, "32-honglian", 80, false, 1, 0.015},
	{33, "33-xuanwu", 100, false, 1, 0.012},
	// 3 Co-op Bosses with shared HP pool
	{34, "34-jinlongli", 150, true, 1200, 0.0},
	{35, "35-longwang", 300, true, 3000, 0.0},
	{36, "36-xuanjing", 250, true, 2200, 0.0},
}

func SpeciesByIndex(idx uint32) FishSpecies {
	if idx >= 1 && int(idx) <= len(FishCatalog) {
		return FishCatalog[idx-1]
	}
	return FishCatalog[0]
}

func SkillCost(skill fishingpb.FishingSkillType) int64 {
	switch skill {
	case fishingpb.FishingSkillType_SKILL_ICE:
		return 20
	case fishingpb.FishingSkillType_SKILL_THUNDER:
		return 50
	case fishingpb.FishingSkillType_SKILL_GATHER:
		return 30
	case fishingpb.FishingSkillType_SKILL_TRACK:
		return 10
	case fishingpb.FishingSkillType_SKILL_GUARD:
		return 25
	case fishingpb.FishingSkillType_SKILL_SURGE:
		return 40
	default:
		return 0
	}
}
