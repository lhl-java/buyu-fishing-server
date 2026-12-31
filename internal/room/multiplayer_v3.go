package room

import (
	"errors"
	"fmt"
	"time"

	"buyu_fishing/internal/player"
	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

const (
	SwordFlightDurationMs = uint32(5000)
	SwordMaxPierces       = 6
	SwordIDFlag           = uint64(1) << 60
	RedPacketTTLMs        = uint64(20000)
	RaceDurationMs        = uint64(60000)
)

type swordRecord struct {
	swordID    uint64
	seatIndex  uint32
	playerID   uint64
	bet        uint32
	powerPct   uint32
	pierceLeft int
	bursted    bool
	expiresAt  time.Time
}

type redPacketRecord struct {
	id             uint64
	senderPlayerID uint64
	senderName     string
	coins          int64
	expiresAtMs    uint64
	claimedBy      map[uint64]bool
	isCelebration  bool
}

type fortuneSliceSpec struct {
	label     string
	coinMult  int64
	shards    uint32
	feverMs   uint64
	weight    int
}

var fortuneWheelSlices = [8]fortuneSliceSpec{
	{label: "灵币 ×15", coinMult: 15, shards: 0, feverMs: 0, weight: 22},
	{label: "灵玉碎片 +15", coinMult: 8, shards: 15, feverMs: 0, weight: 16},
	{label: "灵币 ×30", coinMult: 30, shards: 0, feverMs: 0, weight: 18},
	{label: "狂暴 15 秒", coinMult: 10, shards: 0, feverMs: 15000, weight: 14},
	{label: "灵币 ×50", coinMult: 50, shards: 0, feverMs: 0, weight: 12},
	{label: "灵玉碎片 +25", coinMult: 12, shards: 25, feverMs: 0, weight: 8},
	{label: "灵币 ×80", coinMult: 80, shards: 5, feverMs: 0, weight: 6},
	{label: "新春鸿运 ×100", coinMult: 100, shards: 10, feverMs: 0, weight: 4},
}

func factionForPortrait(portraitIndex uint32) fishingpb.FactionBondType {
	switch portraitIndex {
	case HeroPortraitGuanYu, HeroPortraitZhugeLiang, HeroPortraitZhaoYun:
		return fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS
	case HeroPortraitLuZhishen, HeroPortraitLinChong, HeroPortraitWuSong:
		return fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN
	case HeroPortraitSunWukong, HeroPortraitZhuBajie, HeroPortraitNeZha:
		return fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST
	default:
		return fishingpb.FactionBondType_FACTION_BOND_NONE
	}
}

func bondMetadata(bt fishingpb.FactionBondType) (title string, bonusDesc string) {
	switch bt {
	case fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS:
		return "三国齐心", "全桌 Boss 伤害 +10% · 高倍鱼捕获 +8%"
	case fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN:
		return "梁山聚义", "全桌爆金收益 +10% · 灵盾反震 +20%"
	case fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST:
		return "齐天闹海", "仙法技能消耗 -20% · 捕获额外 +1 碎片"
	default:
		return "", ""
	}
}

func (r *Room) activeBondTypeLocked() fishingpb.FactionBondType {
	if r.activeBond == nil {
		return fishingpb.FactionBondType_FACTION_BOND_NONE
	}
	return r.activeBond.BondType
}

// recomputeBondLocked recalculates active Three-Realms faction bond (2+ seated teammates).
// Returns a broadcast message only when the active bond state changed.
func (r *Room) recomputeBondLocked(nowMs uint64) *fishingpb.FishingFactionBondUpdate {
	counts := map[fishingpb.FactionBondType]uint32{}
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if !r.seats[i].occupied || !r.seats[i].online {
			continue
		}
		f := factionForPortrait(r.seats[i].portraitIndex)
		if f != fishingpb.FactionBondType_FACTION_BOND_NONE {
			counts[f]++
		}
	}

	bestType := fishingpb.FactionBondType_FACTION_BOND_NONE
	var bestCount uint32
	order := []fishingpb.FactionBondType{
		fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS,
		fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN,
		fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST,
	}
	for _, bt := range order {
		if c := counts[bt]; c >= 2 && c > bestCount {
			bestType = bt
			bestCount = c
		}
	}

	prevType := fishingpb.FactionBondType_FACTION_BOND_NONE
	var prevCount uint32
	if r.activeBond != nil {
		prevType = r.activeBond.BondType
		prevCount = r.activeBond.MemberCount
	}
	if prevType == bestType && prevCount == bestCount {
		return nil
	}

	if bestType == fishingpb.FactionBondType_FACTION_BOND_NONE {
		r.activeBond = &fishingpb.FactionBondInfo{
			BondType: fishingpb.FactionBondType_FACTION_BOND_NONE,
		}
	} else {
		title, desc := bondMetadata(bestType)
		r.activeBond = &fishingpb.FactionBondInfo{
			BondType:    bestType,
			MemberCount: bestCount,
			Title:       title,
			BonusDesc:   desc,
		}
	}
	newlyActivated := bestType != fishingpb.FactionBondType_FACTION_BOND_NONE && (bestType != prevType || bestCount > prevCount)
	return &fishingpb.FishingFactionBondUpdate{
		RoomId:         r.id,
		Bond:           r.activeBond,
		NewlyActivated: newlyActivated,
		ServerTimeMs:   nowMs,
	}
}

// GrantSwordNow grants a free Guanhai Xianjian super weapon to seatIdx (used by sword-bearer fish & tests).
func (m *Manager) GrantSwordNow(roomID uint64, seatIdx uint32) *fishingpb.FishingSwordReadyNotify {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok || seatIdx >= MaxSeatsPerRoom {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return nil
	}
	seat.swordReady = true
	notify := &fishingpb.FishingSwordReadyNotify{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		PlayerId:     seat.playerID,
		DisplayName:  seat.displayName,
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()
	broadcast(targets, notify)
	return notify
}

// HandleFireSword fires the seat's stored free Guanhai Xianjian super weapon (5s ricochet flight).
func (m *Manager) HandleFireSword(r *Room, seatIdx uint32, req *fishingpb.FishingFireSwordRequest) *fishingpb.FishingErrorNotify {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 403, Message: "seat not occupied"}
	}
	if !seat.swordReady {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 4010, Message: "尚未获得贯海仙剑，捕获剑匣灵鱼即可免费获取"}
	}
	seat.swordReady = false
	seat.aimAngleDeg = req.AimAngleDeg
	r.nextSwordID++
	swordID := SwordIDFlag | r.nextSwordID
	if r.swords == nil {
		r.swords = make(map[uint64]*swordRecord)
	}
	r.swords[swordID] = &swordRecord{
		swordID:    swordID,
		seatIndex:  seatIdx,
		playerID:   seat.playerID,
		bet:        seat.cannonBet,
		powerPct:   seat.cannonPowerPct,
		pierceLeft: SwordMaxPierces,
		expiresAt:  time.Now().Add(10 * time.Second),
	}
	out := &fishingpb.FishingFireSwordBroadcast{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		PlayerId:     seat.playerID,
		SwordId:      swordID,
		AimAngleDeg:  req.AimAngleDeg,
		DurationMs:   SwordFlightDurationMs,
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()
	broadcast(targets, out)
	return nil
}

// HandleSwordBurst resolves the terminal explosion at the end of Guanhai Xianjian's 5s flight.
func (m *Manager) HandleSwordBurst(r *Room, seatIdx uint32, req *fishingpb.FishingSwordBurstRequest) {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied || r.swords == nil {
		r.mu.Unlock()
		return
	}
	sw, ok := r.swords[req.SwordId]
	if !ok || sw.seatIndex != seatIdx || sw.bursted {
		r.mu.Unlock()
		return
	}
	sw.bursted = true
	delete(r.swords, req.SwordId)

	var captures []*fishingpb.FishingCaptureBroadcast
	var totalReward int64
	var racePoints uint32

	type burstCatch struct {
		spIdx  uint32
		actor  string
		reward int64
	}
	var caughtList []burstCatch

	const maxSweep = 6
	swept := 0
	bond := r.activeBondTypeLocked()

	for fid, f := range r.fishes {
		if f.species.IsBoss {
			if f.info.CurHp > 1 {
				chip := sw.bet * 25
				if bond == fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS {
					chip = chip * 110 / 100
				}
				if chip >= f.info.CurHp {
					chip = f.info.CurHp - 1
				}
				if f.bossDamages == nil {
					f.bossDamages = make(map[uint64]uint32)
				}
				f.bossDamages[seat.playerID] += chip
				f.info.CurHp -= chip
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
					FishId: fid, Captured: false, FishCurHp: f.info.CurHp, FishMaxHp: f.info.MaxHp,
					IsBoss: true, PlayerCoins: seat.coins, ServerTimeMs: nowMs,
				})
			}
			continue
		}
		if swept >= maxSweep {
			continue
		}
		subReward := int64(sw.bet) * int64(f.species.Multiplier)
		if bond == fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN {
			subReward = subReward * 110 / 100
		}
		totalReward += subReward
		racePoints += f.species.Multiplier
		seat.totalCaught++
		if seat.catches == nil {
			seat.catches = make(map[uint32]*catchBucket)
		}
		b, exists := seat.catches[f.species.Index]
		if !exists {
			b = &catchBucket{actorID: f.species.ActorID}
			seat.catches[f.species.Index] = b
		}
		b.count++
		b.totalCoins += subReward
		caughtList = append(caughtList, burstCatch{spIdx: f.species.Index, actor: f.species.ActorID, reward: subReward})
		delete(r.fishes, fid)
		captures = append(captures, &fishingpb.FishingCaptureBroadcast{
			RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
			FishId: fid, Captured: true, RewardCoins: subReward, PlayerCoins: seat.coins + totalReward,
			ServerTimeMs: nowMs,
		})
		swept++
	}

	seat.coins += totalReward
	seat.coinsWon += totalReward
	pid := seat.playerID

	var raceUpdate *fishingpb.FishingRaceBroadcast
	var tournamentUpdate *fishingpb.FishingTournamentBroadcast
	if racePoints > 0 {
		raceUpdate = r.addRaceScoreLocked(seatIdx, racePoints, nowMs)
		if r.tournament != nil {
			tournamentUpdate = r.addTournamentScoreLocked(seatIdx, racePoints*10, nowMs)
		}
	}

	out := &fishingpb.FishingSwordBurstBroadcast{
		RoomId:           r.id,
		SeatIndex:        seatIdx,
		PlayerId:         seat.playerID,
		SwordId:          req.SwordId,
		BurstX:           req.BurstX,
		BurstY:           req.BurstY,
		TotalRewardCoins: totalReward,
		PlayerCoins:      seat.coins,
		Captures:         captures,
		ServerTimeMs:     nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if !r.usesPracticeChips() {
		for _, c := range caughtList {
			m.store.RecordCapture(pid, c.spIdx, c.actor, c.reward, false, 0, 0)
		}
	}
	broadcast(targets, out)
	if raceUpdate != nil {
		broadcast(targets, raceUpdate)
	}
	if tournamentUpdate != nil {
		broadcast(targets, tournamentUpdate)
	}
}

// triggerWheelLocked spins the authoritative 8-slice Spring Fortune Wheel & spawns a table Red Packet.
func (r *Room) triggerWheelLocked(seatIdx uint32, nowMs uint64, deterministic bool) (*fishingpb.FishingFortuneWheelBroadcast, uint64, int64, uint32) {
	if seatIdx >= MaxSeatsPerRoom || !r.seats[seatIdx].occupied {
		return nil, 0, 0, 0
	}
	seat := &r.seats[seatIdx]
	r.nextWheelID++
	wheelID := r.nextWheelID

	sliceIdx := uint32(0)
	if deterministic {
		sliceIdx = 4 // Deterministic tests land cleanly on Slice 4 ("灵币 ×50")
	} else {
		totalW := 0
		for _, sl := range fortuneWheelSlices {
			totalW += sl.weight
		}
		roll := r.rng.Intn(totalW)
		acc := 0
		for i, sl := range fortuneWheelSlices {
			acc += sl.weight
			if roll < acc {
				sliceIdx = uint32(i)
				break
			}
		}
	}

	spec := fortuneWheelSlices[sliceIdx]
	bet := int64(seat.cannonBet)
	if bet < 1 {
		bet = 1
	}
	rewardCoins := bet * spec.coinMult
	if r.activeBondTypeLocked() == fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN {
		rewardCoins = rewardCoins * 110 / 100
	}
	seat.coins += rewardCoins
	seat.coinsWon += rewardCoins
	seat.shardsGained += spec.shards
	if spec.feverMs > 0 {
		newEnd := nowMs + spec.feverMs
		if newEnd > seat.feverUntilMs {
			seat.feverUntilMs = newEnd
		}
	}

	r.nextRedPacketID++
	rpID := r.nextRedPacketID
	rpCoins := bet * 12
	if rpCoins < 100 {
		rpCoins = 100
	}
	rpExp := nowMs + RedPacketTTLMs
	if r.redPackets == nil {
		r.redPackets = make(map[uint64]*redPacketRecord)
	}
	r.redPackets[rpID] = &redPacketRecord{
		id:             rpID,
		senderPlayerID: seat.playerID,
		senderName:     seat.displayName,
		coins:          rpCoins,
		expiresAtMs:    rpExp,
		claimedBy:      make(map[uint64]bool),
	}
	if !seat.isBot {
		r.notifyBotsRedPacketLocked(seatIdx, nowMs)
	}

	bc := &fishingpb.FishingFortuneWheelBroadcast{
		RoomId:          r.id,
		WheelId:         wheelID,
		WinnerSeatIndex: seatIdx,
		WinnerPlayerId:  seat.playerID,
		WinnerName:      seat.displayName,
		WinSliceIndex:   sliceIdx,
		PrizeLabel:      spec.label,
		RewardCoins:     rewardCoins,
		RewardShards:    spec.shards,
		FeverUntilMs:    seat.feverUntilMs,
		WinnerCoins:     seat.coins,
		RedPacketId:     rpID,
		RedPacketCoins:  rpCoins,
		RedPacketExpMs:  rpExp,
		ServerTimeMs:    nowMs,
	}
	return bc, seat.playerID, rewardCoins, spec.shards
}

// TriggerWheelNow triggers an immediate Spring Fortune Wheel spin & table Red Packet (used by tests/events).
func (m *Manager) TriggerWheelNow(roomID uint64, seatIdx uint32) *fishingpb.FishingFortuneWheelBroadcast {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	bc, pid, coins, shards := r.triggerWheelLocked(seatIdx, nowMs, m.Deterministic)
	walletDelta := r.takeWalletDeltaLocked(seatIdx)
	targets := r.allSendersLocked()
	r.mu.Unlock()
	if bc == nil {
		return nil
	}
	if pid != 0 && !r.usesPracticeChips() {
		m.store.AddCoins(pid, walletDelta)
		if shards > 0 {
			m.store.RecordCapture(pid, 0, "", 0, false, shards, 0)
		}
		_ = coins
	}
	broadcast(targets, bc)
	return bc
}

// HandleRedPacketClaim handles idempotent claiming of a table Red Packet by seated teammates.
func (m *Manager) HandleRedPacketClaim(r *Room, seatIdx uint32, req *fishingpb.FishingRedPacketClaimRequest) *fishingpb.FishingRedPacketClaimResponse {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return &fishingpb.FishingRedPacketClaimResponse{
			RoomId: r.id, RedPacketId: req.RedPacketId, Success: false, Message: "座位无效", ServerTimeMs: nowMs,
		}
	}
	rp := r.redPackets[req.RedPacketId]
	if rp == nil || nowMs > rp.expiresAtMs {
		r.mu.Unlock()
		return &fishingpb.FishingRedPacketClaimResponse{
			RoomId: r.id, RedPacketId: req.RedPacketId, Success: false, Message: "红包已失效或过期",
			ClaimerSeat: seatIdx, ClaimerPlayerId: seat.playerID, ClaimerName: seat.displayName,
			PlayerCoins: seat.coins, ServerTimeMs: nowMs,
		}
	}
	if rp.claimedBy[seat.playerID] {
		r.mu.Unlock()
		return &fishingpb.FishingRedPacketClaimResponse{
			RoomId: r.id, RedPacketId: req.RedPacketId, Success: false, Message: "你已领过该同桌红包啦",
			ClaimerSeat: seatIdx, ClaimerPlayerId: seat.playerID, ClaimerName: seat.displayName,
			PlayerCoins: seat.coins, ServerTimeMs: nowMs,
		}
	}
	occupiedCnt := 0
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied && !r.seats[i].isBot {
			occupiedCnt++
		}
	}
	if seat.playerID == rp.senderPlayerID && occupiedCnt > 1 {
		r.mu.Unlock()
		return &fishingpb.FishingRedPacketClaimResponse{
			RoomId: r.id, RedPacketId: req.RedPacketId, Success: false, Message: "喜气红包留给同桌道友领取哦",
			ClaimerSeat: seatIdx, ClaimerPlayerId: seat.playerID, ClaimerName: seat.displayName,
			PlayerCoins: seat.coins, ServerTimeMs: nowMs,
		}
	}

	grantCoins := rp.coins
	capNote := ""
	if rp.isCelebration {
		allowed, capped := m.store.CheckAndRecordCelebrationRecv(seat.playerID, rp.coins, nowMs)
		if allowed <= 0 {
			r.mu.Unlock()
			return &fishingpb.FishingRedPacketClaimResponse{
				RoomId: r.id, RedPacketId: req.RedPacketId, Success: false,
				Message:         "本周同桌烟花喜气红包已达 12,000 灵币周上限（防蹲点挂机），仍可继续观赏特效同乐！",
				ClaimerSeat:     seatIdx, ClaimerPlayerId: seat.playerID, ClaimerName: seat.displayName,
				PlayerCoins:     seat.coins, ServerTimeMs: nowMs,
			}
		}
		grantCoins = allowed
		if capped {
			capNote = "（已达本周 12,000 绑定上限）"
		}
	}

	rp.claimedBy[seat.playerID] = true
	seat.coins += grantCoins
	seat.coinsWon += grantCoins
	pid := seat.playerID
	walletDelta := r.takeWalletDeltaLocked(seatIdx)
	resp := &fishingpb.FishingRedPacketClaimResponse{
		RoomId:          r.id,
		RedPacketId:     req.RedPacketId,
		Success:         true,
		Message:         fmt.Sprintf("沾得 %s 喜气，领到 +%d 灵币%s！", rp.senderName, grantCoins, capNote),
		ClaimerSeat:     seatIdx,
		ClaimerPlayerId: seat.playerID,
		ClaimerName:     seat.displayName,
		RewardCoins:     grantCoins,
		PlayerCoins:     seat.coins,
		ServerTimeMs:    nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if !r.usesPracticeChips() {
		m.store.AddCoins(pid, walletDelta)
	}
	broadcast(targets, resp)
	return resp
}

// FindPlayerRoomID returns the active room ID where playerID currently holds a seat (0 if none).
func (m *Manager) FindPlayerRoomID(playerID uint64, preferredRoomID uint64) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if preferredRoomID > 0 {
		if r, ok := m.rooms[preferredRoomID]; ok {
			r.mu.Lock()
			found := false
			for i := 0; i < MaxSeatsPerRoom; i++ {
				if r.seats[i].occupied && r.seats[i].playerID == playerID {
					found = true
					break
				}
			}
			r.mu.Unlock()
			if found {
				return preferredRoomID
			}
		}
		return 0
	}
	for id, r := range m.rooms {
		r.mu.Lock()
		found := false
		for i := 0; i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && r.seats[i].playerID == playerID {
				found = true
				break
			}
		}
		r.mu.Unlock()
		if found {
			return id
		}
	}
	return 0
}

// TriggerTableCelebration broadcasts a 4-player social firework/lantern/tea spectacle and spawns
// a clickable teammate Red Packet (subject to anti-AFK weekly bound coin cap).
func (m *Manager) TriggerTableCelebration(roomID, playerID uint64, cel *player.TableCelebrationItem) (uint64, error) {
	if cel == nil {
		return 0, errors.New("invalid celebration item")
	}
	m.mu.Lock()
	var targetRoom *Room
	if roomID > 0 {
		targetRoom = m.rooms[roomID]
	} else {
		for _, r := range m.rooms {
			r.mu.Lock()
			for i := 0; i < MaxSeatsPerRoom; i++ {
				if r.seats[i].occupied && r.seats[i].playerID == playerID {
					targetRoom = r
					break
				}
			}
			r.mu.Unlock()
			if targetRoom != nil {
				break
			}
		}
	}
	m.mu.Unlock()
	if targetRoom == nil {
		return 0, errors.New("当前未在渔桌房间内，请先进入任意 4 人渔桌再请全桌放烟花")
	}

	nowMs := m.nowMs()
	targetRoom.mu.Lock()
	seatIdx := uint32(MaxSeatsPerRoom)
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if targetRoom.seats[i].occupied && targetRoom.seats[i].playerID == playerID {
			seatIdx = i
			break
		}
	}
	if seatIdx >= MaxSeatsPerRoom {
		targetRoom.mu.Unlock()
		return 0, errors.New("未找到您的渔桌座位")
	}
	seat := &targetRoom.seats[seatIdx]
	targetRoom.nextRedPacketID++
	rpID := targetRoom.nextRedPacketID
	rpExp := nowMs + RedPacketTTLMs
	if targetRoom.redPackets == nil {
		targetRoom.redPackets = make(map[uint64]*redPacketRecord)
	}
	targetRoom.redPackets[rpID] = &redPacketRecord{
		id:             rpID,
		senderPlayerID: seat.playerID,
		senderName:     seat.displayName,
		coins:          cel.TeammatePacketCoins,
		expiresAtMs:    rpExp,
		claimedBy:      make(map[uint64]bool),
		isCelebration:  true,
	}
	if !seat.isBot {
		targetRoom.notifyBotsRedPacketLocked(seatIdx, nowMs)
	}

	emoteMsg := &fishingpb.FishingEmoteBroadcast{
		RoomId:       targetRoom.id,
		SeatIndex:    seatIdx,
		PlayerId:     seat.playerID,
		DisplayName:  seat.displayName,
		EmoteId:      "celebrate:" + cel.ID,
		Text:         cel.BannerText,
		ServerTimeMs: nowMs,
	}
	// Reuse existing FishingFortuneWheelBroadcast with WinSliceIndex = 255 sentinel for table celebration packet
	packetMsg := &fishingpb.FishingFortuneWheelBroadcast{
		RoomId:          targetRoom.id,
		WheelId:         rpID,
		WinnerSeatIndex: seatIdx,
		WinnerPlayerId:  seat.playerID,
		WinnerName:      seat.displayName,
		WinSliceIndex:   255,
		PrizeLabel:      cel.Title,
		WinnerCoins:     seat.coins,
		RedPacketId:     rpID,
		RedPacketCoins:  cel.TeammatePacketCoins,
		RedPacketExpMs:  rpExp,
		ServerTimeMs:    nowMs,
	}
	targets := targetRoom.allSendersLocked()
	targetRoom.mu.Unlock()

	broadcast(targets, emoteMsg)
	broadcast(targets, packetMsg)
	return rpID, nil
}

// SetRoomSharedTheme switches the live 4-player shared visual room theme mid-match
// and broadcasts the update immediately to every seat (used by theme owners, Light Card & Steam DLC hosts).
func (m *Manager) SetRoomSharedTheme(roomID, playerID uint64, themeID, ownerName string) error {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("房间 #%d 不存在或已结束", roomID)
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seatIdx := uint32(MaxSeatsPerRoom)
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied && r.seats[i].playerID == playerID {
			seatIdx = i
			break
		}
	}
	if seatIdx >= MaxSeatsPerRoom {
		r.mu.Unlock()
		return fmt.Errorf("您当前不在房间 #%d 内", roomID)
	}
	if ownerName == "" {
		ownerName = r.seats[seatIdx].displayName
	}
	r.hostRoomThemeID = themeID
	r.hostRoomThemeOwner = ownerName
	r.seats[seatIdx].roomThemeID = themeID
	seatUpd := &fishingpb.FishingSeatUpdate{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		Occupied:     true,
		Seat:         r.seats[seatIdx].toProto(seatIdx),
		ServerTimeMs: nowMs,
	}
	emoteMsg := &fishingpb.FishingEmoteBroadcast{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		PlayerId:     playerID,
		DisplayName:  ownerName,
		EmoteId:      "theme:" + themeID,
		Text:         ownerName,
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	broadcast(targets, seatUpd)
	broadcast(targets, emoteMsg)
	return nil
}

// RefreshLiveSeatCosmetics pushes updated equipped/trial cosmetics to a player's active table seat.
func (m *Manager) RefreshLiveSeatCosmetics(playerID uint64) {
	frameID, roomThemeID, titleBadge := m.store.GetEquippedCosmetics(playerID)
	nowMs := m.nowMs()
	m.mu.Lock()
	rooms := make([]*Room, 0, len(m.rooms))
	for _, r := range m.rooms {
		rooms = append(rooms, r)
	}
	m.mu.Unlock()
	for _, r := range rooms {
		r.mu.Lock()
		var upd *fishingpb.FishingSeatUpdate
		var targets []Sender
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && r.seats[i].playerID == playerID {
				r.seats[i].avatarFrameID = frameID
				r.seats[i].roomThemeID = roomThemeID
				r.seats[i].titleBadge = titleBadge
				upd = &fishingpb.FishingSeatUpdate{
					RoomId:       r.id,
					SeatIndex:    i,
					Occupied:     true,
					Seat:         r.seats[i].toProto(i),
					ServerTimeMs: nowMs,
				}
				targets = r.allSendersLocked()
				break
			}
		}
		r.mu.Unlock()
		if upd != nil {
			broadcast(targets, upd)
			return
		}
	}
}

func (r *Room) startRaceLocked(nowMs uint64) *fishingpb.FishingRaceBroadcast {
	r.nextRaceID++
	r.activeRace = &fishingpb.FishingRaceState{
		RaceId:          r.nextRaceID,
		Active:          true,
		StartedAtMs:     nowMs,
		EndsAtMs:        nowMs + RaceDurationMs,
		Scores:          []uint32{0, 0, 0, 0},
		LeaderSeatIndex: -1,
	}
	return &fishingpb.FishingRaceBroadcast{
		RoomId:       r.id,
		Race:         cloneRaceState(r.activeRace),
		Finished:     false,
		ServerTimeMs: nowMs,
	}
}

func (r *Room) addRaceScoreLocked(seatIdx uint32, points uint32, nowMs uint64) *fishingpb.FishingRaceBroadcast {
	if r.activeRace == nil || !r.activeRace.Active || seatIdx >= MaxSeatsPerRoom || points == 0 {
		return nil
	}
	for len(r.activeRace.Scores) < MaxSeatsPerRoom {
		r.activeRace.Scores = append(r.activeRace.Scores, 0)
	}
	r.activeRace.Scores[seatIdx] += points
	leader := int32(-1)
	var maxScore uint32
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.activeRace.Scores[i] > maxScore {
			maxScore = r.activeRace.Scores[i]
			leader = int32(i)
		}
	}
	r.activeRace.LeaderSeatIndex = leader
	return &fishingpb.FishingRaceBroadcast{
		RoomId:       r.id,
		Race:         cloneRaceState(r.activeRace),
		Finished:     false,
		ServerTimeMs: nowMs,
	}
}

func (r *Room) finishRaceLocked(nowMs uint64) (*fishingpb.FishingRaceBroadcast, uint64, int64, uint32) {
	if r.activeRace == nil || !r.activeRace.Active {
		return nil, 0, 0, 0
	}
	r.activeRace.Active = false
	var winPid uint64
	var winCoins int64
	var winShards uint32

	leader := r.activeRace.LeaderSeatIndex
	if leader >= 0 && int(leader) < MaxSeatsPerRoom && r.seats[leader].occupied {
		sr := &r.seats[leader]
		if !sr.isBot {
			winPid = sr.playerID
		}
		winCoins = int64(sr.cannonBet) * 40
		if winCoins < 400 {
			winCoins = 400
		}
		winShards = 12
		sr.coins += winCoins
		sr.coinsWon += winCoins
		sr.shardsGained += winShards
		r.activeRace.WinnerPlayerId = sr.playerID
		r.activeRace.WinnerName = sr.displayName
		r.activeRace.WinnerBonusCoins = winCoins
		r.activeRace.WinnerShards = winShards
	}
	out := &fishingpb.FishingRaceBroadcast{
		RoomId:       r.id,
		Race:         cloneRaceState(r.activeRace),
		Finished:     true,
		ServerTimeMs: nowMs,
	}
	r.activeRace = nil
	return out, winPid, winCoins, winShards
}

func cloneRaceState(st *fishingpb.FishingRaceState) *fishingpb.FishingRaceState {
	if st == nil {
		return nil
	}
	return proto.Clone(st).(*fishingpb.FishingRaceState)
}

// StartRaceNow starts a 60s Table Fishing King Race immediately (used by wave loop & tests).
func (m *Manager) StartRaceNow(roomID uint64) *fishingpb.FishingRaceBroadcast {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	out := r.startRaceLocked(nowMs)
	targets := r.allSendersLocked()
	r.mu.Unlock()
	broadcast(targets, out)
	return out
}

// FinishRaceNow settles an active Fishing Race immediately (used by tests).
func (m *Manager) FinishRaceNow(roomID uint64) *fishingpb.FishingRaceBroadcast {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	out, winPid, _, winShards := r.finishRaceLocked(nowMs)
	var winDelta int64
	if out != nil && out.Race.LeaderSeatIndex >= 0 && int(out.Race.LeaderSeatIndex) < MaxSeatsPerRoom {
		winDelta = r.takeWalletDeltaLocked(uint32(out.Race.LeaderSeatIndex))
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()
	if out == nil {
		return nil
	}
	if winPid != 0 && !r.usesPracticeChips() {
		m.store.AddCoins(winPid, winDelta)
		if winShards > 0 {
			m.store.RecordCapture(winPid, 0, "", 0, false, winShards, 0)
		}
	}
	broadcast(targets, out)
	return out
}
