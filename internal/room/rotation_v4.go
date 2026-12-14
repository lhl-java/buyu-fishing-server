package room

import (
	"fmt"
	"sort"

	"buyu_fishing/internal/player"
	fishingpb "buyu_fishing/pb"
)

const (
	CloneVoteDurationMs    = uint64(10000)
	PolarityFlipIntervalMs = uint64(30000)
	KoiEscortWaveMs        = uint64(30000)
	BossExposeDurationMs   = uint64(8000)
	MaxParryStreakStacks   = uint32(5)
)

type cloneVote struct {
	cannonID uint32
	skill    fishingpb.FishingSkillType
}

type rotationRoomState struct {
	weeklyTideAffix    fishingpb.WeeklyTideAffix
	mode               fishingpb.RotationMode
	battleSeed         uint64
	cloneVoting        bool
	cloneVoteEndsMs    uint64
	cloneVotes         map[uint64]cloneVote
	cloneCannonID      uint32
	cloneSkill         fishingpb.FishingSkillType
	activePolarity     uint32 // 1 = Yang (小鱼群2x), 2 = Yin (大鱼/Boss 2x)
	nextPolarityFlipMs uint64
	escortHP           uint32
	escortMaxHP        uint32
	escortWave         uint32
	nextEscortWaveMs   uint64
}

// splitMix64 matches xuanming's deterministic tie-breaking hash (zero player_id bias).
func splitMix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func (r *Room) initRotationLocked(nowMs uint64, mode fishingpb.RotationMode) {
	affix := fishingpb.WeeklyTideAffix(player.ResolveWeeklyTideAffix(nowMs))
	st := &rotationRoomState{
		weeklyTideAffix: affix,
		mode:            mode,
		battleSeed:      nowMs ^ (r.id * 0x9e3779b97f4a7c15),
		cloneVotes:      make(map[uint64]cloneVote),
	}
	switch mode {
	case fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY:
		st.cloneVoting = true
		st.cloneVoteEndsMs = nowMs + CloneVoteDurationMs
	case fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE:
		st.activePolarity = 1 // Start in Yang tide (small fish swarm 2x)
		st.nextPolarityFlipMs = nowMs + PolarityFlipIntervalMs
	case fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT:
		st.escortMaxHP = 100
		st.escortHP = 100
		st.escortWave = 1
		st.nextEscortWaveMs = nowMs + KoiEscortWaveMs
	}
	r.rotation = st
}

func (r *Room) weeklyAffixLocked() fishingpb.WeeklyTideAffix {
	if r.rotation == nil {
		return fishingpb.WeeklyTideAffix_TIDE_AFFIX_NONE
	}
	return r.rotation.weeklyTideAffix
}

func (r *Room) rotationModeLocked() fishingpb.RotationMode {
	if r.rotation == nil {
		return fishingpb.RotationMode_ROTATION_MODE_NONE
	}
	return r.rotation.mode
}

func (r *Room) activeBossExposeLocked(nowMs uint64) (uint32, uint64) {
	for _, f := range r.fishes {
		if f.species.IsBoss && f.info.CurHp > 0 && f.exposedPct > 0 && f.exposedUntilMs > nowMs {
			return f.exposedPct, f.exposedUntilMs
		}
	}
	return 0, 0
}

func (r *Room) buildRotationProtoLocked(nowMs uint64, mgr *Manager) *fishingpb.FishingRotationState {
	if r.rotation == nil {
		return nil
	}
	st := r.rotation
	tideSpec := player.FindWeeklyTideSpec(uint32(st.weeklyTideAffix))
	out := &fishingpb.FishingRotationState{
		Mode:            st.mode,
		WeeklyTideAffix: st.weeklyTideAffix,
		TideTitle:       tideSpec.Title,
		TideDesc:        tideSpec.PositiveDesc,
		CloneVoting:     st.cloneVoting,
		CloneVoteEndsMs: st.cloneVoteEndsMs,
		CloneCannonId:   st.cloneCannonID,
		CloneSkill:      st.cloneSkill,
		CloneVoteCount:  uint32(len(st.cloneVotes)),
		ActivePolarity:  st.activePolarity,
		EscortHp:        st.escortHP,
		EscortMaxHp:     st.escortMaxHP,
		EscortWave:      st.escortWave,
	}
	if st.mode != fishingpb.RotationMode_ROTATION_MODE_NONE {
		modeSpec := player.FindRotationModeSpec(uint32(st.mode))
		out.ModeTitle = modeSpec.Title
		switch st.mode {
		case fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY:
			out.NextPhaseAtMs = st.cloneVoteEndsMs
			if st.cloneVoting {
				out.SummaryText = fmt.Sprintf("万炮同源暗投中（%d 票）· 选出本桌统一仙炮与急律仙法", len(st.cloneVotes))
			} else {
				cName := player.CannonNames[(maxU32(1, st.cloneCannonID)-1)%6]
				out.SummaryText = fmt.Sprintf("全桌同源：%s + %s（仙法耗费折半）", cName, skillDisplayName(st.cloneSkill))
			}
		case fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE:
			out.NextPhaseAtMs = st.nextPolarityFlipMs
			if st.activePolarity == 2 {
				out.SummaryText = "阴潮易势：大鱼/Boss 收益 2× 且穿甲 +25%"
			} else {
				out.SummaryText = "阳潮易势：小鱼群捕获与收益 2×"
			}
		case fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT:
			out.NextPhaseAtMs = st.nextEscortWaveMs
			out.SummaryText = fmt.Sprintf("招财金鲤护航 · 第 %d/3 波 · 护卫气血 %d/%d", st.escortWave, st.escortHP, st.escortMaxHP)
		case fishingpb.RotationMode_ROTATION_MODE_FACTION_LEYLINE:
			var s0, s1, s2 uint32
			if mgr != nil {
				s0 = mgr.factionLeylineScores[0].Load()
				s1 = mgr.factionLeylineScores[1].Load()
				s2 = mgr.factionLeylineScores[2].Load()
			}
			out.FactionLeylineScores = []uint32{s0, s1, s2}
			out.SummaryText = fmt.Sprintf("三界灵脉占领 · 三国 %d / 水浒 %d / 西游 %d", s0, s1, s2)
		}
	} else {
		out.SummaryText = fmt.Sprintf("%s：%s", tideSpec.Title, tideSpec.PositiveDesc)
	}
	return out
}

func skillDisplayName(sk fishingpb.FishingSkillType) string {
	switch sk {
	case fishingpb.FishingSkillType_SKILL_ICE:
		return "冰封"
	case fishingpb.FishingSkillType_SKILL_THUNDER:
		return "雷网"
	case fishingpb.FishingSkillType_SKILL_GATHER:
		return "聚鱼"
	case fishingpb.FishingSkillType_SKILL_TRACK:
		return "追踪"
	case fishingpb.FishingSkillType_SKILL_GUARD:
		return "护持"
	case fishingpb.FishingSkillType_SKILL_SURGE:
		return "激流"
	default:
		return "雷网"
	}
}

func maxU32(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

// HandleCloneVote records a seat's secret vote during Clone Frenzy's 10s prep window.
func (m *Manager) HandleCloneVote(r *Room, seatIdx uint32, req *fishingpb.FishingCloneVoteRequest) {
	if r == nil || req == nil {
		return
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	if r.rotation == nil || r.rotation.mode != fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY || !r.rotation.cloneVoting {
		r.mu.Unlock()
		return
	}
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return
	}
	cID := req.CannonId
	if cID < 1 || cID > 6 {
		cID = 1
	}
	sk := req.Skill
	if sk < fishingpb.FishingSkillType_SKILL_ICE || sk > fishingpb.FishingSkillType_SKILL_SURGE {
		sk = fishingpb.FishingSkillType_SKILL_THUNDER
	}
	r.rotation.cloneVotes[seat.playerID] = cloneVote{cannonID: cID, skill: sk}

	// Auto-finalize immediately if every online human seat has cast a vote!
	onlineHumans := 0
	votedHumans := 0
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied && !r.seats[i].isBot && r.seats[i].online {
			onlineHumans++
			if _, ok := r.rotation.cloneVotes[r.seats[i].playerID]; ok {
				votedHumans++
			}
		}
	}
	var seatUpds []*fishingpb.FishingSeatUpdate
	if onlineHumans > 0 && votedHumans >= onlineHumans {
		seatUpds = r.finalizeCloneVotesLocked(nowMs)
	}
	rotMsg := &fishingpb.FishingRotationBroadcast{
		RoomId:       r.id,
		Rotation:     r.buildRotationProtoLocked(nowMs, m),
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	for _, su := range seatUpds {
		broadcast(targets, su)
	}
	broadcast(targets, rotMsg)
}

func (r *Room) finalizeCloneVotesLocked(nowMs uint64) []*fishingpb.FishingSeatUpdate {
	st := r.rotation
	if st == nil || !st.cloneVoting {
		return nil
	}
	st.cloneVoting = false

	cannonCounts := make(map[uint32]int)
	skillCounts := make(map[fishingpb.FishingSkillType]int)
	for _, v := range st.cloneVotes {
		cannonCounts[v.cannonID]++
		skillCounts[v.skill]++
	}

	// Deterministic vote count DESC -> SplitMix64(battleSeed ^ id) ASC (zero player_id bias)
	winCannon := uint32(1 + splitMix64(st.battleSeed^0xC10E01)%6)
	if len(cannonCounts) > 0 {
		cands := make([]uint32, 0, len(cannonCounts))
		for cid := range cannonCounts {
			cands = append(cands, cid)
		}
		sort.Slice(cands, func(i, j int) bool {
			if cannonCounts[cands[i]] != cannonCounts[cands[j]] {
				return cannonCounts[cands[i]] > cannonCounts[cands[j]]
			}
			hi := splitMix64(st.battleSeed ^ 0xC10E02 ^ uint64(cands[i]))
			hj := splitMix64(st.battleSeed ^ 0xC10E02 ^ uint64(cands[j]))
			if hi != hj {
				return hi < hj
			}
			return cands[i] < cands[j]
		})
		winCannon = cands[0]
	}

	winSkill := fishingpb.FishingSkillType(1 + splitMix64(st.battleSeed^0xC10E03)%6)
	if len(skillCounts) > 0 {
		cands := make([]fishingpb.FishingSkillType, 0, len(skillCounts))
		for sk := range skillCounts {
			cands = append(cands, sk)
		}
		sort.Slice(cands, func(i, j int) bool {
			if skillCounts[cands[i]] != skillCounts[cands[j]] {
				return skillCounts[cands[i]] > skillCounts[cands[j]]
			}
			hi := splitMix64(st.battleSeed ^ 0xC10E04 ^ uint64(cands[i]))
			hj := splitMix64(st.battleSeed ^ 0xC10E04 ^ uint64(cands[j]))
			if hi != hj {
				return hi < hj
			}
			return cands[i] < cands[j]
		})
		winSkill = cands[0]
	}

	st.cloneCannonID = winCannon
	st.cloneSkill = winSkill

	// Mirror the winning cannon onto every occupied seat while keeping all cosmetics intact!
	var seatUpds []*fishingpb.FishingSeatUpdate
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if !r.seats[i].occupied {
			continue
		}
		r.seats[i].cannonID = winCannon
		seatUpds = append(seatUpds, &fishingpb.FishingSeatUpdate{
			RoomId:       r.id,
			SeatIndex:    i,
			Occupied:     true,
			Seat:         r.seats[i].toProto(i),
			ServerTimeMs: nowMs,
		})
	}
	return seatUpds
}

func (r *Room) tickRotationLocked(nowMs uint64, mgr *Manager) (*fishingpb.FishingRotationBroadcast, []*fishingpb.FishingSeatUpdate) {
	if r.rotation == nil || r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_NONE {
		return nil, nil
	}
	st := r.rotation
	switch st.mode {
	case fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY:
		if st.cloneVoting && nowMs >= st.cloneVoteEndsMs {
			seatUpds := r.finalizeCloneVotesLocked(nowMs)
			return &fishingpb.FishingRotationBroadcast{
				RoomId:       r.id,
				Rotation:     r.buildRotationProtoLocked(nowMs, mgr),
				ServerTimeMs: nowMs,
			}, seatUpds
		}
	case fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE:
		if nowMs >= st.nextPolarityFlipMs {
			if st.activePolarity == 1 {
				st.activePolarity = 2
			} else {
				st.activePolarity = 1
			}
			st.nextPolarityFlipMs = nowMs + PolarityFlipIntervalMs
			return &fishingpb.FishingRotationBroadcast{
				RoomId:       r.id,
				Rotation:     r.buildRotationProtoLocked(nowMs, mgr),
				ServerTimeMs: nowMs,
			}, nil
		}
	case fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT:
		if nowMs >= st.nextEscortWaveMs {
			var seatUpds []*fishingpb.FishingSeatUpdate
			if st.escortHP > 0 {
				// Co-op wave clear bonus for every seated player!
				waveBonus := int64(r.seaCfg.DefaultBet) * 40 * int64(st.escortWave)
				for i := uint32(0); i < MaxSeatsPerRoom; i++ {
					s := &r.seats[i]
					// Only humans who are online and actually played this wave earn it (no AFK / offline farming).
					if !s.occupied || (!s.isBot && (!s.online || s.lastFireMs+KoiEscortWaveMs < nowMs)) {
						continue
					}
					r.seats[i].coins += waveBonus
					r.seats[i].coinsWon += waveBonus
					r.seats[i].shardsGained += 3
					seatUpds = append(seatUpds, &fishingpb.FishingSeatUpdate{
						RoomId:       r.id,
						SeatIndex:    i,
						Occupied:     true,
						Seat:         r.seats[i].toProto(i),
						ServerTimeMs: nowMs,
					})
				}
			}
			st.escortWave++
			if st.escortWave > 3 {
				st.escortWave = 1
				st.escortHP = st.escortMaxHP
			}
			st.nextEscortWaveMs = nowMs + KoiEscortWaveMs
			return &fishingpb.FishingRotationBroadcast{
				RoomId:       r.id,
				Rotation:     r.buildRotationProtoLocked(nowMs, mgr),
				ServerTimeMs: nowMs,
			}, seatUpds
		}
	}
	return nil, nil
}

func (m *Manager) recordFactionLeylinePoints(portraitIndex uint32, pts uint32) {
	if pts == 0 {
		return
	}
	switch factionForPortrait(portraitIndex) {
	case fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS:
		m.factionLeylineScores[0].Add(pts)
	case fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN:
		m.factionLeylineScores[1].Add(pts)
	case fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST:
		m.factionLeylineScores[2].Add(pts)
	default:
		// Default Harbor Dao Child portraits (0..5) contribute deterministically across the 3 factions so every player scores!
		m.factionLeylineScores[portraitIndex%3].Add(pts)
	}
}

// Smart tier/cannon-proximity score for AllocateSeat (lower is closer match; prefers rooms with real humans).
func (r *Room) matchProximityScoreLocked(playerCannonPower uint32) int {
	humans := 0
	var totalPower uint32
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied && !r.seats[i].isBot {
			humans++
			totalPower += r.seats[i].cannonPowerPct
		}
	}
	if humans == 0 {
		return 1000 // Prefer joining active human tables over empty/bot-only ones
	}
	avgPower := int(totalPower) / humans
	diff := avgPower - int(playerCannonPower)
	if diff < 0 {
		diff = -diff
	}
	return diff
}

// Explicit deterministic test helpers (mirroring SpawnBossNow / TriggerBossAttackNow).
func (m *Manager) SetRoomWeeklyAffixForTest(roomID uint64, affix fishingpb.WeeklyTideAffix) bool {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return false
	}
	r.mu.Lock()
	if r.rotation == nil {
		r.initRotationLocked(m.nowMs(), fishingpb.RotationMode_ROTATION_MODE_NONE)
	}
	r.rotation.weeklyTideAffix = affix
	r.mu.Unlock()
	return true
}

func (m *Manager) FinalizeCloneVoteNow(roomID uint64) *fishingpb.FishingRotationBroadcast {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seatUpds := r.finalizeCloneVotesLocked(nowMs)
	msg := &fishingpb.FishingRotationBroadcast{
		RoomId:       r.id,
		Rotation:     r.buildRotationProtoLocked(nowMs, m),
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()
	for _, su := range seatUpds {
		broadcast(targets, su)
	}
	broadcast(targets, msg)
	return msg
}

func (m *Manager) FlipPolarityNow(roomID uint64) *fishingpb.FishingRotationBroadcast {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	if r.rotation == nil || r.rotation.mode != fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE {
		r.mu.Unlock()
		return nil
	}
	if r.rotation.activePolarity == 1 {
		r.rotation.activePolarity = 2
	} else {
		r.rotation.activePolarity = 1
	}
	r.rotation.nextPolarityFlipMs = nowMs + PolarityFlipIntervalMs
	msg := &fishingpb.FishingRotationBroadcast{
		RoomId:       r.id,
		Rotation:     r.buildRotationProtoLocked(nowMs, m),
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()
	broadcast(targets, msg)
	return msg
}
