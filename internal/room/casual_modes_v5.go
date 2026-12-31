package room

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	fishingpb "buyu_fishing/pb"
)

// Open proto3 FishSpecialTag extensions (wire-compatible int32 varints, zero breaking schema changes).
const (
	FishSpecialSameSpeciesNet = fishingpb.FishSpecialTag(5) // 一网打尽 / 大三元组合圈鱼
	FishSpecialLaserCrate     = fishingpb.FishSpecialTag(6) // 青龙蓄能激光炮免费超武箱
	FishSpecialVortexCrab     = fishingpb.FishSpecialTag(7) // 玄涡黑洞蟹（吸聚周边鱼群爆破）

	MaxRoguePerksPerTable   = 3
	RogueOfferDurationMs    = uint64(18000)
	BonusEggCooldownMs      = uint64(45000)
	LaserCorridorHalfWidth  = 155.0
	VortexCaptureRadius     = 430.0
	MaxLaserSweepTargets    = 8
	MaxVortexSweepTargets   = 6
	MaxSameSpeciesNetSweep  = 8
)

// RoguePerkSpec describes a 100% free, zero-grind, in-table-only temporary perk (cleared upon leaving table).
type RoguePerkSpec struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Tag   string `json:"tag"`
	Desc  string `json:"desc"`
}

var RoguePerkCatalog = []RoguePerkSpec{
	{
		ID:    "ricochet_plus",
		Title: "连环折跃",
		Tag:   "清屏扩散",
		Desc:  "紫电/灵爆/漩涡清屏上限 +1 条，爆金节奏更顺畅",
	},
	{
		ID:    "fever_surge",
		Title: "仙气狂涌",
		Tag:   "极速狂暴",
		Desc:  "捕鱼仙气蓄力 +35%，狂暴持续额外延长 2.5 秒",
	},
	{
		ID:    "skill_frugal",
		Title: "妙法省灵",
		Tag:   "省币仙法",
		Desc:  "主动仙法灵币消耗 -25%（不与减耗叠至零费，局内专享）",
	},
	{
		ID:    "boss_breaker",
		Title: "斩龙破甲",
		Tag:   "首领特攻",
		Desc:  "对海域 Boss 伤害 +22%，破绽期连击更畅快",
	},
	{
		ID:    "lucky_shower",
		Title: "吉星撒福",
		Tag:   "碎片福利",
		Desc:  "每累计捕获 6 条鱼额外 +15 仙气并赠 1 枚免费灵玉碎片",
	},
	{
		ID:    "net_magnet",
		Title: "灵网聚财",
		Tag:   "超武增幅",
		Desc:  "一网打尽/黑洞漩涡/青龙激光免费超武收益 +15%（受公平总闸护航）",
	},
}

func FindRoguePerk(id string) (RoguePerkSpec, bool) {
	for _, p := range RoguePerkCatalog {
		if p.ID == id {
			return p, true
		}
	}
	return RoguePerkSpec{}, false
}

// BonusEggGameState tracks the free 3-stage Dragon Palace Golden Egg mini-game (0 cost, cash-out anytime).
type bonusEggGameState struct {
	Active           bool
	Stage            int // 1..3
	Bet              uint32
	BaseCoins        int64
	AccumulatedCoins int64
	SourceLabel      string
	CreatedAtMs      uint64
}

type TableExtrasSnapshot struct {
	RoomID            uint64          `json:"room_id"`
	RoomCode          string          `json:"room_code"`
	PlayerID          uint64          `json:"player_id"`
	LaserReady        bool            `json:"laser_ready"`
	LaserBet          uint32          `json:"laser_bet"`
	ActiveRoguePerks  []RoguePerkSpec `json:"active_rogue_perks"`
	PendingRogueOffer []RoguePerkSpec `json:"pending_rogue_offer"`
	BonusEggActive    bool            `json:"bonus_egg_active"`
	BonusEggStage     int             `json:"bonus_egg_stage"`
	BonusEggCoins     int64           `json:"bonus_egg_coins"`
	BonusEggSource    string          `json:"bonus_egg_source"`
	CoopResonancePct  uint32          `json:"coop_resonance_pct"`
	CoopUltimateReady bool            `json:"coop_ultimate_ready"`
	TemplateCode      string          `json:"template_code,omitempty"`
	TemplateTitle     string          `json:"template_title,omitempty"`
	BlitzActive       bool            `json:"blitz_active"`
	BlitzEndsAtMs     uint64          `json:"blitz_ends_at_ms,omitempty"`
	BlitzTargetScore  int64           `json:"blitz_target_score,omitempty"`
	BlitzChallenger   string          `json:"blitz_challenger,omitempty"`
	SlowBrainStance   string          `json:"slow_brain_stance,omitempty"`
	SlowBrainTaunt    string          `json:"slow_brain_taunt,omitempty"`
	CompanionPetID    string          `json:"companion_pet_id,omitempty"`
}

type LaserFireResult struct {
	RoomID      uint64   `json:"room_id"`
	SeatIndex   uint32   `json:"seat_index"`
	AimAngleDeg float32  `json:"aim_angle_deg"`
	SweptCount  int      `json:"swept_count"`
	TotalCoins  int64    `json:"total_coins"`
	PlayerCoins int64    `json:"player_coins"`
	FishIDs     []uint64 `json:"fish_ids"`
}

type BonusEggActionResult struct {
	Action           string `json:"action"`
	EggIndex         int    `json:"egg_index"`
	Won              bool   `json:"won"`
	Stage            int    `json:"stage"`
	AccumulatedCoins int64  `json:"accumulated_coins"`
	FinalPayout      int64  `json:"final_payout"`
	PlayerCoins      int64  `json:"player_coins"`
	Finished         bool   `json:"finished"`
	Message          string `json:"message"`
}

func (s *seatRecord) hasRoguePerk(perkID string) bool {
	for _, id := range s.roguePerks {
		if id == perkID {
			return true
		}
	}
	return false
}

func (s *seatRecord) resetTableCasualExtras() {
	s.laserReady = false
	s.laserBet = 0
	s.roguePerks = nil
	s.pendingRogueOffer = nil
	s.rogueOfferExpiresMs = 0
	s.nextRogueMilestone = 10
	s.bonusGame = nil
}

func seatTurretStagePos(seatIdx uint32) (float64, float64) {
	switch seatIdx {
	case 0:
		return -460, -455
	case 1:
		return 460, -455
	case 2:
		return -460, 455
	default:
		return 460, 455
	}
}

func makeTableEventEmote(roomID uint64, seatIdx uint32, playerID uint64, displayName, eventID string, payload any, nowMs uint64) *fishingpb.FishingEmoteBroadcast {
	raw, _ := json.Marshal(payload)
	return &fishingpb.FishingEmoteBroadcast{
		RoomId:       roomID,
		SeatIndex:    seatIdx,
		PlayerId:     playerID,
		DisplayName:  displayName,
		EmoteId:      eventID,
		Text:         string(raw),
		ServerTimeMs: nowMs,
	}
}

// maybeTriggerRogueOfferLocked offers 3 free distinct in-table perks at capture milestones (15 / 35 / 60) or Boss kills.
func (r *Room) maybeTriggerRogueOfferLocked(seatIdx uint32, forceOnBoss bool, nowMs uint64) *fishingpb.FishingEmoteBroadcast {
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.isBot || len(seat.roguePerks) >= MaxRoguePerksPerTable || len(seat.pendingRogueOffer) > 0 {
		return nil
	}
	if seat.nextRogueMilestone == 0 {
		seat.nextRogueMilestone = 10
	}
	if !forceOnBoss && seat.totalCaught < seat.nextRogueMilestone {
		return nil
	}
	switch len(seat.roguePerks) {
	case 0:
		seat.nextRogueMilestone = 24
	case 1:
		seat.nextRogueMilestone = 42
	default:
		seat.nextRogueMilestone = 999999
	}

	var pool []RoguePerkSpec
	for _, spec := range RoguePerkCatalog {
		if !seat.hasRoguePerk(spec.ID) {
			pool = append(pool, spec)
		}
	}
	if len(pool) == 0 {
		return nil
	}
	r.rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	if len(pool) > 3 {
		pool = pool[:3]
	}
	seat.pendingRogueOffer = make([]string, len(pool))
	for i, sp := range pool {
		seat.pendingRogueOffer[i] = sp.ID
	}
	seat.rogueOfferExpiresMs = nowMs + RogueOfferDurationMs
	return makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:rogue_offer", map[string]any{
		"player_id":  seat.playerID,
		"options":    pool,
		"expires_ms": seat.rogueOfferExpiresMs,
	}, nowMs)
}

// maybeStartBonusEggLocked opens the free 3-stage Golden Egg mini-game (0 cost, cash-out anytime, 40% consolation floor).
func (r *Room) maybeStartBonusEggLocked(seatIdx uint32, bet uint32, sourceLabel string, nowMs uint64) *fishingpb.FishingEmoteBroadcast {
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.isBot {
		return nil
	}
	if seat.bonusGame != nil && seat.bonusGame.Active {
		return nil
	}
	if seat.lastBonusEggMs > 0 && nowMs < seat.lastBonusEggMs+BonusEggCooldownMs {
		return nil
	}
	if bet < 1 {
		bet = maxU32(1, seat.cannonBet)
	}
	// Bounded free celebration prize scaled cleanly to the triggering bet (never exploits bet-switching)
	baseCoins := int64(bet) * int64(10+r.rng.Intn(7))
	if baseCoins < 12 {
		baseCoins = 12
	}
	seat.lastBonusEggMs = nowMs
	seat.bonusGame = &bonusEggGameState{
		Active:           true,
		Stage:            1,
		Bet:              bet,
		BaseCoins:        baseCoins,
		AccumulatedCoins: 0,
		SourceLabel:      sourceLabel,
		CreatedAtMs:      nowMs,
	}
	return makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:bonus_egg_start", map[string]any{
		"player_id":  seat.playerID,
		"source":     sourceLabel,
		"base_coins": baseCoins,
		"stage":      1,
	}, nowMs)
}

// tickCasualExtrasLocked auto-picks expired rogue offers so AFK/auto-fire players never get stuck.
func (r *Room) tickCasualExtrasLocked(nowMs uint64) []*fishingpb.FishingEmoteBroadcast {
	var events []*fishingpb.FishingEmoteBroadcast
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		seat := &r.seats[i]
		if !seat.occupied || seat.isBot {
			continue
		}
		if len(seat.pendingRogueOffer) > 0 && nowMs >= seat.rogueOfferExpiresMs {
			chosen := seat.pendingRogueOffer[0]
			seat.pendingRogueOffer = nil
			seat.rogueOfferExpiresMs = 0
			if !seat.hasRoguePerk(chosen) && len(seat.roguePerks) < MaxRoguePerksPerTable {
				seat.roguePerks = append(seat.roguePerks, chosen)
				if spec, ok := FindRoguePerk(chosen); ok {
					events = append(events, makeTableEventEmote(r.id, i, seat.playerID, seat.displayName, "event:rogue_applied", map[string]any{
						"player_id":    seat.playerID,
						"perk_id":      spec.ID,
						"title":        spec.Title,
						"active_perks": seat.roguePerks,
						"auto_picked":  true,
					}, nowMs))
				}
			}
		}
	}
	return events
}

// findPlayerSeatLocked locates an occupied room and seat for playerID (optionally restricted to roomID).
func (m *Manager) findPlayerRoom(roomID, playerID uint64) (*Room, uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if roomID != 0 {
		r, ok := m.rooms[roomID]
		if !ok {
			return nil, 0, errors.New("room not found")
		}
		r.mu.Lock()
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && r.seats[i].playerID == playerID {
				r.mu.Unlock()
				return r, i, nil
			}
		}
		r.mu.Unlock()
		return nil, 0, errors.New("player not seated in room")
	}
	for _, r := range m.rooms {
		r.mu.Lock()
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && r.seats[i].playerID == playerID {
				r.mu.Unlock()
				return r, i, nil
			}
		}
		r.mu.Unlock()
	}
	return nil, 0, errors.New("player not seated in any active room")
}

// GetTableExtras returns the seated player's current free v5 casual state (laser, rogue perks, bonus egg).
func (m *Manager) GetTableExtras(roomID, playerID uint64) (TableExtrasSnapshot, error) {
	r, seatIdx, err := m.findPlayerRoom(roomID, playerID)
	if err != nil {
		return TableExtrasSnapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	seat := &r.seats[seatIdx]
	out := TableExtrasSnapshot{
		RoomID:            r.id,
		RoomCode:          r.roomCode,
		PlayerID:          playerID,
		LaserReady:        seat.laserReady,
		LaserBet:          seat.laserBet,
		CoopResonancePct:  r.coopResonancePct,
		CoopUltimateReady: r.coopResonancePct >= CoopResonanceMax,
	}
	if r.workshopTemplate != nil {
		out.TemplateCode = r.workshopTemplate.Code
		out.TemplateTitle = r.workshopTemplate.Title
	}
	if r.blitz != nil && !r.blitz.Settled {
		out.BlitzActive = true
		out.BlitzEndsAtMs = r.blitz.EndsAtMs
		out.BlitzTargetScore = r.blitz.TargetScore
		out.BlitzChallenger = r.blitz.ChallengerName
	}
	if r.activeMacro != nil && m.nowMs() < r.activeMacro.ExpiresAtMs {
		out.SlowBrainStance = r.activeMacro.Stance
		out.SlowBrainTaunt = r.activeMacro.TauntLine
	}
	if m.store != nil {
		out.CompanionPetID = m.store.GetEquippedCompanionPet(playerID)
	}
	for _, id := range seat.roguePerks {
		if sp, ok := FindRoguePerk(id); ok {
			out.ActiveRoguePerks = append(out.ActiveRoguePerks, sp)
		}
	}
	for _, id := range seat.pendingRogueOffer {
		if sp, ok := FindRoguePerk(id); ok {
			out.PendingRogueOffer = append(out.PendingRogueOffer, sp)
		}
	}
	if seat.bonusGame != nil && seat.bonusGame.Active {
		out.BonusEggActive = true
		out.BonusEggStage = seat.bonusGame.Stage
		out.BonusEggCoins = seat.bonusGame.AccumulatedCoins
		out.BonusEggSource = seat.bonusGame.SourceLabel
	}
	return out, nil
}

// GrantLaserNow grants a free Azure Dragon Laser super-weapon (used by FishSpecialLaserCrate & tests).
func (m *Manager) GrantLaserNow(roomID uint64, seatIdx uint32, bet uint32) {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok || seatIdx >= MaxSeatsPerRoom {
		return
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return
	}
	if bet < 1 {
		bet = maxU32(1, seat.cannonBet)
	}
	seat.laserReady = true
	seat.laserBet = bet
	ev := makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:laser_ready", map[string]any{
		"seat":      seatIdx,
		"player_id": seat.playerID,
		"bet":       bet,
	}, nowMs)
	targets := r.allSendersLocked()
	r.mu.Unlock()
	broadcast(targets, ev)
}

// FireDragonLaser fires the seat's stored free Azure Dragon Laser along aimAngleDeg, sweeping fish in the ray corridor.
func (m *Manager) FireDragonLaser(roomID, playerID uint64, aimAngleDeg float32) (LaserFireResult, error) {
	r, seatIdx, err := m.findPlayerRoom(roomID, playerID)
	if err != nil {
		return LaserFireResult{}, err
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.playerID != playerID {
		r.mu.Unlock()
		return LaserFireResult{}, errors.New("seat changed")
	}
	if !seat.laserReady {
		r.mu.Unlock()
		return LaserFireResult{}, errors.New("尚未获得青龙蓄能激光炮，捕获激光箱鱼即可免费获取")
	}
	seat.laserReady = false
	bet := seat.laserBet
	if bet < 1 {
		bet = maxU32(1, seat.cannonBet)
	}
	seat.laserBet = 0
	seat.aimAngleDeg = aimAngleDeg

	ox, oy := seatTurretStagePos(seatIdx)
	rad := float64(aimAngleDeg) * math.Pi / 180.0
	dx, dy := math.Cos(rad), math.Sin(rad)

	type candidate struct {
		fid  uint64
		f    *fishRecord
		dist float64
	}
	var cands []candidate
	for fid, f := range r.fishes {
		fx, fy, _, onScreen := evalFishPosition(f.info, nowMs, r.frozenUntilMs)
		if !onScreen && !m.Deterministic {
			continue
		}
		vx, vy := fx-ox, fy-oy
		proj := vx*dx + vy*dy
		if proj < -80 {
			continue
		}
		perp := math.Abs(vx*dy - vy*dx)
		if perp <= r.weaponRange(LaserCorridorHalfWidth) || m.Deterministic {
			cands = append(cands, candidate{fid: fid, f: f, dist: math.Max(0, proj)})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].dist < cands[j].dist })

	maxSweep := MaxLaserSweepTargets
	if seat.hasRoguePerk("ricochet_plus") {
		maxSweep++
	}
	// Hard cap total free laser payout to prevent runaway inflation while still feeling epic
	maxPayoutCap := int64(bet) * 65
	if seat.hasRoguePerk("net_magnet") {
		maxPayoutCap = maxPayoutCap * 115 / 100
	}

	var totalCoins int64
	var sweptIDs []uint64
	var captures []*fishingpb.FishingCaptureBroadcast
	type catchRec struct {
		spIdx  uint32
		actor  string
		reward int64
	}
	var caught []catchRec

	swept := 0
	for _, c := range cands {
		if c.f.species.IsBoss {
			if c.f.info.CurHp > 1 {
				chip := bet * 30
				if seat.hasRoguePerk("boss_breaker") {
					chip = chip * 122 / 100
				}
				if chip >= c.f.info.CurHp {
					chip = c.f.info.CurHp - 1
				}
				if c.f.bossDamages == nil {
					c.f.bossDamages = make(map[uint64]uint32)
				}
				c.f.bossDamages[seat.playerID] += chip
				c.f.info.CurHp -= chip
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
					FishId: c.fid, Captured: false, FishCurHp: c.f.info.CurHp, FishMaxHp: c.f.info.MaxHp,
					IsBoss: true, PlayerCoins: seat.coins, ServerTimeMs: nowMs,
				})
			}
			continue
		}
		if swept >= maxSweep {
			break
		}
		sub := int64(bet) * int64(c.f.species.Multiplier)
		if seat.hasRoguePerk("net_magnet") {
			sub = sub * 115 / 100
		}
		if totalCoins+sub > maxPayoutCap {
			if totalCoins >= maxPayoutCap {
				break
			}
			sub = maxPayoutCap - totalCoins
		}
		totalCoins += sub
		sweptIDs = append(sweptIDs, c.fid)
		seat.totalCaught++
		if seat.catches == nil {
			seat.catches = make(map[uint32]*catchBucket)
		}
		b, ok := seat.catches[c.f.species.Index]
		if !ok {
			b = &catchBucket{actorID: c.f.species.ActorID}
			seat.catches[c.f.species.Index] = b
		}
		b.count++
		b.totalCoins += sub
		caught = append(caught, catchRec{spIdx: c.f.species.Index, actor: c.f.species.ActorID, reward: sub})
		delete(r.fishes, c.fid)
		captures = append(captures, &fishingpb.FishingCaptureBroadcast{
			RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
			FishId: c.fid, Captured: true, RewardCoins: sub, PlayerCoins: seat.coins + totalCoins,
			ServerTimeMs: nowMs,
		})
		swept++
	}

	seat.coins += totalCoins
	seat.coinsWon += totalCoins
	finalCoins := seat.coins

	beamEv := makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:laser_beam", map[string]any{
		"seat":     seatIdx,
		"angle":    aimAngleDeg,
		"count":    len(sweptIDs),
		"coins":    totalCoins,
		"fish_ids": sweptIDs,
	}, nowMs)
	seatUpd := &fishingpb.FishingSeatUpdate{
		RoomId: r.id, SeatIndex: seatIdx, Occupied: true, Seat: seat.toProto(seatIdx), ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if m.store != nil && !r.usesPracticeChips() {
		for _, rec := range caught {
			m.store.RecordCapture(playerID, rec.spIdx, rec.actor, rec.reward, false, 0, 0)
		}
	}
	broadcast(targets, beamEv)
	for _, capMsg := range captures {
		broadcast(targets, capMsg)
	}
	broadcast(targets, seatUpd)

	return LaserFireResult{
		RoomID:      r.id,
		SeatIndex:   seatIdx,
		AimAngleDeg: aimAngleDeg,
		SweptCount:  len(sweptIDs),
		TotalCoins:  totalCoins,
		PlayerCoins: finalCoins,
		FishIDs:     sweptIDs,
	}, nil
}

// PickRoguePerk applies one of the 3 offered free in-table perks for the seated player.
func (m *Manager) PickRoguePerk(roomID, playerID uint64, perkID string) (RoguePerkSpec, []string, error) {
	r, seatIdx, err := m.findPlayerRoom(roomID, playerID)
	if err != nil {
		return RoguePerkSpec{}, nil, err
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.playerID != playerID {
		r.mu.Unlock()
		return RoguePerkSpec{}, nil, errors.New("seat changed")
	}
	if len(seat.pendingRogueOffer) == 0 {
		r.mu.Unlock()
		return RoguePerkSpec{}, nil, errors.New("当前没有待选的局内词条")
	}
	valid := false
	for _, cand := range seat.pendingRogueOffer {
		if cand == perkID {
			valid = true
			break
		}
	}
	if !valid {
		r.mu.Unlock()
		return RoguePerkSpec{}, nil, errors.New("所选词条不在本次三选一列表中")
	}
	spec, ok := FindRoguePerk(perkID)
	if !ok {
		r.mu.Unlock()
		return RoguePerkSpec{}, nil, errors.New("未知局内词条")
	}
	seat.pendingRogueOffer = nil
	seat.rogueOfferExpiresMs = 0
	if !seat.hasRoguePerk(perkID) && len(seat.roguePerks) < MaxRoguePerksPerTable {
		seat.roguePerks = append(seat.roguePerks, perkID)
	}
	activeCopy := append([]string(nil), seat.roguePerks...)
	ev := makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:rogue_applied", map[string]any{
		"player_id":    seat.playerID,
		"perk_id":      spec.ID,
		"title":        spec.Title,
		"active_perks": activeCopy,
	}, nowMs)
	targets := r.allSendersLocked()
	r.mu.Unlock()

	broadcast(targets, ev)
	return spec, activeCopy, nil
}

// ActBonusEggGame resolves one step of the free 3-stage Dragon Palace Golden Egg mini-game.
func (m *Manager) ActBonusEggGame(roomID, playerID uint64, action string, eggIndex int) (BonusEggActionResult, error) {
	r, seatIdx, err := m.findPlayerRoom(roomID, playerID)
	if err != nil {
		return BonusEggActionResult{}, err
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.playerID != playerID {
		r.mu.Unlock()
		return BonusEggActionResult{}, errors.New("seat changed")
	}
	bg := seat.bonusGame
	if bg == nil || !bg.Active {
		r.mu.Unlock()
		return BonusEggActionResult{}, errors.New("当前没有进行中的龙宫砸金蛋彩蛋")
	}

	res := BonusEggActionResult{Action: action, EggIndex: eggIndex}
	switch action {
	case "cash_out":
		payout := bg.AccumulatedCoins
		if payout <= 0 {
			payout = bg.BaseCoins
		}
		seat.coins += payout
		seat.coinsWon += payout
		bg.Active = false
		res.Won = true
		res.Stage = bg.Stage
		res.AccumulatedCoins = payout
		res.FinalPayout = payout
		res.PlayerCoins = seat.coins
		res.Finished = true
		res.Message = fmt.Sprintf("见好就收！稳稳带走 %d 灵币彩蛋大礼！", payout)
	case "pick_egg":
		if eggIndex < 0 || eggIndex > 2 {
			eggIndex = 0
		}
		if bg.Stage == 1 {
			// Stage 1 is 100% guaranteed win!
			bg.AccumulatedCoins = bg.BaseCoins
			bg.Stage = 2
			res.Won = true
			res.Stage = bg.Stage
			res.AccumulatedCoins = bg.AccumulatedCoins
			res.PlayerCoins = seat.coins
			res.Finished = false
			res.Message = fmt.Sprintf("首蛋必中 +%d 灵币！可「见好就收」或「再搏一层 (×2)」", bg.AccumulatedCoins)
		} else {
			// Stage 2 & Stage 3: 2/3 win chance; deterministic tests always win on eggIndex == 0
			won := m.Deterministic && eggIndex == 0
			if !m.Deterministic {
				won = r.rng.Intn(3) != 2 // 66.7% win rate
			}
			if won {
				if bg.Stage == 2 {
					bg.AccumulatedCoins *= 2
					bg.Stage = 3
					res.Won = true
					res.Stage = 3
					res.AccumulatedCoins = bg.AccumulatedCoins
					res.PlayerCoins = seat.coins
					res.Finished = false
					res.Message = fmt.Sprintf("鸿运翻倍！奖金升至 %d 灵币，冲刺终极 ×3 或见好就收！", bg.AccumulatedCoins)
				} else {
					bg.AccumulatedCoins = bg.BaseCoins * 5
					payout := bg.AccumulatedCoins
					seat.coins += payout
					seat.coinsWon += payout
					bg.Active = false
					res.Won = true
					res.Stage = 3
					res.AccumulatedCoins = payout
					res.FinalPayout = payout
					res.PlayerCoins = seat.coins
					res.Finished = true
					res.Message = fmt.Sprintf("三连通关龙宫金蛋！豪取 %d 灵币终极大奖！", payout)
				}
			} else {
				// Never leave empty-handed: guaranteed 40% consolation floor!
				floor := bg.BaseCoins * 40 / 100
				if floor < 10 {
					floor = 10
				}
				seat.coins += floor
				seat.coinsWon += floor
				bg.Active = false
				res.Won = false
				res.Stage = bg.Stage
				res.AccumulatedCoins = floor
				res.FinalPayout = floor
				res.PlayerCoins = seat.coins
				res.Finished = true
				res.Message = fmt.Sprintf("金蛋化雾，龙宫保底回礼 +%d 灵币，绝不空手！", floor)
			}
		}
	default:
		r.mu.Unlock()
		return BonusEggActionResult{}, errors.New("unsupported action (use pick_egg or cash_out)")
	}

	var seatUpd *fishingpb.FishingSeatUpdate
	if res.Finished {
		seatUpd = &fishingpb.FishingSeatUpdate{
			RoomId: r.id, SeatIndex: seatIdx, Occupied: true, Seat: seat.toProto(seatIdx), ServerTimeMs: nowMs,
		}
	}
	ev := makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:bonus_egg_result", res, nowMs)
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if res.Finished && res.FinalPayout > 0 && m.store != nil && !r.usesPracticeChips() {
		m.store.RecordCapture(playerID, 0, "", res.FinalPayout, false, 1, 0)
	}
	broadcast(targets, ev)
	if seatUpd != nil {
		broadcast(targets, seatUpd)
	}
	return res, nil
}

// spawnChoreographedFormationLocked replaces the single sine-wave with 5 iconic arcade fish tides.
func (r *Room) spawnChoreographedFormationLocked(nowMs uint64, formationName string) *fishingpb.FishSpawnBatch {
	batch := &fishingpb.FishSpawnBatch{
		RoomId:        r.id,
		ServerTimeMs:  nowMs,
		FormationName: formationName,
	}
	addFish := func(sp FishSpecies, sx, sy, cx, cy, ex, ey float32, delayMs uint64, durMs uint32, tag fishingpb.FishSpecialTag, pathID uint32) {
		durMs = r.tideDuration(durMs)
		r.nextFishID++
		fid := r.nextFishID
		info := &fishingpb.FishEntityInfo{
			FishId:       fid,
			SpeciesIndex: sp.Index,
			ActorId:      sp.ActorID,
			PathId:       pathID,
			SpawnTimeMs:  nowMs + delayMs,
			DurationMs:   durMs,
			Multiplier:   sp.Multiplier,
			IsBoss:       false,
			MaxHp:        1,
			CurHp:        1,
			StartX:       sx,
			StartY:       sy,
			CtrlX:        cx,
			CtrlY:        cy,
			EndX:         ex,
			EndY:         ey,
			IsBounty:     r.activeBounty != nil && r.activeBounty.TargetSpeciesIdx == sp.Index,
			SpecialTag:   tag,
		}
		r.fishes[fid] = &fishRecord{
			info:      info,
			species:   sp,
			expiresAt: time.Now().Add(time.Duration(durMs+uint32(delayMs)+8000) * time.Millisecond),
		}
		batch.Fishes = append(batch.Fishes, info)
	}

	switch formationName {
	case "双龙戏珠":
		// 12 fishes crossing simultaneously from left & right in mirror double arcs
		for i := 0; i < 6; i++ {
			sp := SpeciesByIndex(r.seaCfg.MinSpecies + uint32((i*2)%6))
			if i == 5 {
				sp = SpeciesByIndex(r.seaCfg.MaxSpecies)
			}
			y := float32(-220 + i*88)
			delay := uint64(i * 280)
			addFish(sp, -1080, y, 0, -y*0.75, 1080, y, delay, 14500, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE, 200+uint32(i))
			addFish(sp, 1080, -y, 0, y*0.75, -1080, -y, delay, 14500, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE, 210+uint32(i))
		}
	case "锦鲤长河":
		// Golden Koi procession with 2 guaranteed Golden Lucky fishes & 1 Laser Crate
		koiIdx := uint32(19)
		if koiIdx < r.seaCfg.MinSpecies || koiIdx > r.seaCfg.MaxSpecies {
			koiIdx = r.seaCfg.MaxSpecies
		}
		for i := 0; i < 10; i++ {
			sp := SpeciesByIndex(r.seaCfg.MinSpecies + uint32(i%4))
			tag := fishingpb.FishSpecialTag_FISH_SPECIAL_NONE
			if i == 2 || i == 7 {
				sp = SpeciesByIndex(koiIdx)
				tag = fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY
			} else if i == 5 {
				tag = FishSpecialLaserCrate
			}
			y := float32(math.Sin(float64(i)*0.75) * 180.0)
			addFish(sp, -1080, y, 0, y+95, 1080, -y*0.5, uint64(i*300), 15500, tag, 300+uint32(i))
		}
	case "灵龟护阵":
		// Concentric lotus / turtle guard: big turtle in center escorted by ring + 1 Vortex Crab
		centerSp := SpeciesByIndex(r.seaCfg.MaxSpecies)
		addFish(centerSp, -1080, 0, 0, 20, 1080, 0, 400, 18000, FishSpecialVortexCrab, 400)
		escortSp := SpeciesByIndex(r.seaCfg.MinSpecies + 2)
		for i := 0; i < 8; i++ {
			ang := float64(i) * math.Pi / 4.0
			dy := float32(math.Sin(ang) * 190.0)
			delay := uint64(250 + int(math.Cos(ang)*220+220))
			addFish(escortSp, -1080, dy, 0, dy*0.9, 1080, dy, delay, 17500, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE, 401+uint32(i))
		}
	case "一网打尽潮":
		// Tight single-species convoy led by a guaranteed Same-Species Net Ring fish!
		midSpan := (r.seaCfg.MaxSpecies - r.seaCfg.MinSpecies) / 2
		shoalSp := SpeciesByIndex(r.seaCfg.MinSpecies + minU32(midSpan, 6))
		rows := []float32{-160, -80, 0, 80, 160, -120, -40, 40, 120}
		for i, y := range rows {
			tag := fishingpb.FishSpecialTag_FISH_SPECIAL_NONE
			if i == 2 {
				tag = FishSpecialSameSpeciesNet
			}
			addFish(shoalSp, -1080, y, 0, y*0.85, 1080, y, uint64((i/3)*380+i*120), 16000, tag, 500+uint32(i))
		}
	default:
		// 八卦灵阵 / 聚鱼灵阵: 10-fish sinusoidal Daoist arc with high-value vanguard & rearguard
		const count = 10
		for i := 0; i < count; i++ {
			var sp FishSpecies
			if i == 0 || i == count-1 {
				sp = SpeciesByIndex(r.seaCfg.MaxSpecies)
			} else {
				sp = SpeciesByIndex(r.seaCfg.MinSpecies + uint32(i%5))
			}
			tag := fishingpb.FishSpecialTag_FISH_SPECIAL_NONE
			if i == count/2 {
				tag = FishSpecialSameSpeciesNet
			}
			phase := float64(i) / float64(count) * math.Pi * 2.0
			yOff := float32(math.Sin(phase) * 220.0)
			addFish(sp, -1080, yOff, 0, -yOff*0.8, 1080, yOff, uint64(i*300), 15000, tag, 100+uint32(i))
		}
	}
	return batch
}

func minU32(a, b uint32) uint32 {
	if a < b {
		return a
	}
	return b
}
