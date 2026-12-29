package room

import (
	"math"
	"sort"
	"time"

	fishingpb "buyu_fishing/pb"
)

const (
	BotPlayerIDBase = uint64(900000000)
	MaxBotsPerRoom  = 2
	BotTickInterval = 150 * time.Millisecond
	// Canonical stage bullet velocity matching Unity client BuyuOnlineGameController (1080 units/s = 1.08 units/ms).
	BotBulletSpeedPerMs = 1.08
)

// Exact canonical 1920x1080 turret origins matching BuyuOnlineGameController seatAnchors + BuyuCannonRig pivot.
var botSeatStageCoords = [MaxSeatsPerRoom][2]float64{
	{-585.6, -441.0}, // Seat 0: bottom-left
	{585.6, -441.0},  // Seat 1: bottom-right
	{-547.2, 311.4},  // Seat 2: top-left
	{547.2, 311.4},   // Seat 3: top-right
}

type botArchetype uint8

const (
	botStyleBossHunter      botArchetype = iota // 莽夫斩王型：偏爱大鱼/Boss、高炮倍、粘性强
	botStyleSwarmFarmer                         // 稳健刷分型：偏爱近处小中鱼/功能鱼、控炮省币
	botStyleTacticalSupport                     // 战术配合型：爱跟真人打合击、积极开护持与冰封
)

type botPhase uint8

const (
	botPhaseIdle botPhase = iota
	botPhaseBurst
	botPhaseFrenzy
	botPhaseAdjust
	botPhaseRecoverCoins
)

type botPersona struct {
	name           string
	nicknames      []string
	portraitIndex  uint32
	cannonID       uint32
	archetype      botArchetype
	preferredSeals []uint32
}

var classicalBotPersonas = []botPersona{
	// 三国
	{
		name: "青龙关二爷", portraitIndex: HeroPortraitGuanYu, cannonID: 3, archetype: botStyleBossHunter,
		nicknames:      []string{"青龙夜钓", "云长不空军", "赤壁钓叟", "青龙关二爷"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_BREAK_ARMOR), uint32(fishingpb.SeaSealId_SEA_SEAL_FORTUNE_REFUND)},
	},
	{
		name: "卧龙先生", portraitIndex: HeroPortraitZhugeLiang, cannonID: 4, archetype: botStyleTacticalSupport,
		nicknames:      []string{"卧龙听涛", "羽扇垂纶", "隆中散渔", "卧龙先生"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE), uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO)},
	},
	{
		name: "常山赵子龙", portraitIndex: HeroPortraitZhaoYun, cannonID: 5, archetype: botStyleBossHunter,
		nicknames:      []string{"常山银枪手", "白马戏浪", "子龙追鱼", "常山赵子龙"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_BREAK_ARMOR), uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE)},
	},
	// 水浒
	{
		name: "禅杖鲁大师", portraitIndex: HeroPortraitLuZhishen, cannonID: 2, archetype: botStyleTacticalSupport,
		nicknames:      []string{"五台山老鲁", "倒拔垂柳", "禅杖震波", "禅杖鲁大师"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE), uint32(fishingpb.SeaSealId_SEA_SEAL_BREAK_ARMOR)},
	},
	{
		name: "豹子头林冲", portraitIndex: HeroPortraitLinChong, cannonID: 4, archetype: botStyleSwarmFarmer,
		nicknames:      []string{"风雪夜归渔", "沧州钓客", "豹头甩竿", "豹子头林冲"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO), uint32(fishingpb.SeaSealId_SEA_SEAL_FORTUNE_REFUND)},
	},
	{
		name: "打虎武二郎", portraitIndex: HeroPortraitWuSong, cannonID: 3, archetype: botStyleBossHunter,
		nicknames:      []string{"景阳打虎客", "醉卧碧波", "武二不空手", "打虎武二郎"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_BREAK_ARMOR), uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE)},
	},
	// 西游
	{
		name: "花果山大圣", portraitIndex: HeroPortraitSunWukong, cannonID: 6, archetype: botStyleSwarmFarmer,
		nicknames:      []string{"水帘洞摸鱼", "齐天捞鱼王", "筋斗翻浪", "花果山大圣"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO), uint32(fishingpb.SeaSealId_SEA_SEAL_FORTUNE_REFUND)},
	},
	{
		name: "天蓬招财君", portraitIndex: HeroPortraitZhuBajie, cannonID: 2, archetype: botStyleSwarmFarmer,
		nicknames:      []string{"高老庄招财", "福禄摸鱼君", "元宝老猪", "天蓬招财君"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_FORTUNE_REFUND), uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO)},
	},
	{
		name: "风火小哪吒", portraitIndex: HeroPortraitNeZha, cannonID: 5, archetype: botStyleTacticalSupport,
		nicknames:      []string{"陈塘闹海童", "风火踏浪", "乾坤小渔仙", "风火小哪吒"},
		preferredSeals: []uint32{uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO), uint32(fishingpb.SeaSealId_SEA_SEAL_BREAK_ARMOR)},
	},
}

type botBrainState struct {
	archetype               botArchetype
	phase                   botPhase
	phaseUntilMs            uint64
	nextActionMs            uint64
	lastTickMs              uint64
	shotsLeftInBurst        int
	targetFishID            uint64
	targetMissStreak        int
	maxMissBeforeSwitch     int
	betAdjustCooldownMs     uint64
	skillCooldownMs         uint64
	emoteCooldownMs         uint64
	pendingGuardAtMs        uint64
	pendingSkill            fishingpb.FishingSkillType
	pendingSkillAtMs        uint64
	pendingSwordFireAtMs    uint64
	activeSwordID           uint64
	swordBurstAtMs          uint64
	commandFocusBossUntilMs uint64
	cloneVoted              bool
	cloneVoteAtMs           uint64
	lastSyncedCoins         int64

	// Per-instance personality variation so sibling bots never feel cloned.
	cadenceScale  float64
	jitterDeg     float64
	guardProb     float64
	skillEager    float64
	chattiness    float64
	turnDegPerSec float64
	missShotProb  float64
}

type pendingBotHit struct {
	seatIndex uint32
	playerID  uint64
	bulletID  uint64
	fishID    uint64
	bet       uint32
	powerPct  uint32
	fever     bool
	hitAtMs   uint64
}

type pendingBotEmote struct {
	seatIndex uint32
	playerID  uint64
	emoteID   string
	sendAtMs  uint64
}

type botTickOutput struct {
	seatUpdates      []*fishingpb.FishingSeatUpdate
	bondUpdate       *fishingpb.FishingFactionBondUpdate
	skills           []*fishingpb.FishingSkillBroadcast
	extraSpawns      []*fishingpb.FishSpawnBatch
	fires            []*fishingpb.FishingFireBroadcast
	swordFires       []*fishingpb.FishingFireSwordBroadcast
	captures         []*fishingpb.FishingCaptureBroadcast
	swordReadies     []*fishingpb.FishingSwordReadyNotify
	swordBursts      []*fishingpb.FishingSwordBurstBroadcast
	emotes           []*fishingpb.FishingEmoteBroadcast
	raceUpdate       *fishingpb.FishingRaceBroadcast
	tournamentUpdate *fishingpb.FishingTournamentBroadcast
	rotationUpdate   *fishingpb.FishingRotationBroadcast
}

func (r *Room) newBotBrainLocked(p botPersona, nowMs uint64) *botBrainState {
	scale := 0.88 + r.rng.Float64()*0.24 // 0.88 .. 1.12
	b := &botBrainState{
		archetype:           p.archetype,
		phase:               botPhaseIdle,
		phaseUntilMs:        nowMs + uint64(350+r.rng.Intn(750)),
		nextActionMs:        nowMs + uint64(350+r.rng.Intn(750)),
		lastTickMs:          nowMs,
		maxMissBeforeSwitch: 4 + r.rng.Intn(4),
		betAdjustCooldownMs: nowMs + uint64(3500+r.rng.Intn(4000)),
		skillCooldownMs:     nowMs + uint64(8000+r.rng.Intn(10000)),
		emoteCooldownMs:     nowMs + uint64(3000+r.rng.Intn(4000)),
		cadenceScale:        scale,
		chattiness:          0.75 + r.rng.Float64()*0.55,
	}
	if r.workshopTemplate != nil {
		switch r.workshopTemplate.BotPersonality {
		case "aggressive_boss":
			b.archetype = botStyleBossHunter
		case "tactical_coop":
			b.archetype = botStyleTacticalSupport
		case "trickster_feint":
			b.archetype = botStyleTacticalSupport
			b.cadenceScale *= 0.86
		}
	}
	switch p.archetype {
	case botStyleBossHunter:
		b.jitterDeg = 3.2 + r.rng.Float64()*1.8
		b.guardProb = 0.66 + r.rng.Float64()*0.10
		b.skillEager = 0.16 + r.rng.Float64()*0.10
		b.turnDegPerSec = 310 + r.rng.Float64()*80
		b.missShotProb = 0.10 + r.rng.Float64()*0.05
		b.maxMissBeforeSwitch = 6 + r.rng.Intn(4)
	case botStyleTacticalSupport:
		b.jitterDeg = 3.6 + r.rng.Float64()*1.8
		b.guardProb = 0.80 + r.rng.Float64()*0.10
		b.skillEager = 0.34 + r.rng.Float64()*0.14
		b.turnDegPerSec = 340 + r.rng.Float64()*90
		b.missShotProb = 0.11 + r.rng.Float64()*0.05
		b.maxMissBeforeSwitch = 4 + r.rng.Intn(3)
	default: // botStyleSwarmFarmer
		b.jitterDeg = 4.2 + r.rng.Float64()*2.2
		b.guardProb = 0.70 + r.rng.Float64()*0.10
		b.skillEager = 0.22 + r.rng.Float64()*0.10
		b.turnDegPerSec = 350 + r.rng.Float64()*95
		b.missShotProb = 0.13 + r.rng.Float64()*0.05
		b.maxMissBeforeSwitch = 4 + r.rng.Intn(3)
	}
	if r.rotation != nil && r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY && r.rotation.cloneVoting {
		b.cloneVoteAtMs = nowMs + uint64(1800+r.rng.Intn(3600))
	}
	return b
}

func (r *Room) pickBotNicknameLocked(p botPersona, usedNames map[string]bool) string {
	if len(p.nicknames) > 0 {
		start := r.rng.Intn(len(p.nicknames))
		for k := 0; k < len(p.nicknames); k++ {
			cand := p.nicknames[(start+k)%len(p.nicknames)]
			if !usedNames[cand] {
				return cand
			}
		}
	}
	return p.name
}

func (r *Room) initBotSeatLocked(seatIdx uint32, persona botPersona, cannonLevel, powerPct uint32, startCoins int64, nowMs uint64, fairTournament bool) {
	usedNames := make(map[string]bool, MaxSeatsPerRoom)
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied {
			usedNames[r.seats[i].displayName] = true
		}
	}
	name := r.pickBotNicknameLocked(persona, usedNames)
	r.nextBotSeq++
	botID := BotPlayerIDBase + r.id*100 + r.nextBotSeq
	cannonID := persona.cannonID
	if r.rotation != nil && r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY && !r.rotation.cloneVoting && r.rotation.cloneCannonID >= 1 {
		cannonID = r.rotation.cloneCannonID
	}
	r.reserveSeatLocked(seatIdx, botID, name, persona.portraitIndex, cannonID, cannonLevel, powerPct, startCoins)
	sr := &r.seats[seatIdx]
	sr.isBot = true
	sr.online = true
	if !fairTournament && len(persona.preferredSeals) > 0 {
		sr.equippedSeaSeal = persona.preferredSeals[r.rng.Intn(len(persona.preferredSeals))]
	}
	// Light zero-stat visual cosmetics so bots look like diverse real players (never overwrite shared room theme).
	if r.rng.Intn(100) < 35 {
		sr.avatarFrameID = "cos_frame_fortune_gold"
	}
	switch r.rng.Intn(10) {
	case 0:
		sr.titleBadge = "八方来财"
	case 1:
		sr.titleBadge = "百鱼通"
	case 2:
		if fairTournament {
			sr.titleBadge = "灵海渔圣"
		}
	}
	sr.bot = r.newBotBrainLocked(persona, nowMs)
	sr.bot.lastSyncedCoins = sr.coins
}

func (r *Room) clearBotSeatLocked(seatIdx uint32) {
	if seatIdx >= MaxSeatsPerRoom {
		return
	}
	pid := r.seats[seatIdx].playerID
	r.seats[seatIdx] = seatRecord{}
	if len(r.botHits) > 0 {
		kept := r.botHits[:0]
		for _, h := range r.botHits {
			if h.seatIndex != seatIdx && h.playerID != pid {
				kept = append(kept, h)
			}
		}
		r.botHits = kept
	}
	if len(r.botPendingEmotes) > 0 {
		kept := r.botPendingEmotes[:0]
		for _, em := range r.botPendingEmotes {
			if em.seatIndex != seatIdx && em.playerID != pid {
				kept = append(kept, em)
			}
		}
		r.botPendingEmotes = kept
	}
}

func (r *Room) countSeatsLocked() (humans int, bots int) {
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if !r.seats[i].occupied {
			continue
		}
		if r.seats[i].isBot {
			bots++
		} else if r.seats[i].online {
			humans++
		}
	}
	return humans, bots
}

// evictOneBotLocked frees a bot seat immediately when a real human joins a full table.
// Prefers evicting an idle bot first so active shots don't abruptly cut off.
func (r *Room) evictOneBotLocked(nowMs uint64) (uint32, bool, *fishingpb.FishingSeatUpdate, *fishingpb.FishingFactionBondUpdate) {
	pick := -1
	for i := int(MaxSeatsPerRoom - 1); i >= 0; i-- {
		if r.seats[i].occupied && r.seats[i].isBot {
			if pick == -1 {
				pick = i
			}
			if r.seats[i].bot != nil && r.seats[i].bot.phase == botPhaseIdle {
				pick = i
				break
			}
		}
	}
	if pick >= 0 {
		idx := uint32(pick)
		r.clearBotSeatLocked(idx)
		bondUpd := r.recomputeBondLocked(nowMs)
		seatUpd := &fishingpb.FishingSeatUpdate{
			RoomId:       r.id,
			SeatIndex:    idx,
			Occupied:     false,
			ServerTimeMs: nowMs,
		}
		return idx, true, seatUpd, bondUpd
	}
	return 0, false, nil, nil
}

// reconcileBotsLocked maintains lively AI table companions when only 1 human is playing,
// immediately yields seats when a 2nd human joins, and clears all bots when the room is empty.
// When immediate == false (live botLoop), bots trickle into solo rooms staggered by 1.2s..4.5s
// so arrivals feel like real matchmaking players rather than simultaneous spawns.
func (r *Room) reconcileBotsLocked(nowMs uint64, immediate bool) ([]*fishingpb.FishingSeatUpdate, *fishingpb.FishingFactionBondUpdate) {
	// Fair tournaments manage their own 4-seat bracket across rounds; private friend rooms with bots disabled keep seats empty for friends.
	if r.tournament != nil || !r.allowBots {
		return nil, nil
	}
	humans, bots := r.countSeatsLocked()
	var seatUpdates []*fishingpb.FishingSeatUpdate
	changed := false

	// If no online human OR >= 2 online humans, remove bots so real players have full control.
	if humans == 0 || humans >= 2 {
		r.botNextFillMs = 0
		if bots > 0 {
			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				if r.seats[i].occupied && r.seats[i].isBot {
					r.clearBotSeatLocked(i)
					seatUpdates = append(seatUpdates, &fishingpb.FishingSeatUpdate{
						RoomId:       r.id,
						SeatIndex:    i,
						Occupied:     false,
						ServerTimeMs: nowMs,
					})
					changed = true
				}
			}
		}
		if changed {
			return seatUpdates, r.recomputeBondLocked(nowMs)
		}
		return nil, nil
	}

	// Exactly 1 online human: populate up to MaxBotsPerRoom lively AI companions (first matching human's classical faction!).
	if bots < MaxBotsPerRoom {
		if !immediate {
			if r.botNextFillMs == 0 {
				r.botNextFillMs = nowMs + uint64(1200+r.rng.Intn(1400))
				return nil, nil
			}
			if nowMs < r.botNextFillMs {
				return nil, nil
			}
		}

		var humanFaction fishingpb.FactionBondType
		for i := 0; i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && !r.seats[i].isBot && r.seats[i].online {
				humanFaction = factionForPortrait(r.seats[i].portraitIndex)
				break
			}
		}
		usedPortraits := map[uint32]bool{}
		for i := 0; i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied {
				usedPortraits[r.seats[i].portraitIndex] = true
			}
		}

		spawnLimit := MaxBotsPerRoom - bots
		if !immediate {
			spawnLimit = 1 // Stagger live arrivals one seat at a time.
		}
		spawned := 0
		for i := uint32(0); i < MaxSeatsPerRoom && spawned < spawnLimit; i++ {
			if r.seats[i].occupied {
				continue
			}
			prefFaction := fishingpb.FactionBondType_FACTION_BOND_NONE
			if bots == 0 {
				prefFaction = humanFaction
			}
			persona := pickBotPersona(prefFaction, usedPortraits, r.rng.Intn(len(classicalBotPersonas)))
			usedPortraits[persona.portraitIndex] = true
			cLevel := uint32(1 + r.rng.Intn(4))
			cPower := cLevel * 5
			startCoins := DefaultStartCoins - 4500 + int64(r.rng.Intn(11000))
			r.initBotSeatLocked(i, persona, cLevel, cPower, startCoins, nowMs, false)
			bots++
			spawned++
			changed = true
			seatUpdates = append(seatUpdates, &fishingpb.FishingSeatUpdate{
				RoomId:       r.id,
				SeatIndex:    i,
				Occupied:     true,
				Seat:         r.seats[i].toProto(i),
				ServerTimeMs: nowMs,
			})
		}
		if !immediate {
			if bots < MaxBotsPerRoom {
				r.botNextFillMs = nowMs + uint64(2200+r.rng.Intn(2300))
			} else {
				r.botNextFillMs = 0
			}
		}
	} else {
		r.botNextFillMs = 0
	}

	if changed {
		return seatUpdates, r.recomputeBondLocked(nowMs)
	}
	return nil, nil
}

func pickBotPersona(preferredFaction fishingpb.FactionBondType, used map[uint32]bool, startOffset int) botPersona {
	if preferredFaction != fishingpb.FactionBondType_FACTION_BOND_NONE {
		for k := 0; k < len(classicalBotPersonas); k++ {
			p := classicalBotPersonas[(startOffset+k)%len(classicalBotPersonas)]
			if factionForPortrait(p.portraitIndex) == preferredFaction && !used[p.portraitIndex] {
				return p
			}
		}
	}
	for k := 0; k < len(classicalBotPersonas); k++ {
		p := classicalBotPersonas[(startOffset+k)%len(classicalBotPersonas)]
		if !used[p.portraitIndex] {
			return p
		}
	}
	return classicalBotPersonas[0]
}

// evalFishPosition mirrors BuyuClient FishingCurveEvaluator.cs quadratic Bezier formula so server bots
// aim at the exact visual position of each fish on the 1920x1080 canonical stage.
func evalFishPosition(info *fishingpb.FishEntityInfo, nowMs, frozenUntilMs uint64) (x, y, progress float64, onScreen bool) {
	if info == nil || info.DurationMs == 0 {
		return 0, 0, 1, false
	}
	effectiveNow := nowMs
	if frozenUntilMs > 0 && nowMs < frozenUntilMs {
		if frozenUntilMs > FreezeDurationMs {
			effectiveNow = frozenUntilMs - FreezeDurationMs
		} else {
			effectiveNow = 0
		}
	}
	if effectiveNow <= info.SpawnTimeMs {
		return float64(info.StartX), float64(info.StartY), 0, false
	}
	t := float64(effectiveNow-info.SpawnTimeMs) / float64(info.DurationMs)
	if t > 1.0 {
		t = 1.0
	}
	u := 1.0 - t
	x = u*u*float64(info.StartX) + 2*u*t*float64(info.CtrlX) + t*t*float64(info.EndX)
	y = u*u*float64(info.StartY) + 2*u*t*float64(info.CtrlY) + t*t*float64(info.EndY)
	visible := t > 0.02 && t < 0.96 && math.Abs(x) <= 930 && math.Abs(y) <= 510
	return x, y, t, visible
}

func normalizeAngleDeg(deg float64) float64 {
	for deg > 180 {
		deg -= 360
	}
	for deg <= -180 {
		deg += 360
	}
	return deg
}

func angleDeltaDeg(fromDeg, toDeg float64) float64 {
	return normalizeAngleDeg(toDeg - fromDeg)
}

func seaBetSteps(cfg SeaConfig) []uint32 {
	if cfg.MaxBet <= cfg.MinBet {
		return []uint32{maxU32(1, cfg.MinBet)}
	}
	span := cfg.MaxBet - cfg.MinBet
	raw := []uint32{
		cfg.MinBet,
		cfg.MinBet + span/5,
		cfg.MinBet + span*2/5,
		cfg.MinBet + span*7/10,
		cfg.MaxBet,
	}
	out := make([]uint32, 0, len(raw))
	for _, v := range raw {
		if v < cfg.MinBet {
			v = cfg.MinBet
		}
		if v > cfg.MaxBet {
			v = cfg.MaxBet
		}
		if len(out) == 0 || out[len(out)-1] != v {
			out = append(out, v)
		}
	}
	return out
}

// =========================================================================
// Event-driven bot awareness hooks (called under r.mu)
// =========================================================================

func (r *Room) scheduleBotEmoteLocked(seatIdx uint32, emoteID string, delayMs uint64, nowMs uint64) {
	if seatIdx >= MaxSeatsPerRoom || !r.seats[seatIdx].occupied || !r.seats[seatIdx].isBot || r.seats[seatIdx].bot == nil {
		return
	}
	if _, ok := QuickEmoteTexts[emoteID]; !ok {
		return
	}
	// Avoid duplicating queued emotes for the same table moment.
	if len(r.botPendingEmotes) >= 2 {
		return
	}
	r.botPendingEmotes = append(r.botPendingEmotes, pendingBotEmote{
		seatIndex: seatIdx,
		playerID:  r.seats[seatIdx].playerID,
		emoteID:   emoteID,
		sendAtMs:  nowMs + delayMs,
	})
}

func (r *Room) pickActiveBotSeatLocked(preferredStyle botArchetype, preferPresent bool) (uint32, bool) {
	var cands []uint32
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied && r.seats[i].isBot && r.seats[i].online && r.seats[i].bot != nil {
			if preferPresent && r.seats[i].bot.archetype == preferredStyle {
				return i, true
			}
			cands = append(cands, i)
		}
	}
	if len(cands) == 0 {
		return 0, false
	}
	return cands[r.rng.Intn(len(cands))], true
}

func (r *Room) notifyBotsHumanEmoteLocked(humanSeatIdx uint32, emoteID string, nowMs uint64) {
	switch emoteID {
	case "focus-boss":
		if !r.hasBossLocked() {
			return
		}
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			sr := &r.seats[i]
			if sr.occupied && sr.isBot && sr.bot != nil {
				sr.bot.commandFocusBossUntilMs = nowMs + 10000
				if sr.bot.phase == botPhaseIdle {
					sr.bot.phase = botPhaseFrenzy
					sr.bot.phaseUntilMs = nowMs + 4500
					sr.bot.nextActionMs = nowMs + uint64(250+r.rng.Intn(350))
				}
			}
		}
		if idx, ok := r.pickActiveBotSeatLocked(botStyleBossHunter, true); ok {
			r.scheduleBotEmoteLocked(idx, "focus-boss", uint64(650+r.rng.Intn(750)), nowMs)
		}
	case "ice-now":
		// A tactical or available bot actually listens and casts SKILL_ICE after human reaction delay!
		if nowMs < r.frozenUntilMs {
			return
		}
		chosen := int(-1)
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			sr := &r.seats[i]
			if !sr.occupied || !sr.isBot || !sr.online || sr.bot == nil {
				continue
			}
			iceCost := SkillCostForBet(fishingpb.FishingSkillType_SKILL_ICE, sr.cannonBet)
			if sr.bot.pendingSkillAtMs != 0 || sr.coins < iceCost {
				continue
			}
			if chosen == -1 || sr.bot.archetype == botStyleTacticalSupport {
				chosen = int(i)
				if sr.bot.archetype == botStyleTacticalSupport {
					break
				}
			}
		}
		if chosen >= 0 {
			idx := uint32(chosen)
			r.seats[idx].bot.pendingSkill = fishingpb.FishingSkillType_SKILL_ICE
			r.seats[idx].bot.pendingSkillAtMs = nowMs + uint64(550+r.rng.Intn(750))
			r.scheduleBotEmoteLocked(idx, "nice", uint64(850+r.rng.Intn(700)), nowMs)
		}
	case "haha":
		if r.rng.Intn(100) < 50 {
			if idx, ok := r.pickActiveBotSeatLocked(botStyleSwarmFarmer, false); ok {
				r.scheduleBotEmoteLocked(idx, "nice", uint64(900+r.rng.Intn(900)), nowMs)
			}
		}
	case "thanks":
		if r.rng.Intn(100) < 45 {
			if idx, ok := r.pickActiveBotSeatLocked(botStyleTacticalSupport, false); ok {
				r.scheduleBotEmoteLocked(idx, "haha", uint64(900+r.rng.Intn(900)), nowMs)
			}
		}
	case "hold-on":
		if r.rng.Intn(100) < 40 {
			if idx, ok := r.pickActiveBotSeatLocked(botStyleTacticalSupport, false); ok {
				r.scheduleBotEmoteLocked(idx, "nice", uint64(850+r.rng.Intn(800)), nowMs)
			}
		}
	}
	_ = humanSeatIdx
}

func (r *Room) notifyBotsBigCatchLocked(humanSeatIdx uint32, isBoss bool, nowMs uint64) {
	chance := 38
	if isBoss {
		chance = 82
	}
	if r.rng.Intn(100) >= chance {
		return
	}
	if idx, ok := r.pickActiveBotSeatLocked(botStyleTacticalSupport, false); ok {
		emote := "nice"
		if isBoss && r.rng.Intn(2) == 0 {
			emote = "haha"
		}
		r.scheduleBotEmoteLocked(idx, emote, uint64(700+r.rng.Intn(1000)), nowMs)
	}
	_ = humanSeatIdx
}

func (r *Room) notifyBotsBossWarningLocked(boss *fishRecord, nowMs uint64) {
	if boss == nil {
		return
	}
	earthRebound := r.weeklyAffixLocked() == fishingpb.WeeklyTideAffix_TIDE_AFFIX_EARTH_REBOUND
	koiEscort := r.rotationModeLocked() == fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT
	warnedEmote := false
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		sr := &r.seats[i]
		if !sr.occupied || !sr.isBot || !sr.online || sr.bot == nil {
			continue
		}
		if sr.guardUntilMs > nowMs+2600 {
			continue // Already shielded through the incoming shockwave
		}
		prob := sr.bot.guardProb
		if earthRebound || koiEscort {
			prob = math.Max(prob, 0.90)
		}
		if r.rng.Float64() < prob {
			// Human reaction latency: 450..1500ms inside the 2500ms Boss warning window!
			sr.bot.pendingGuardAtMs = nowMs + uint64(450+r.rng.Intn(1050))
		}
		if !warnedEmote && r.rng.Intn(100) < 38 {
			warnedEmote = true
			r.scheduleBotEmoteLocked(i, "focus-boss", uint64(500+r.rng.Intn(650)), nowMs)
		}
	}
}

func (r *Room) notifyBotsBossExposeLocked(nowMs uint64) {
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		sr := &r.seats[i]
		if !sr.occupied || !sr.isBot || sr.bot == nil {
			continue
		}
		sr.bot.phase = botPhaseFrenzy
		sr.bot.phaseUntilMs = nowMs + 5500
		if sr.bot.nextActionMs > nowMs+300 {
			sr.bot.nextActionMs = nowMs + uint64(150+r.rng.Intn(200))
		}
	}
	if r.rng.Intn(100) < 65 {
		if idx, ok := r.pickActiveBotSeatLocked(botStyleBossHunter, false); ok {
			r.scheduleBotEmoteLocked(idx, "nice", uint64(600+r.rng.Intn(750)), nowMs)
		}
	}
}

func (r *Room) notifyBotsWaveEventLocked(isBoss, isFormation bool, nowMs uint64) {
	if isBoss {
		if r.rng.Intn(100) < 55 {
			if idx, ok := r.pickActiveBotSeatLocked(botStyleBossHunter, true); ok {
				r.scheduleBotEmoteLocked(idx, "focus-boss", uint64(800+r.rng.Intn(1000)), nowMs)
			}
		}
	} else if isFormation {
		if r.rng.Intn(100) < 35 {
			if idx, ok := r.pickActiveBotSeatLocked(botStyleSwarmFarmer, false); ok {
				r.scheduleBotEmoteLocked(idx, "hold-on", uint64(800+r.rng.Intn(1000)), nowMs)
			}
		}
	}
}

func (r *Room) notifyBotsRedPacketLocked(senderSeatIdx uint32, nowMs uint64) {
	if r.rng.Intn(100) >= 55 {
		return
	}
	if idx, ok := r.pickActiveBotSeatLocked(botStyleSwarmFarmer, false); ok && idx != senderSeatIdx {
		r.scheduleBotEmoteLocked(idx, "thanks", uint64(1100+r.rng.Intn(1300)), nowMs)
	}
}

// =========================================================================
// Core human-like PVE bot AI tick (150ms live cadence + deterministic mode)
// =========================================================================

// computeRubberBandLocked returns (cadenceMult, bigFishBias) comparing bot seat score against leading human
// in Tournament or 60s Fishing Race so matches stay exciting without rigging capture probabilities.
func (r *Room) computeRubberBandLocked(seatIdx uint32) (cadenceMult float64, highValueBias float64) {
	cadenceMult = 1.0
	highValueBias = 1.0
	if r.tournament != nil && !r.tournament.finished {
		botScore := int(r.tournament.scores[seatIdx])
		bestHuman := -1
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && !r.seats[i].isBot {
				sc := int(r.tournament.scores[i])
				if sc > bestHuman {
					bestHuman = sc
				}
			}
		}
		if bestHuman >= 0 {
			diff := bestHuman - botScore
			if diff > 1200 {
				return 0.82, 1.20 // Human far ahead: bot plays crisper to keep tension high.
			}
			if diff < -1000 {
				return 1.32, 0.78 // Bot ahead: slightly relax pace so human has a fair comeback window.
			}
		}
		return cadenceMult, highValueBias
	}
	if r.activeRace != nil && r.activeRace.Active && int(seatIdx) < len(r.activeRace.Scores) {
		botScore := int(r.activeRace.Scores[seatIdx])
		bestHuman := -1
		for i := uint32(0); i < MaxSeatsPerRoom && int(i) < len(r.activeRace.Scores); i++ {
			if r.seats[i].occupied && !r.seats[i].isBot {
				sc := int(r.activeRace.Scores[i])
				if sc > bestHuman {
					bestHuman = sc
				}
			}
		}
		if bestHuman >= 0 {
			diff := bestHuman - botScore
			if diff > 120 {
				return 0.85, 1.15
			}
			if diff < -100 {
				return 1.28, 0.80
			}
		}
	}
	return cadenceMult, highValueBias
}

func (r *Room) isUrgentSprintLocked(nowMs uint64) bool {
	if r.tournament != nil && !r.tournament.finished && r.tournament.roundEndsMs > nowMs && r.tournament.roundEndsMs-nowMs <= 15000 {
		return true
	}
	if r.activeRace != nil && r.activeRace.Active && r.activeRace.EndsAtMs > nowMs && r.activeRace.EndsAtMs-nowMs <= 15000 {
		return true
	}
	return false
}

func (r *Room) countVisibleFishesLocked(nowMs uint64) (total int, nonBoss int, activeBoss *fishRecord) {
	for _, f := range r.fishes {
		if f.species.IsBoss {
			if f.info.CurHp > 0 {
				_, _, _, vis := evalFishPosition(f.info, nowMs, r.frozenUntilMs)
				if vis {
					total++
					activeBoss = f
				}
			}
			continue
		}
		_, _, _, vis := evalFishPosition(f.info, nowMs, r.frozenUntilMs)
		if vis {
			total++
			nonBoss++
		}
	}
	return total, nonBoss, activeBoss
}

func (r *Room) pickBotTargetLocked(seatIdx uint32, brain *botBrainState, nowMs uint64, deterministic bool) (*fishRecord, float64, float64, float64) {
	if len(r.fishes) == 0 {
		return nil, 0, 0, 0
	}
	sx, sy := botSeatStageCoords[seatIdx][0], botSeatStageCoords[seatIdx][1]

	if deterministic {
		var best *fishRecord
		for _, f := range r.fishes {
			if f.species.IsBoss && f.info.CurHp > 0 {
				best = f
				break
			}
			if f.info.IsBounty && r.tournament == nil {
				continue
			}
			if best == nil || f.species.Multiplier > best.species.Multiplier ||
				(f.species.Multiplier == best.species.Multiplier && f.info.FishId < best.info.FishId) {
				best = f
			}
		}
		if best == nil {
			return nil, 0, 0, 0
		}
		fx, fy, _, _ := evalFishPosition(best.info, nowMs, r.frozenUntilMs)
		return best, fx, fy, math.Hypot(fx-sx, fy-sy)
	}

	// Archetype utility weights
	var wMult, wBoss, wSpecial, wCoop, wSticky, wDist float64
	switch brain.archetype {
	case botStyleBossHunter:
		wMult, wBoss, wSpecial, wCoop, wSticky, wDist = 1.65, 2.20, 1.15, 0.90, 1.45, 0.45
	case botStyleTacticalSupport:
		wMult, wBoss, wSpecial, wCoop, wSticky, wDist = 1.05, 1.60, 1.55, 1.90, 1.05, 0.85
	default: // botStyleSwarmFarmer
		wMult, wBoss, wSpecial, wCoop, wSticky, wDist = 0.72, 1.15, 1.80, 0.85, 0.85, 1.35
	}
	_, highValueBias := r.computeRubberBandLocked(seatIdx)
	wMult *= highValueBias

	humans, _ := r.countSeatsLocked()
	_, visibleNonBoss, _ := r.countVisibleFishesLocked(nowMs)
	rotMode := r.rotationModeLocked()
	polarity := uint32(0)
	if r.rotation != nil {
		polarity = r.rotation.activePolarity
	}

	// Track targets currently focused by OTHER bots so bots spread out organically.
	otherBotTargets := make(map[uint64]bool, MaxSeatsPerRoom)
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if i != seatIdx && r.seats[i].occupied && r.seats[i].isBot && r.seats[i].bot != nil && r.seats[i].bot.targetFishID != 0 {
			otherBotTargets[r.seats[i].bot.targetFishID] = true
		}
	}

	type scoredFish struct {
		f     *fishRecord
		x, y  float64
		dist  float64
		score float64
	}
	cands := make([]scoredFish, 0, len(r.fishes))

	for _, f := range r.fishes {
		if f.species.IsBoss && f.info.CurHp <= 1 {
			continue // Never waste shots on a dead or 1-HP Boss waiting for human finishing blow.
		}
		if f.info.IsBounty && r.tournament == nil {
			continue // Never steal human player's Table Bounty in casual rooms.
		}
		fx, fy, prog, vis := evalFishPosition(f.info, nowMs, r.frozenUntilMs)
		if !vis {
			continue
		}
		dist := math.Hypot(fx-sx, fy-sy)
		score := math.Log2(float64(f.species.Multiplier)+1.0)*wMult + 1.5

		if f.species.IsBoss {
			score += 6.0 * wBoss
			if nowMs < brain.commandFocusBossUntilMs {
				score *= 2.6
			}
			if f.exposedUntilMs > nowMs && f.exposedPct > 0 {
				score *= 2.2
			}
			if rotMode == fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT {
				score *= 1.7
			}
			// Smooth hero-kill yield: when Boss is <8% HP with an online human in casual room,
			// bot naturally peels off to nearby fish instead of spamming a stuck 1-HP Boss!
			if r.tournament == nil && humans > 0 && f.info.MaxHp > 0 && f.info.CurHp*100 <= f.info.MaxHp*8 && visibleNonBoss > 0 {
				score *= 0.06
			}
		}

		if f.info.SpecialTag != fishingpb.FishSpecialTag_FISH_SPECIAL_NONE {
			score += 4.5 * wSpecial
		}

		// Co-op synergy: check if a human recently shot this fish!
		humanFocusing := false
		for pid, ts := range f.recentHitters {
			if pid < BotPlayerIDBase && nowMs >= ts && nowMs-ts <= CoopFocusWindowMs {
				humanFocusing = true
				break
			}
		}
		if humanFocusing {
			score += 3.8 * wCoop
		}

		// Polarity Tide rotation adaptation
		if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE {
			if polarity == 1 {
				if f.species.Multiplier <= 10 {
					score *= 1.95
				} else if f.species.Multiplier >= 20 {
					score *= 0.55
				}
			} else if polarity == 2 {
				if f.species.IsBoss || f.species.Multiplier >= 15 {
					score *= 1.95
				} else if f.species.Multiplier <= 8 {
					score *= 0.50
				}
			}
		}

		// Stickiness vs frustration on current target
		if f.info.FishId == brain.targetFishID {
			if brain.targetMissStreak < brain.maxMissBeforeSwitch || f.species.IsBoss {
				score += 2.4 * wSticky
			} else {
				score *= 0.35 // "This fish won't bite, switch!"
			}
		}

		// De-clump sibling bots on regular fish
		if !f.species.IsBoss && otherBotTargets[f.info.FishId] {
			score *= 0.72
		}

		// Distance preference + leaving-screen penalty
		score -= (dist / 1200.0) * wDist
		if prog > 0.80 {
			score *= 0.45
		}
		if score < 0.1 {
			score = 0.1
		}
		cands = append(cands, scoredFish{f: f, x: fx, y: fy, dist: dist, score: score})
	}

	if len(cands) == 0 {
		return nil, 0, 0, 0
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].f.info.FishId < cands[j].f.info.FishId
	})

	// Weighted sampling among top-3 so bots feel organic rather than robotic argmax.
	topN := 3
	if len(cands) < topN {
		topN = len(cands)
	}
	// If Boss is top candidate during Expose or explicit human Focus command, stick strongly to #1.
	if cands[0].f.species.IsBoss && (nowMs < brain.commandFocusBossUntilMs || cands[0].f.exposedUntilMs > nowMs) {
		return cands[0].f, cands[0].x, cands[0].y, cands[0].dist
	}
	totalW := 0.0
	for i := 0; i < topN; i++ {
		totalW += cands[i].score * cands[i].score
	}
	roll := r.rng.Float64() * totalW
	acc := 0.0
	chosen := cands[0]
	for i := 0; i < topN; i++ {
		acc += cands[i].score * cands[i].score
		if roll <= acc {
			chosen = cands[i]
			break
		}
	}
	return chosen.f, chosen.x, chosen.y, chosen.dist
}

func (r *Room) maybeAdjustBotBetLocked(seatIdx uint32, nowMs uint64, hasBoss, bossExposed, urgent bool) *fishingpb.FishingSeatUpdate {
	sr := &r.seats[seatIdx]
	brain := sr.bot
	if brain == nil || nowMs < brain.betAdjustCooldownMs {
		return nil
	}
	steps := seaBetSteps(r.seaCfg)
	if len(steps) <= 1 {
		brain.betAdjustCooldownMs = nowMs + 6000
		return nil
	}

	desiredIdx := 0
	switch brain.archetype {
	case botStyleBossHunter:
		desiredIdx = len(steps) / 2
	case botStyleTacticalSupport:
		desiredIdx = len(steps) / 3
	default:
		desiredIdx = 0
		if len(steps) > 2 {
			desiredIdx = 1
		}
	}
	if bossExposed || sr.feverUntilMs > nowMs || urgent {
		desiredIdx += 2
	} else if hasBoss {
		desiredIdx++
	}
	if r.activeMacro != nil && nowMs < r.activeMacro.ExpiresAtMs {
		desiredIdx += r.activeMacro.BetTierBias
	}
	// Slight human whim variance (-1, 0, +1)
	desiredIdx += r.rng.Intn(3) - 1
	if desiredIdx < 0 {
		desiredIdx = 0
	}
	if desiredIdx >= len(steps) {
		desiredIdx = len(steps) - 1
	}

	// Never over-bet if bankroll can't sustain ~18 shots (conserve coins like a real player).
	for desiredIdx > 0 && sr.coins < int64(steps[desiredIdx])*18 {
		desiredIdx--
	}

	brain.betAdjustCooldownMs = nowMs + uint64(4500+r.rng.Intn(5500))
	newBet := steps[desiredIdx]
	if newBet == sr.cannonBet {
		return nil
	}
	sr.cannonBet = newBet
	brain.lastSyncedCoins = sr.coins
	return &fishingpb.FishingSeatUpdate{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		Occupied:     true,
		Seat:         sr.toProto(seatIdx),
		ServerTimeMs: nowMs,
	}
}

func (r *Room) castBotSkillLocked(seatIdx uint32, skill fishingpb.FishingSkillType, nowMs uint64, mgr *Manager, out *botTickOutput) bool {
	sr := &r.seats[seatIdx]
	cost := SkillCostForBet(skill, sr.cannonBet)
	if cost > 0 && sr.portraitIndex == HeroPortraitZhugeLiang {
		cost = cost * 75 / 100
	}
	if cost > 0 && r.activeBondTypeLocked() == fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST {
		cost = cost * 80 / 100
	}
	if r.rotationModeLocked() == fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY && r.rotation != nil && !r.rotation.cloneVoting && r.rotation.cloneSkill == skill {
		cost /= 2
	}
	if sr.coins < cost {
		return false
	}
	sr.coins -= cost
	sr.coinsSpent += cost

	var skillCaptures []*fishingpb.FishingCaptureBroadcast
	var tx, ty float32
	switch skill {
	case fishingpb.FishingSkillType_SKILL_GUARD:
		dur := uint64(GuardDurationMs)
		if sr.portraitIndex == HeroPortraitLuZhishen {
			dur = 13000
		}
		sr.guardUntilMs = nowMs + dur
	case fishingpb.FishingSkillType_SKILL_ICE:
		freezeDur := uint64(FreezeDurationMs)
		if sr.portraitIndex == HeroPortraitZhugeLiang {
			freezeDur = 6500
		}
		r.frozenUntilMs = nowMs + freezeDur
	case fishingpb.FishingSkillType_SKILL_THUNDER, fishingpb.FishingSkillType_SKILL_SURGE:
		maxHits := 3
		if skill == fishingpb.FishingSkillType_SKILL_THUNDER {
			maxHits = 4
		}
		hits := 0
		var racePts uint32
		for fid, f := range r.fishes {
			if hits >= maxHits {
				break
			}
			if f.info.IsBounty && r.tournament == nil {
				continue
			}
			fx, fy, _, vis := evalFishPosition(f.info, nowMs, r.frozenUntilMs)
			if !vis {
				continue
			}
			if hits == 0 {
				tx, ty = float32(fx), float32(fy)
			}
			if f.species.IsBoss {
				if f.info.CurHp > 1 {
					dmg := sr.cannonBet * 18
					if dmg >= f.info.CurHp {
						dmg = f.info.CurHp - 1
					}
					if f.bossDamages == nil {
						f.bossDamages = make(map[uint64]uint32)
					}
					f.bossDamages[sr.playerID] += dmg
					f.info.CurHp -= dmg
					skillCaptures = append(skillCaptures, &fishingpb.FishingCaptureBroadcast{
						RoomId: r.id, SeatIndex: seatIdx, PlayerId: sr.playerID,
						FishId: fid, Captured: false, PlayerCoins: sr.coins,
						FishCurHp: f.info.CurHp, FishMaxHp: f.info.MaxHp,
						IsBoss: true, ServerTimeMs: nowMs,
					})
					hits++
				}
				continue
			}
			rw := int64(sr.cannonBet) * int64(f.species.Multiplier)
			sr.coins += rw
			sr.coinsWon += rw
			sr.totalCaught++
			racePts += f.species.Multiplier
			delete(r.fishes, fid)
			skillCaptures = append(skillCaptures, &fishingpb.FishingCaptureBroadcast{
				RoomId: r.id, SeatIndex: seatIdx, PlayerId: sr.playerID,
				FishId: fid, Captured: true, RewardCoins: rw, PlayerCoins: sr.coins,
				ServerTimeMs: nowMs,
			})
			hits++
		}
		if racePts > 0 {
			if upd := r.addRaceScoreLocked(seatIdx, racePts, nowMs); upd != nil {
				out.raceUpdate = upd
			}
			if r.tournament != nil {
				if tUpd := r.addTournamentScoreLocked(seatIdx, racePts*10, nowMs); tUpd != nil {
					out.tournamentUpdate = tUpd
				}
			}
			if r.rotationModeLocked() == fishingpb.RotationMode_ROTATION_MODE_FACTION_LEYLINE && mgr != nil {
				mgr.recordFactionLeylinePoints(sr.portraitIndex, racePts)
				out.rotationUpdate = &fishingpb.FishingRotationBroadcast{
					RoomId: r.id, Rotation: r.buildRotationProtoLocked(nowMs, mgr), ServerTimeMs: nowMs,
				}
			}
		}
	default:
		return false
	}

	out.skills = append(out.skills, &fishingpb.FishingSkillBroadcast{
		RoomId:         r.id,
		SeatIndex:      seatIdx,
		PlayerId:       sr.playerID,
		Skill:          skill,
		TargetX:        tx,
		TargetY:        ty,
		FrozenUntilMs:  r.frozenUntilMs,
		GuardUntilMs:   sr.guardUntilMs,
		RemainingCoins: sr.coins,
		Captures:       skillCaptures,
		ServerTimeMs:   nowMs,
	})
	return true
}

func (r *Room) resolveBotHitLocked(hit pendingBotHit, nowMs uint64, deterministic bool, mgr *Manager, out *botTickOutput) {
	if hit.seatIndex >= MaxSeatsPerRoom {
		return
	}
	sr := &r.seats[hit.seatIndex]
	if !sr.occupied || !sr.isBot || sr.playerID != hit.playerID {
		return
	}
	fish, ok := r.fishes[hit.fishID]
	if !ok {
		return
	}

	if fish.recentHitters == nil {
		fish.recentHitters = make(map[uint64]uint64)
	}
	fish.recentHitters[sr.playerID] = nowMs
	var coopFocus uint32
	for hitterID, ts := range fish.recentHitters {
		if nowMs >= ts && nowMs-ts <= CoopFocusWindowMs {
			coopFocus++
		} else {
			delete(fish.recentHitters, hitterID)
		}
	}

	activeBond := r.activeBondTypeLocked()
	weeklyAffix := r.weeklyAffixLocked()
	rotMode := r.rotationModeLocked()

	if fish.species.IsBoss {
		if fish.info.CurHp <= 1 {
			return
		}
		dmg := hit.bet * (6 + hit.powerPct/8)
		if hit.fever {
			dmg = dmg * 13 / 10
			if sr.portraitIndex == HeroPortraitZhaoYun {
				dmg = dmg * 112 / 100
			}
		}
		if sr.portraitIndex == HeroPortraitGuanYu {
			dmg = dmg * 112 / 100
		}
		if activeBond == fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS {
			dmg = dmg * 110 / 100
		}
		if sr.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_BREAK_ARMOR) {
			dmg = dmg * 112 / 100
		}
		if sr.parryStreakStacks > 0 {
			dmg = dmg * (100 + 8*sr.parryStreakStacks) / 100
		}
		if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_METAL_SHARP {
			dmg = dmg * 115 / 100
		}
		if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE && r.rotation != nil && r.rotation.activePolarity == 2 {
			dmg = dmg * 125 / 100
		}
		hitExposed := false
		if fish.exposedPct > 0 && fish.exposedUntilMs > nowMs {
			hitExposed = true
			dmg = dmg * (100 + fish.exposedPct) / 100
		}
		if coopFocus >= 2 {
			dmg = dmg * (100 + 15*(coopFocus-1)) / 100
		}
		// Never steal Boss last-hit from human heroes (leave >= 1 HP cleanly).
		if dmg >= fish.info.CurHp {
			dmg = fish.info.CurHp - 1
		}
		if dmg == 0 {
			return
		}
		if fish.bossDamages == nil {
			fish.bossDamages = make(map[uint64]uint32)
		}
		fish.bossDamages[sr.playerID] += dmg
		fish.info.CurHp -= dmg
		out.captures = append(out.captures, &fishingpb.FishingCaptureBroadcast{
			RoomId:         r.id,
			SeatIndex:      hit.seatIndex,
			PlayerId:       sr.playerID,
			BulletId:       hit.bulletID,
			FishId:         fish.info.FishId,
			Captured:       false,
			PlayerCoins:    sr.coins,
			FishCurHp:      fish.info.CurHp,
			FishMaxHp:      fish.info.MaxHp,
			IsBoss:         true,
			CoopFocusCount: coopFocus,
			HitExposedBoss: hitExposed,
			ServerTimeMs:   nowMs,
		})
		return
	}

	// Regular & Special Function fish: use authentic BaseRate math matching real players!
	prob := fish.species.BaseRate * (1.0 + float64(hit.powerPct)/100.0)
	if hit.fever {
		prob *= 1.15
	}
	if sr.portraitIndex == HeroPortraitGuanYu && fish.species.Multiplier >= 30 {
		prob *= 1.12
	}
	if sr.portraitIndex == HeroPortraitLinChong && fish.species.Multiplier >= 15 {
		prob *= 1.10
	}
	if coopFocus >= 2 && fish.species.Multiplier >= 25 {
		prob *= 1.0 + 0.10*float64(coopFocus-1)
	}
	if activeBond == fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS && fish.species.Multiplier >= 20 {
		prob *= 1.08
	}
	if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE && r.rotation != nil {
		if r.rotation.activePolarity == 1 && fish.species.Multiplier <= 10 {
			prob *= 1.25
		} else if r.rotation.activePolarity == 2 && fish.species.Multiplier >= 15 {
			prob *= 1.20
		}
	}
	if prob > 0.85 {
		prob = 0.85
	}

	captured := deterministic || r.rng.Float64() < prob
	if !captured {
		if sr.bot != nil && sr.bot.targetFishID == fish.info.FishId {
			sr.bot.targetMissStreak++
		}
		out.captures = append(out.captures, &fishingpb.FishingCaptureBroadcast{
			RoomId:         r.id,
			SeatIndex:      hit.seatIndex,
			PlayerId:       sr.playerID,
			BulletId:       hit.bulletID,
			FishId:         fish.info.FishId,
			Captured:       false,
			PlayerCoins:    sr.coins,
			CoopFocusCount: coopFocus,
			ServerTimeMs:   nowMs,
		})
		return
	}

	rw := int64(hit.bet) * int64(fish.species.Multiplier)
	if hit.fever {
		rw = rw * 125 / 100
	}
	if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE && r.rotation != nil {
		if (r.rotation.activePolarity == 1 && fish.species.Multiplier <= 10) ||
			(r.rotation.activePolarity == 2 && fish.species.Multiplier >= 15) {
			rw *= 2
		}
	}
	if activeBond == fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN {
		rw = rw * 110 / 100
	}

	var triggeredSpecial fishingpb.FishSpecialTag
	var chainFishIDs []uint64
	racePts := fish.species.Multiplier
	if racePts == 0 {
		racePts = 1
	}

	if !deterministic {
		switch fish.info.SpecialTag {
		case fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY:
			triggeredSpecial = fish.info.SpecialTag
			rw *= 2
		case fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING, fishingpb.FishSpecialTag_FISH_SPECIAL_SHOCKWAVE_BOMB:
			triggeredSpecial = fish.info.SpecialTag
			maxSweep := 3
			swept := 0
			for otherID, other := range r.fishes {
				if otherID == fish.info.FishId || other.species.IsBoss || (other.info.IsBounty && r.tournament == nil) {
					continue
				}
				if swept >= maxSweep {
					break
				}
				subRw := int64(hit.bet) * int64(other.species.Multiplier)
				rw += subRw
				racePts += other.species.Multiplier
				chainFishIDs = append(chainFishIDs, otherID)
				delete(r.fishes, otherID)
				swept++
			}
		case fishingpb.FishSpecialTag_FISH_SPECIAL_SWORD_CRATE:
			triggeredSpecial = fish.info.SpecialTag
			sr.swordReady = true
			if sr.bot != nil {
				sr.bot.pendingSwordFireAtMs = nowMs + uint64(1400+r.rng.Intn(2200))
			}
			out.swordReadies = append(out.swordReadies, &fishingpb.FishingSwordReadyNotify{
				RoomId:       r.id,
				SeatIndex:    hit.seatIndex,
				PlayerId:     sr.playerID,
				DisplayName:  sr.displayName,
				ServerTimeMs: nowMs,
			})
		}
	}

	sr.coins += rw
	sr.coinsWon += rw
	sr.totalCaught++
	sr.comboCount++
	if sr.bot != nil {
		sr.bot.targetMissStreak = 0
		if sr.bot.targetFishID == fish.info.FishId {
			sr.bot.targetFishID = 0
		}
	}

	// Accumulate spirit energy & ignite Fever just like real human players!
	gainEnergy := uint32(12)
	if fish.species.Multiplier >= 20 {
		gainEnergy = 36
	}
	if sr.portraitIndex == HeroPortraitLinChong {
		gainEnergy = gainEnergy * 115 / 100
	}
	if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_FIRE_FEVER {
		gainEnergy = gainEnergy * 130 / 100
	}
	sr.spiritEnergy += gainEnergy
	if sr.spiritEnergy >= 100 {
		sr.spiritEnergy = 0
		feverDur := uint64(FeverDurationMs)
		if sr.portraitIndex == HeroPortraitZhaoYun {
			feverDur = 10000
		}
		sr.feverUntilMs = nowMs + feverDur
	}

	delete(r.fishes, fish.info.FishId)
	out.captures = append(out.captures, &fishingpb.FishingCaptureBroadcast{
		RoomId:           r.id,
		SeatIndex:        hit.seatIndex,
		PlayerId:         sr.playerID,
		BulletId:         hit.bulletID,
		FishId:           fish.info.FishId,
		Captured:         true,
		RewardCoins:      rw,
		PlayerCoins:      sr.coins,
		SpiritEnergy:     sr.spiritEnergy,
		FeverUntilMs:     sr.feverUntilMs,
		ComboCount:       sr.comboCount,
		CoopFocusCount:   coopFocus,
		TriggeredSpecial: triggeredSpecial,
		ChainFishIds:     chainFishIDs,
		ServerTimeMs:     nowMs,
	})

	if upd := r.addRaceScoreLocked(hit.seatIndex, racePts, nowMs); upd != nil {
		out.raceUpdate = upd
	}
	if r.tournament != nil {
		tPts := racePts * 10
		if triggeredSpecial != fishingpb.FishSpecialTag_FISH_SPECIAL_NONE {
			tPts += 150
		}
		if tUpd := r.addTournamentScoreLocked(hit.seatIndex, tPts, nowMs); tUpd != nil {
			out.tournamentUpdate = tUpd
		}
	}
	if rotMode == fishingpb.RotationMode_ROTATION_MODE_FACTION_LEYLINE && mgr != nil {
		mgr.recordFactionLeylinePoints(sr.portraitIndex, racePts)
		out.rotationUpdate = &fishingpb.FishingRotationBroadcast{
			RoomId: r.id, Rotation: r.buildRotationProtoLocked(nowMs, mgr), ServerTimeMs: nowMs,
		}
	}

	// Event-driven happy emote when bot lands a genuinely big catch (>= 25x)!
	if !deterministic && fish.species.Multiplier >= 25 && sr.bot != nil && r.rng.Intn(100) < int(35*sr.bot.chattiness) {
		r.scheduleBotEmoteLocked(hit.seatIndex, "haha", uint64(650+r.rng.Intn(900)), nowMs)
	}
}

func (r *Room) tickBotSwordLocked(seatIdx uint32, nowMs uint64, mgr *Manager, out *botTickOutput) {
	sr := &r.seats[seatIdx]
	brain := sr.bot
	if brain == nil {
		return
	}
	// 1. Resolve terminal explosion 5s after bot launched Guanhai Xianjian.
	if brain.activeSwordID != 0 && nowMs >= brain.swordBurstAtMs {
		swID := brain.activeSwordID
		brain.activeSwordID = 0
		brain.swordBurstAtMs = 0
		var burstCaps []*fishingpb.FishingCaptureBroadcast
		var totalReward int64
		var racePts uint32
		swept := 0
		for fid, f := range r.fishes {
			if f.species.IsBoss {
				if f.info.CurHp > 1 {
					chip := sr.cannonBet * 22
					if chip >= f.info.CurHp {
						chip = f.info.CurHp - 1
					}
					if f.bossDamages == nil {
						f.bossDamages = make(map[uint64]uint32)
					}
					f.bossDamages[sr.playerID] += chip
					f.info.CurHp -= chip
					burstCaps = append(burstCaps, &fishingpb.FishingCaptureBroadcast{
						RoomId: r.id, SeatIndex: seatIdx, PlayerId: sr.playerID,
						FishId: fid, Captured: false, FishCurHp: f.info.CurHp, FishMaxHp: f.info.MaxHp,
						IsBoss: true, PlayerCoins: sr.coins, ServerTimeMs: nowMs,
					})
				}
				continue
			}
			if (f.info.IsBounty && r.tournament == nil) || swept >= 5 {
				continue
			}
			subRw := int64(sr.cannonBet) * int64(f.species.Multiplier)
			totalReward += subRw
			racePts += f.species.Multiplier
			sr.totalCaught++
			delete(r.fishes, fid)
			burstCaps = append(burstCaps, &fishingpb.FishingCaptureBroadcast{
				RoomId: r.id, SeatIndex: seatIdx, PlayerId: sr.playerID,
				FishId: fid, Captured: true, RewardCoins: subRw, PlayerCoins: sr.coins + totalReward,
				ServerTimeMs: nowMs,
			})
			swept++
		}
		sr.coins += totalReward
		sr.coinsWon += totalReward
		out.swordBursts = append(out.swordBursts, &fishingpb.FishingSwordBurstBroadcast{
			RoomId:           r.id,
			SeatIndex:        seatIdx,
			PlayerId:         sr.playerID,
			SwordId:          swID,
			BurstX:           float32(-180 + r.rng.Intn(360)),
			BurstY:           float32(-120 + r.rng.Intn(240)),
			TotalRewardCoins: totalReward,
			PlayerCoins:      sr.coins,
			Captures:         burstCaps,
			ServerTimeMs:     nowMs,
		})
		if racePts > 0 {
			if upd := r.addRaceScoreLocked(seatIdx, racePts, nowMs); upd != nil {
				out.raceUpdate = upd
			}
			if r.tournament != nil {
				if tUpd := r.addTournamentScoreLocked(seatIdx, racePts*10, nowMs); tUpd != nil {
					out.tournamentUpdate = tUpd
				}
			}
			if r.rotationModeLocked() == fishingpb.RotationMode_ROTATION_MODE_FACTION_LEYLINE && mgr != nil {
				mgr.recordFactionLeylinePoints(sr.portraitIndex, racePts)
				out.rotationUpdate = &fishingpb.FishingRotationBroadcast{
					RoomId: r.id, Rotation: r.buildRotationProtoLocked(nowMs, mgr), ServerTimeMs: nowMs,
				}
			}
		}
		return
	}

	// 2. Launch stored Guanhai Xianjian when fish density or Boss makes it worthwhile.
	if sr.swordReady && brain.pendingSwordFireAtMs > 0 && nowMs >= brain.pendingSwordFireAtMs {
		visTotal, _, boss := r.countVisibleFishesLocked(nowMs)
		if visTotal < 4 && boss == nil {
			brain.pendingSwordFireAtMs = nowMs + 1000
			return
		}
		sr.swordReady = false
		brain.pendingSwordFireAtMs = 0
		r.nextSwordID++
		swID := SwordIDFlag | r.nextSwordID
		brain.activeSwordID = swID
		brain.swordBurstAtMs = nowMs + uint64(SwordFlightDurationMs)

		sx, sy := botSeatStageCoords[seatIdx][0], botSeatStageCoords[seatIdx][1]
		tx, ty := 0.0, 0.0
		if boss != nil {
			tx, ty, _, _ = evalFishPosition(boss.info, nowMs, r.frozenUntilMs)
		}
		aimDeg := float32(math.Atan2(ty-sy, tx-sx) * 180.0 / math.Pi)
		sr.aimAngleDeg = aimDeg
		out.swordFires = append(out.swordFires, &fishingpb.FishingFireSwordBroadcast{
			RoomId:       r.id,
			SeatIndex:    seatIdx,
			PlayerId:     sr.playerID,
			SwordId:      swID,
			AimAngleDeg:  aimDeg,
			DurationMs:   SwordFlightDurationMs,
			ServerTimeMs: nowMs,
		})
	}
}

// tickBotsStepLocked drives one human-like AI tick for all bot seats in the room.
// When deterministic == true (used by TickBotsNow tests), fires once and resolves capture immediately.
func (r *Room) tickBotsStepLocked(nowMs uint64, deterministic bool, mgr *Manager) botTickOutput {
	var out botTickOutput

	// 1. Resolve any in-flight bot bullets whose visual flight time has arrived.
	if len(r.botHits) > 0 {
		remaining := r.botHits[:0]
		for _, h := range r.botHits {
			if deterministic || nowMs >= h.hitAtMs {
				r.resolveBotHitLocked(h, nowMs, deterministic, mgr, &out)
			} else {
				remaining = append(remaining, h)
			}
		}
		r.botHits = remaining
	}

	// 2. Flush delayed event-driven emotes (with table-wide anti-spam cooldown).
	if !deterministic && len(r.botPendingEmotes) > 0 {
		remaining := r.botPendingEmotes[:0]
		for _, em := range r.botPendingEmotes {
			if nowMs < em.sendAtMs {
				remaining = append(remaining, em)
				continue
			}
			if em.seatIndex >= MaxSeatsPerRoom {
				continue
			}
			sr := &r.seats[em.seatIndex]
			if !sr.occupied || !sr.isBot || sr.playerID != em.playerID || sr.bot == nil {
				continue
			}
			if nowMs < r.botLastEmoteMs+5500 || nowMs < sr.bot.emoteCooldownMs {
				continue // Drop gracefully so table chat stays clean and human.
			}
			r.botLastEmoteMs = nowMs
			sr.bot.emoteCooldownMs = nowMs + uint64(11000+r.rng.Intn(7000))
			out.emotes = append(out.emotes, &fishingpb.FishingEmoteBroadcast{
				RoomId:       r.id,
				SeatIndex:    em.seatIndex,
				PlayerId:     sr.playerID,
				DisplayName:  sr.displayName,
				EmoteId:      em.emoteID,
				Text:         QuickEmoteTexts[em.emoteID],
				ServerTimeMs: nowMs,
			})
		}
		r.botPendingEmotes = remaining
	}

	visTotal, visNonBoss, activeBoss := r.countVisibleFishesLocked(nowMs)
	hasBoss := activeBoss != nil
	bossExposed := activeBoss != nil && activeBoss.exposedUntilMs > nowMs && activeBoss.exposedPct > 0
	urgent := r.isUrgentSprintLocked(nowMs)

	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		sr := &r.seats[i]
		if !sr.occupied || !sr.isBot || !sr.online {
			continue
		}
		if sr.bot == nil {
			// Lazily hydrate brain for any bot seat created externally.
			sr.bot = r.newBotBrainLocked(classicalBotPersonas[0], nowMs)
		}
		brain := sr.bot
		dtMs := uint64(150)
		if nowMs > brain.lastTickMs {
			dtMs = nowMs - brain.lastTickMs
			if dtMs > 1000 {
				dtMs = 1000
			}
		}
		brain.lastTickMs = nowMs

		// Deterministic single-step path for legacy tests (1 immediate shot + capture).
		if deterministic {
			if len(r.fishes) == 0 {
				return out
			}
			targetFish, fx, fy, _ := r.pickBotTargetLocked(i, brain, nowMs, true)
			if targetFish == nil {
				continue
			}
			if sr.coins < int64(sr.cannonBet)*2 {
				sr.coins = DefaultStartCoins
			}
			sx, sy := botSeatStageCoords[i][0], botSeatStageCoords[i][1]
			aimDeg := float32(math.Atan2(fy-sy, fx-sx) * 180.0 / math.Pi)
			sr.coins -= int64(sr.cannonBet)
			sr.aimAngleDeg = aimDeg
			r.nextBulletID++
			bid := r.nextBulletID
			out.fires = append(out.fires, &fishingpb.FishingFireBroadcast{
				RoomId:         r.id,
				SeatIndex:      i,
				PlayerId:       sr.playerID,
				BulletId:       bid,
				CannonId:       sr.cannonID,
				CannonBet:      sr.cannonBet,
				AimAngleDeg:    aimDeg,
				TargetFishId:   targetFish.info.FishId,
				RemainingCoins: sr.coins,
				FeverActive:    sr.feverUntilMs > nowMs,
				ServerTimeMs:   nowMs,
			})
			r.resolveBotHitLocked(pendingBotHit{
				seatIndex: i, playerID: sr.playerID, bulletID: bid, fishID: targetFish.info.FishId,
				bet: sr.cannonBet, powerPct: sr.cannonPowerPct, fever: sr.feverUntilMs > nowMs, hitAtMs: nowMs,
			}, nowMs, true, mgr, &out)
			break
		}

		// --- Live human-like bot decision loop ---

		// A. Clone Frenzy secret vote during 10s prep window (natural staggered voting).
		if r.rotation != nil && r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY && r.rotation.cloneVoting && !brain.cloneVoted {
			if brain.cloneVoteAtMs == 0 {
				delay := uint64(1800 + r.rng.Intn(2800))
				if len(r.rotation.cloneVotes) > 0 {
					delay += 2500 // Stagger subsequent bots so they don't outvote a quick human pick.
				}
				brain.cloneVoteAtMs = nowMs + delay
			} else if nowMs >= brain.cloneVoteAtMs {
				brain.cloneVoted = true
				favSkill := fishingpb.FishingSkillType_SKILL_THUNDER
				switch brain.archetype {
				case botStyleTacticalSupport:
					favSkill = fishingpb.FishingSkillType_SKILL_ICE
				case botStyleBossHunter:
					favSkill = fishingpb.FishingSkillType_SKILL_SURGE
				}
				r.rotation.cloneVotes[sr.playerID] = cloneVote{cannonID: sr.cannonID, skill: favSkill}
				out.rotationUpdate = &fishingpb.FishingRotationBroadcast{
					RoomId: r.id, Rotation: r.buildRotationProtoLocked(nowMs, mgr), ServerTimeMs: nowMs,
				}
			}
		}

		// B. Boss telegraph reaction -> delayed SKILL_GUARD parry!
		if brain.pendingGuardAtMs > 0 && nowMs >= brain.pendingGuardAtMs {
			brain.pendingGuardAtMs = 0
			if sr.guardUntilMs <= nowMs+1000 {
				r.castBotSkillLocked(i, fishingpb.FishingSkillType_SKILL_GUARD, nowMs, mgr, &out)
			}
		}

		// C. Pending command-response skill (e.g. human pressed "ice-now").
		if brain.pendingSkillAtMs > 0 && nowMs >= brain.pendingSkillAtMs {
			sk := brain.pendingSkill
			brain.pendingSkillAtMs = 0
			brain.pendingSkill = 0
			if sk == fishingpb.FishingSkillType_SKILL_ICE && nowMs >= r.frozenUntilMs {
				if r.castBotSkillLocked(i, sk, nowMs, mgr, &out) {
					brain.skillCooldownMs = nowMs + uint64(18000+r.rng.Intn(12000))
				}
			}
		}

		// D. Proactive situational skill usage (Ice on dense waves / Boss, Thunder or Surge on swarms).
		if nowMs >= brain.skillCooldownMs && visTotal >= 6 {
			brain.skillCooldownMs = nowMs + uint64(14000+r.rng.Intn(16000))
			if r.rng.Float64() < brain.skillEager {
				if nowMs >= r.frozenUntilMs && (visTotal >= 8 || (hasBoss && visTotal >= 5)) && r.rng.Intn(100) < 55 {
					r.castBotSkillLocked(i, fishingpb.FishingSkillType_SKILL_ICE, nowMs, mgr, &out)
				} else if visNonBoss >= 6 && sr.coins >= SkillCostForBet(fishingpb.FishingSkillType_SKILL_THUNDER, sr.cannonBet)*12 {
					sk := fishingpb.FishingSkillType_SKILL_THUNDER
					if brain.archetype == botStyleBossHunter && r.rng.Intn(2) == 0 {
						sk = fishingpb.FishingSkillType_SKILL_SURGE
					}
					r.castBotSkillLocked(i, sk, nowMs, mgr, &out)
				}
			}
		}

		// E. Guanhai Xianjian super-weapon firing & 5s terminal burst.
		r.tickBotSwordLocked(i, nowMs, mgr, &out)

		// F. Realistic low-coin handling & recovery (no instant 100->20000 teleport!).
		if brain.phase == botPhaseRecoverCoins {
			if nowMs >= brain.phaseUntilMs {
				if r.tournament == nil {
					sr.coins += 3000 // Matches human weekly relief grant (+3000)
					sr.cannonBet = r.seaCfg.MinBet
					brain.lastSyncedCoins = sr.coins
					out.seatUpdates = append(out.seatUpdates, &fishingpb.FishingSeatUpdate{
						RoomId: r.id, SeatIndex: i, Occupied: true, Seat: sr.toProto(i), ServerTimeMs: nowMs,
					})
				}
				brain.phase = botPhaseIdle
				brain.phaseUntilMs = nowMs + uint64(400+r.rng.Intn(600))
				brain.nextActionMs = brain.phaseUntilMs
			}
			continue
		}
		if sr.coins < int64(sr.cannonBet) {
			if sr.cannonBet > r.seaCfg.MinBet && sr.coins >= int64(r.seaCfg.MinBet) {
				sr.cannonBet = r.seaCfg.MinBet
				brain.lastSyncedCoins = sr.coins
				out.seatUpdates = append(out.seatUpdates, &fishingpb.FishingSeatUpdate{
					RoomId: r.id, SeatIndex: i, Occupied: true, Seat: sr.toProto(i), ServerTimeMs: nowMs,
				})
			} else if r.tournament == nil {
				// Pause 1.8~3.2s as if claiming relief / opening coin pouch.
				brain.phase = botPhaseRecoverCoins
				brain.phaseUntilMs = nowMs + uint64(1800+r.rng.Intn(1400))
				continue
			} else {
				// Fair tournament: bots have finite fair chips just like humans!
				continue
			}
		}

		// G. Dynamic bet scaling + periodic coin display sync so remote nameplate feels alive.
		if betUpd := r.maybeAdjustBotBetLocked(i, nowMs, hasBoss, bossExposed, urgent); betUpd != nil {
			out.seatUpdates = append(out.seatUpdates, betUpd)
			brain.phase = botPhaseAdjust
			brain.phaseUntilMs = nowMs + uint64(280+r.rng.Intn(350))
			brain.nextActionMs = brain.phaseUntilMs
			continue
		} else if absInt64(sr.coins-brain.lastSyncedCoins) >= int64(maxU32(150, sr.cannonBet*20)) {
			brain.lastSyncedCoins = sr.coins
			out.seatUpdates = append(out.seatUpdates, &fishingpb.FishingSeatUpdate{
				RoomId: r.id, SeatIndex: i, Occupied: true, Seat: sr.toProto(i), ServerTimeMs: nowMs,
			})
		}

		if len(r.fishes) == 0 || visTotal == 0 {
			brain.phase = botPhaseIdle
			continue
		}

		// H. Human-like FSM phase transitions (Idle <-> Burst <-> Frenzy <-> Adjust).
		cadenceMult, _ := r.computeRubberBandLocked(i)
		feverActive := sr.feverUntilMs > nowMs
		highHype := feverActive || bossExposed || urgent || nowMs < brain.commandFocusBossUntilMs

		if highHype && brain.phase == botPhaseIdle && nowMs >= brain.nextActionMs {
			brain.phase = botPhaseFrenzy
			brain.phaseUntilMs = nowMs + uint64(2500+r.rng.Intn(2500))
		}

		if nowMs < brain.nextActionMs {
			continue
		}

		switch brain.phase {
		case botPhaseIdle, botPhaseAdjust:
			if nowMs < brain.phaseUntilMs {
				continue
			}
			if highHype {
				brain.phase = botPhaseFrenzy
				brain.phaseUntilMs = nowMs + uint64(2200+r.rng.Intn(2400))
			} else {
				brain.phase = botPhaseBurst
				switch brain.archetype {
				case botStyleBossHunter:
					brain.shotsLeftInBurst = 5 + r.rng.Intn(7) // 5..11
				default:
					brain.shotsLeftInBurst = 3 + r.rng.Intn(6) // 3..8
				}
			}
		case botPhaseFrenzy:
			if nowMs >= brain.phaseUntilMs && !highHype {
				brain.phase = botPhaseIdle
				idleMs := uint64(float64(380+r.rng.Intn(720)) * brain.cadenceScale * cadenceMult)
				brain.phaseUntilMs = nowMs + idleMs
				brain.nextActionMs = brain.phaseUntilMs
				continue
			}
		case botPhaseBurst:
			if brain.shotsLeftInBurst <= 0 {
				brain.phase = botPhaseIdle
				idleBase := 450 + r.rng.Intn(1150) // Natural human breathing pause 0.45s..1.6s
				if hasBoss {
					idleBase = 260 + r.rng.Intn(520)
				}
				idleMs := uint64(float64(idleBase) * brain.cadenceScale * cadenceMult)
				brain.phaseUntilMs = nowMs + idleMs
				brain.nextActionMs = brain.phaseUntilMs
				continue
			}
		}

		// I. Pick target via persona utility scoring & check target-switch reaction pause.
		targetFish, _, _, dist := r.pickBotTargetLocked(i, brain, nowMs, false)
		if targetFish == nil {
			brain.phase = botPhaseIdle
			brain.phaseUntilMs = nowMs + 400
			brain.nextActionMs = brain.phaseUntilMs
			continue
		}
		if brain.targetFishID != 0 && brain.targetFishID != targetFish.info.FishId && brain.phase == botPhaseBurst {
			// Brief human glance / re-aim hesitation when switching targets.
			brain.targetFishID = targetFish.info.FishId
			brain.targetMissStreak = 0
			brain.phase = botPhaseAdjust
			brain.phaseUntilMs = nowMs + uint64(220+r.rng.Intn(340))
			brain.nextActionMs = brain.phaseUntilMs
			continue
		}
		brain.targetFishID = targetFish.info.FishId

		// J. Compute real Bezier lead aim + human hand jitter + barrel angular turn cap!
		sx, sy := botSeatStageCoords[i][0], botSeatStageCoords[i][1]
		flightMs := uint64(dist / BotBulletSpeedPerMs)
		if flightMs < 140 {
			flightMs = 140
		} else if flightMs > 1350 {
			flightMs = 1350
		}
		px, py, _, _ := evalFishPosition(targetFish.info, nowMs+flightMs, r.frozenUntilMs)
		desiredDeg := math.Atan2(py-sy, px-sx) * 180.0 / math.Pi
		// Triangular jitter centered at 0 deg (natural hand imperfection)
		jitter := (r.rng.Float64() + r.rng.Float64() - 1.0) * brain.jitterDeg
		aimTargetDeg := normalizeAngleDeg(desiredDeg + jitter)

		// Enforce realistic turret angular velocity (no 150-degree single-frame teleport!)
		curDeg := float64(sr.aimAngleDeg)
		delta := angleDeltaDeg(curDeg, aimTargetDeg)
		maxTurn := brain.turnDegPerSec * (float64(dtMs) / 1000.0)
		if maxTurn < 28 {
			maxTurn = 28
		}
		if math.Abs(delta) > maxTurn {
			if delta > 0 {
				sr.aimAngleDeg = float32(normalizeAngleDeg(curDeg + maxTurn))
			} else {
				sr.aimAngleDeg = float32(normalizeAngleDeg(curDeg - maxTurn))
			}
			// If barrel is still far off-target (> 24°), keep turning before pulling trigger!
			if math.Abs(delta)-maxTurn > 24 {
				brain.nextActionMs = nowMs + 150
				continue
			}
		} else {
			sr.aimAngleDeg = float32(aimTargetDeg)
		}

		// K. Fire shot (with natural small chance of an unguided spray/miss shot that ricochets!).
		isStrayShot := !targetFish.species.IsBoss && r.rng.Float64() < brain.missShotProb
		fireTargetID := targetFish.info.FishId
		fireAngle := sr.aimAngleDeg
		if isStrayShot {
			fireTargetID = 0
			off := 6.0 + r.rng.Float64()*8.0
			if r.rng.Intn(2) == 0 {
				off = -off
			}
			fireAngle = float32(normalizeAngleDeg(float64(fireAngle) + off))
			sr.aimAngleDeg = fireAngle
		}

		sr.coins -= int64(sr.cannonBet)
		sr.coinsSpent += int64(sr.cannonBet)
		sr.shotsFired++
		sr.lastFireMs = nowMs
		r.nextBulletID++
		bid := r.nextBulletID
		out.fires = append(out.fires, &fishingpb.FishingFireBroadcast{
			RoomId:         r.id,
			SeatIndex:      i,
			PlayerId:       sr.playerID,
			BulletId:       bid,
			CannonId:       sr.cannonID,
			CannonBet:      sr.cannonBet,
			AimAngleDeg:    fireAngle,
			TargetFishId:   fireTargetID,
			RemainingCoins: sr.coins,
			FeverActive:    feverActive,
			ServerTimeMs:   nowMs,
		})

		if !isStrayShot {
			if ev := r.addCoopResonanceLocked(i, 3, nowMs); ev != nil {
				out.emotes = append(out.emotes, ev)
			}
			r.botHits = append(r.botHits, pendingBotHit{
				seatIndex: i,
				playerID:  sr.playerID,
				bulletID:  bid,
				fishID:    targetFish.info.FishId,
				bet:       sr.cannonBet,
				powerPct:  sr.cannonPowerPct,
				fever:     feverActive,
				hitAtMs:   nowMs + flightMs,
			})
		}

		// Schedule next shot with jittered human cadence.
		if brain.phase == botPhaseBurst {
			brain.shotsLeftInBurst--
		}
		var baseInterval float64
		if feverActive {
			baseInterval = float64(85 + r.rng.Intn(55))
		} else if brain.phase == botPhaseFrenzy {
			baseInterval = float64(130 + r.rng.Intn(95))
		} else {
			baseInterval = float64(165 + r.rng.Intn(145))
		}
		nextMs := uint64(baseInterval * brain.cadenceScale * cadenceMult)
		if nextMs < MinFireIntervalMs {
			nextMs = MinFireIntervalMs
		}
		brain.nextActionMs = nowMs + nextMs
	}

	return out
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func (m *Manager) broadcastBotOutput(targets []Sender, out botTickOutput) {
	if len(targets) == 0 {
		return
	}
	for _, su := range out.seatUpdates {
		broadcast(targets, su)
	}
	if out.bondUpdate != nil {
		broadcast(targets, out.bondUpdate)
	}
	for _, sk := range out.skills {
		broadcast(targets, sk)
	}
	for _, sp := range out.extraSpawns {
		broadcast(targets, sp)
	}
	for _, f := range out.fires {
		broadcast(targets, f)
	}
	for _, sf := range out.swordFires {
		broadcast(targets, sf)
	}
	for _, c := range out.captures {
		broadcast(targets, c)
	}
	for _, sr := range out.swordReadies {
		broadcast(targets, sr)
	}
	for _, sb := range out.swordBursts {
		broadcast(targets, sb)
	}
	for _, e := range out.emotes {
		broadcast(targets, e)
	}
	if out.raceUpdate != nil {
		broadcast(targets, out.raceUpdate)
	}
	if out.tournamentUpdate != nil {
		broadcast(targets, out.tournamentUpdate)
	}
	if out.rotationUpdate != nil {
		broadcast(targets, out.rotationUpdate)
	}
}

func (m *Manager) botLoop() {
	ticker := time.NewTicker(BotTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.tickBotsAllRooms()
		}
	}
}

func (m *Manager) tickBotsAllRooms() {
	if m.Deterministic {
		return
	}
	nowMs := m.nowMs()
	m.mu.Lock()
	rooms := make([]*Room, 0, len(m.rooms))
	for _, r := range m.rooms {
		rooms = append(rooms, r)
	}
	m.mu.Unlock()

	for _, r := range rooms {
		r.mu.Lock()
		seatUpds, bondUpd := r.reconcileBotsLocked(nowMs, false)
		out := r.tickBotsStepLocked(nowMs, false, m)
		if len(seatUpds) > 0 {
			out.seatUpdates = append(seatUpds, out.seatUpdates...)
		}
		if bondUpd != nil {
			out.bondUpdate = bondUpd
		}
		targets := r.allSendersLocked()
		r.mu.Unlock()
		m.broadcastBotOutput(targets, out)
		m.maybeDispatchSlowBrainAsync(r, nowMs)
	}
}

// EnsureTableBotsNow reconciles AI companion seats for roomID immediately (used by tests & solo-room fill).
func (m *Manager) EnsureTableBotsNow(roomID uint64) []*fishingpb.FishingSeatUpdate {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seatUpds, bondUpd := r.reconcileBotsLocked(nowMs, true)
	targets := r.allSendersLocked()
	r.mu.Unlock()
	for _, su := range seatUpds {
		broadcast(targets, su)
	}
	if bondUpd != nil {
		broadcast(targets, bondUpd)
	}
	return seatUpds
}

// TickBotsNow runs one AI companion combat tick immediately for roomID (used by tests).
func (m *Manager) TickBotsNow(roomID uint64) int {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return 0
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	out := r.tickBotsStepLocked(nowMs, m.Deterministic, m)
	targets := r.allSendersLocked()
	r.mu.Unlock()
	m.broadcastBotOutput(targets, out)
	return len(out.fires)
}

// CreditLiveSeatCoins credits coins directly to an active online human seat (e.g. after daily relief claim).
func (m *Manager) CreditLiveSeatCoins(playerID uint64, deltaCoins int64) bool {
	if playerID == 0 || deltaCoins <= 0 {
		return false
	}
	m.mu.Lock()
	rooms := make([]*Room, 0, len(m.rooms))
	for _, r := range m.rooms {
		rooms = append(rooms, r)
	}
	m.mu.Unlock()

	nowMs := m.nowMs()
	for _, r := range rooms {
		r.mu.Lock()
		if r.tournament != nil {
			r.mu.Unlock()
			continue
		}
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && !r.seats[i].isBot && r.seats[i].playerID == playerID {
				r.seats[i].coins += deltaCoins
				r.seats[i].initialCoins += deltaCoins
				r.seats[i].walletSynced += deltaCoins // already credited to the store wallet by the caller
				upd := &fishingpb.FishingSeatUpdate{
					RoomId:       r.id,
					SeatIndex:    i,
					Occupied:     true,
					Seat:         r.seats[i].toProto(i),
					ServerTimeMs: nowMs,
				}
				targets := r.allSendersLocked()
				r.mu.Unlock()
				broadcast(targets, upd)
				return true
			}
		}
		r.mu.Unlock()
	}
	return false
}
