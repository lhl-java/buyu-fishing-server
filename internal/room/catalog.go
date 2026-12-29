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
// BaseRate values calibrated via 10,000-session Monte Carlo simulation (docs/MONTE_CARLO_BALANCE_REPORT.md):
// unbuffed BaseRate*Multiplier sits on a smooth 0.85 -> 0.80 curve so Fever/Bonds/Power feel genuinely impactful
// beneath the TargetRTP=0.95 ceiling instead of hitting capCaptureProb on 100% of shots.
var FishCatalog = []FishSpecies{
	{1, "01-qingqi", "青鳍鱼", 2, false, 1, 0.425},
	{2, "02-jinwei", "金尾鱼", 2, false, 1, 0.420},
	{3, "03-chiyu", "赤羽鱼", 3, false, 1, 0.280},
	{4, "04-shenxian", "神仙鱼", 3, false, 1, 0.278},
	{5, "05-hetun", "河豚", 4, false, 1, 0.210},
	{6, "06-haima", "海马", 4, false, 1, 0.208},
	{7, "07-zihai", "紫海鱼", 5, false, 1, 0.168},
	{8, "08-lanbian", "蓝鳊", 5, false, 1, 0.166},
	{9, "09-caidie", "彩蝶鱼", 6, false, 1, 0.139},
	{10, "10-qingya", "青牙鱼", 6, false, 1, 0.138},
	{11, "11-yinlin", "银鳞鱼", 8, false, 1, 0.104},
	{12, "12-yuewei", "月尾鱼", 8, false, 1, 0.103},
	{13, "13-yunwengui", "云纹龟", 10, false, 1, 0.083},
	{14, "14-huanyue", "幻月水母", 10, false, 1, 0.082},
	{15, "15-lanray", "蓝鳐", 12, false, 1, 0.069},
	{16, "16-shiziyu", "狮子鱼", 12, false, 1, 0.068},
	{17, "17-shanhuyu", "珊瑚鱼", 15, false, 1, 0.055},
	{18, "18-qinglong", "青龙鱼", 15, false, 1, 0.054},
	{19, "19-lingjinli", "灵锦鲤", 20, false, 1, 0.041},
	{20, "20-yuban", "玉斑鱼", 20, false, 1, 0.0405},
	{21, "21-haiqiu", "海鳅", 25, false, 1, 0.0325},
	{22, "22-bailian", "白莲鱼", 25, false, 1, 0.032},
	{23, "23-liuguang", "流光鱼", 30, false, 1, 0.027},
	{24, "24-jindun", "金盾鱼", 30, false, 1, 0.0268},
	{25, "25-yexing", "夜星鱼", 35, false, 1, 0.023},
	{26, "26-moyu", "墨玉章鱼", 40, false, 1, 0.0202},
	{27, "27-yingguang", "荧光乌贼", 45, false, 1, 0.018},
	{28, "28-shenhai", "深海鮟鱇", 50, false, 1, 0.0162},
	{29, "29-hailong", "海龙", 55, false, 1, 0.0147},
	{30, "30-jinjia", "金甲蟹", 60, false, 1, 0.0135},
	{31, "31-bingjing", "冰晶鲨", 70, false, 1, 0.0115},
	{32, "32-honglian", "红莲鳐", 80, false, 1, 0.0101},
	{33, "33-xuanwu", "玄武灵龟", 100, false, 1, 0.0081},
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
