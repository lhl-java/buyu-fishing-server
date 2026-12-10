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
	Name       string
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

// All 36 species aligned 1:1 with buyu-image art-database.json actor IDs and canonical Chinese names.
var FishCatalog = []FishSpecies{
	{1, "01-qingqi", "青鳍鱼", 2, false, 1, 0.48},
	{2, "02-jinwei", "金尾鱼", 2, false, 1, 0.46},
	{3, "03-chiyu", "赤羽鱼", 3, false, 1, 0.36},
	{4, "04-shenxian", "神仙鱼", 3, false, 1, 0.34},
	{5, "05-hetun", "河豚", 4, false, 1, 0.28},
	{6, "06-haima", "海马", 4, false, 1, 0.26},
	{7, "07-zihai", "紫海鱼", 5, false, 1, 0.22},
	{8, "08-lanbian", "蓝鳊", 5, false, 1, 0.22},
	{9, "09-caidie", "彩蝶鱼", 6, false, 1, 0.19},
	{10, "10-qingya", "青牙鱼", 6, false, 1, 0.18},
	{11, "11-yinlin", "银鳞鱼", 8, false, 1, 0.14},
	{12, "12-yuewei", "月尾鱼", 8, false, 1, 0.14},
	{13, "13-yunwengui", "云纹龟", 10, false, 1, 0.11},
	{14, "14-huanyue", "幻月水母", 10, false, 1, 0.11},
	{15, "15-lanray", "蓝鳐", 12, false, 1, 0.095},
	{16, "16-shiziyu", "狮子鱼", 12, false, 1, 0.095},
	{17, "17-shanhuyu", "珊瑚鱼", 15, false, 1, 0.078},
	{18, "18-qinglong", "青龙鱼", 15, false, 1, 0.076},
	{19, "19-lingjinli", "灵锦鲤", 20, false, 1, 0.060},
	{20, "20-yuban", "玉斑鱼", 20, false, 1, 0.058},
	{21, "21-haiqiu", "海鳅", 25, false, 1, 0.048},
	{22, "22-bailian", "白莲鱼", 25, false, 1, 0.046},
	{23, "23-liuguang", "流光鱼", 30, false, 1, 0.038},
	{24, "24-jindun", "金盾鱼", 30, false, 1, 0.038},
	{25, "25-yexing", "夜星鱼", 35, false, 1, 0.033},
	{26, "26-moyu", "墨玉章鱼", 40, false, 1, 0.029},
	{27, "27-yingguang", "荧光乌贼", 45, false, 1, 0.026},
	{28, "28-shenhai", "深海鮟鱇", 50, false, 1, 0.023},
	{29, "29-hailong", "海龙", 55, false, 1, 0.021},
	{30, "30-jinjia", "金甲蟹", 60, false, 1, 0.019},
	{31, "31-bingjing", "冰晶鲨", 70, false, 1, 0.017},
	{32, "32-honglian", "红莲鳐", 80, false, 1, 0.015},
	{33, "33-xuanwu", "玄武灵龟", 100, false, 1, 0.012},
	// 3 Co-op Bosses with shared HP pool
	{34, "34-jinlongli", "金龙锦鲤", 150, true, 1200, 0.0},
	{35, "35-longwang", "龙王海龙", 300, true, 3000, 0.0},
	{36, "36-xuanjing", "玄海巨鲸", 250, true, 2200, 0.0},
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

// SkillCostForBet scales active skill coin costs proportionally with cannonBet
// so high-bet rooms cannot arbitrage flat fees against bet-scaled rewards.
func SkillCostForBet(skill fishingpb.FishingSkillType, cannonBet uint32) int64 {
	base := SkillCost(skill)
	if base <= 0 {
		return 0
	}
	if cannonBet <= 1 || skill == fishingpb.FishingSkillType_SKILL_TRACK {
		return base
	}
	return base * int64(cannonBet)
}
