package room

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"buyu_fishing/internal/platform"
	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

const (
	MaxSeatsPerRoom   = 4
	DefaultStartCoins = int64(20000)
	TicketTTLSec      = 120
	FreezeDurationMs  = 5000
	GuardDurationMs   = 10000
	MaxActiveFishes   = 18
	MinFireIntervalMs = 80 // Anti-cheat server-side fire rate cap (~12.5 shots/sec max)
)

type Sender interface {
	SendProto(msg proto.Message) error
	Close() error
}

type RoomSummary struct {
	RoomID        uint64 `json:"room_id"`
	SeaZone       uint32 `json:"sea_zone"`
	SeaName       string `json:"sea_name"`
	OccupiedSeats int    `json:"occupied_seats"`
	MaxSeats      int    `json:"max_seats"`
	MinBet        uint32 `json:"min_bet"`
	MaxBet        uint32 `json:"max_bet"`
}

type seatRecord struct {
	occupied      bool
	playerID      uint64
	displayName   string
	portraitIndex uint32
	cannonID      uint32
	cannonBet     uint32
	initialCoins  int64
	coins         int64
	aimAngleDeg   float32
	online        bool
	guardUntilMs  uint64
	lockedFishID  uint64
	lastFireMs    uint64
	sender        Sender
}

type bulletRecord struct {
	bulletID  uint64
	seatIndex uint32
	playerID  uint64
	bet       uint32
	expiresAt time.Time
}

type fishRecord struct {
	info      *fishingpb.FishEntityInfo
	species   FishSpecies
	expiresAt time.Time
}

type Room struct {
	mu            sync.Mutex
	id            uint64
	seaCfg        SeaConfig
	seats         [MaxSeatsPerRoom]seatRecord
	fishes        map[uint64]*fishRecord
	bullets       map[uint64]*bulletRecord
	frozenUntilMs uint64
	waveCount     uint64
	rng           *rand.Rand
	nextFishID    uint64
	nextBulletID  uint64
}

type Manager struct {
	mu            sync.Mutex
	secret        []byte
	bridge        platform.Bridge
	rooms         map[uint64]*Room
	nextRoomID    atomic.Uint64
	settleSeq     atomic.Uint64
	stopCh        chan struct{}
	stopOnce      sync.Once
	Deterministic bool
}

func NewManager(ticketSecret string, bridge platform.Bridge) *Manager {
	if ticketSecret == "" {
		ticketSecret = "buyu-dev-fishing-ticket-secret"
	}
	if bridge == nil {
		bridge = platform.NewMemoryBridge(DefaultStartCoins)
	}
	m := &Manager{
		secret: []byte(ticketSecret),
		bridge: bridge,
		rooms:  make(map[uint64]*Room),
		stopCh: make(chan struct{}),
	}
	m.nextRoomID.Store(1000)
	go m.waveLoop()
	return m
}

func (m *Manager) Stop() {
	m.stopOnce.Do(func() { close(m.stopCh) })
}

func (m *Manager) nowMs() uint64 {
	return uint64(time.Now().UnixMilli())
}

func (m *Manager) ListRooms(seaFilter uint32) []RoomSummary {
	m.mu.Lock()
	rooms := make([]*Room, 0, len(m.rooms))
	for _, r := range m.rooms {
		if seaFilter == 0 || uint32(r.seaCfg.Zone) == seaFilter {
			rooms = append(rooms, r)
		}
	}
	m.mu.Unlock()

	out := make([]RoomSummary, 0, len(rooms))
	for _, r := range rooms {
		r.mu.Lock()
		occ := 0
		for i := 0; i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied {
				occ++
			}
		}
		out = append(out, RoomSummary{
			RoomID:        r.id,
			SeaZone:       uint32(r.seaCfg.Zone),
			SeaName:       r.seaCfg.Name,
			OccupiedSeats: occ,
			MaxSeats:      MaxSeatsPerRoom,
			MinBet:        r.seaCfg.MinBet,
			MaxBet:        r.seaCfg.MaxBet,
		})
		r.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RoomID < out[j].RoomID })
	return out
}

func (m *Manager) AllocateSeat(ctx context.Context, req *fishingpb.JoinSeaRequest, host string, tcpPort, wsPort uint32) (*fishingpb.JoinSeaResponse, error) {
	if req == nil || req.PlayerId == 0 {
		return nil, errors.New("player_id is required")
	}
	seaZone := req.SeaZone
	cfg, ok := SeaConfigs[seaZone]
	if !ok {
		seaZone = fishingpb.FishingSeaZone_SEA_SHALLOW
		cfg = SeaConfigs[seaZone]
	}

	startCoins, err := m.bridge.LoadBalance(ctx, req.PlayerId)
	if err != nil {
		return nil, fmt.Errorf("load balance: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var chosen *Room
	var seatIdx uint32

	// 1. Reconnect to existing seat if already in target room/sea
	for _, r := range m.rooms {
		r.mu.Lock()
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && r.seats[i].playerID == req.PlayerId &&
				(req.PreferredRoomId == 0 || r.id == req.PreferredRoomId) &&
				r.seaCfg.Zone == seaZone {
				chosen = r
				seatIdx = i
				break
			}
		}
		r.mu.Unlock()
		if chosen != nil {
			break
		}
	}

	// 2. Join preferred friend/team room if specified and has an open seat
	if chosen == nil && req.PreferredRoomId != 0 {
		if r, exists := m.rooms[req.PreferredRoomId]; exists {
			r.mu.Lock()
			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				if !r.seats[i].occupied {
					chosen = r
					seatIdx = i
					r.reserveSeatLocked(i, req.PlayerId, req.DisplayName, req.PortraitIndex, startCoins)
					break
				}
			}
			r.mu.Unlock()
		}
	}

	// 3. Pack into first open 4-player table in same sea zone
	if chosen == nil {
		for _, r := range m.rooms {
			if r.seaCfg.Zone != seaZone {
				continue
			}
			r.mu.Lock()
			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				if !r.seats[i].occupied {
					chosen = r
					seatIdx = i
					r.reserveSeatLocked(i, req.PlayerId, req.DisplayName, req.PortraitIndex, startCoins)
					break
				}
			}
			r.mu.Unlock()
			if chosen != nil {
				break
			}
		}
	}

	// 4. Open a fresh 4-player table
	if chosen == nil {
		id := m.nextRoomID.Add(1)
		r := &Room{
			id:      id,
			seaCfg:  cfg,
			fishes:  make(map[uint64]*fishRecord),
			bullets: make(map[uint64]*bulletRecord),
			rng:     rand.New(rand.NewSource(time.Now().UnixNano() + int64(id))),
		}
		r.reserveSeatLocked(0, req.PlayerId, req.DisplayName, req.PortraitIndex, startCoins)
		r.spawnWaveLocked(m.nowMs(), 8, false)
		m.rooms[id] = r
		chosen = r
		seatIdx = 0
	}

	deadline := time.Now().Unix() + TicketTTLSec
	payload, sig := m.signTicket(chosen.id, req.PlayerId, seatIdx, deadline)
	return &fishingpb.JoinSeaResponse{
		Code:              0,
		RoomId:            chosen.id,
		SeaZone:           chosen.seaCfg.Zone,
		SeatIndex:         seatIdx,
		BattleHost:        host,
		BattleTcpPort:     tcpPort,
		BattleWsPort:      wsPort,
		TicketPayload:     payload,
		TicketSignature:   sig,
		TicketDeadlineSec: deadline,
	}, nil
}

func (m *Manager) signTicket(roomID, playerID uint64, seatIdx uint32, deadline int64) ([]byte, []byte) {
	payload := make([]byte, 28)
	binary.BigEndian.PutUint64(payload[0:8], roomID)
	binary.BigEndian.PutUint64(payload[8:16], playerID)
	binary.BigEndian.PutUint32(payload[16:20], seatIdx)
	binary.BigEndian.PutUint64(payload[20:28], uint64(deadline))

	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write(payload)
	return payload, mac.Sum(nil)
}

func (m *Manager) VerifyAndAttach(req *fishingpb.FishingTokenVerifyRequest, sender Sender) (*Room, uint32, *fishingpb.FishingTokenVerifyResponse) {
	if req == nil || len(req.TicketPayload) != 28 {
		return nil, 0, &fishingpb.FishingTokenVerifyResponse{Success: false, Error: "invalid ticket payload"}
	}
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write(req.TicketPayload)
	if !hmac.Equal(mac.Sum(nil), req.TicketSignature) {
		return nil, 0, &fishingpb.FishingTokenVerifyResponse{Success: false, Error: "invalid ticket signature"}
	}

	roomID := binary.BigEndian.Uint64(req.TicketPayload[0:8])
	playerID := binary.BigEndian.Uint64(req.TicketPayload[8:16])
	seatIdx := binary.BigEndian.Uint32(req.TicketPayload[16:20])
	deadline := int64(binary.BigEndian.Uint64(req.TicketPayload[20:28]))

	if roomID != req.RoomId || playerID != req.PlayerId || seatIdx >= MaxSeatsPerRoom {
		return nil, 0, &fishingpb.FishingTokenVerifyResponse{Success: false, Error: "ticket binding mismatch"}
	}
	if time.Now().Unix() > deadline {
		return nil, 0, &fishingpb.FishingTokenVerifyResponse{Success: false, Error: "ticket expired"}
	}

	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil, 0, &fishingpb.FishingTokenVerifyResponse{Success: false, Error: "room not found"}
	}

	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.playerID != playerID {
		r.mu.Unlock()
		return nil, 0, &fishingpb.FishingTokenVerifyResponse{Success: false, Error: "seat no longer belongs to player"}
	}
	if req.DisplayName != "" {
		seat.displayName = req.DisplayName
	}
	if req.PortraitIndex > 0 {
		seat.portraitIndex = req.PortraitIndex
	}
	if seat.sender != nil && seat.sender != sender {
		_ = seat.sender.Close()
	}
	seat.sender = sender
	seat.online = true
	snapshot := r.buildSnapshotLocked(nowMs)
	update := &fishingpb.FishingSeatUpdate{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		Occupied:     true,
		Seat:         seat.toProto(seatIdx),
		ServerTimeMs: nowMs,
	}
	others := r.otherSendersLocked(seatIdx)
	r.mu.Unlock()

	broadcast(others, update)

	return r, seatIdx, &fishingpb.FishingTokenVerifyResponse{
		Success:      true,
		SeatIndex:    seatIdx,
		ServerTimeMs: nowMs,
		Snapshot:     snapshot,
	}
}

func (m *Manager) Detach(r *Room, seatIdx uint32, sender Sender, releaseSeat bool) int64 {
	if r == nil || seatIdx >= MaxSeatsPerRoom {
		return 0
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if seat.sender != sender && !releaseSeat {
		r.mu.Unlock()
		return seat.coins
	}
	pid := seat.playerID
	finalCoins := seat.coins
	delta := seat.coins - seat.initialCoins
	seat.initialCoins = seat.coins
	seat.sender = nil
	seat.online = false
	if releaseSeat {
		seat.occupied = false
		seat.playerID = 0
	}
	update := &fishingpb.FishingSeatUpdate{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		Occupied:     seat.occupied,
		Seat:         seat.toProto(seatIdx),
		ServerTimeMs: nowMs,
	}
	others := r.allSendersLocked()
	r.mu.Unlock()

	if pid != 0 {
		seq := m.settleSeq.Add(1)
		reason := "disconnect_checkpoint"
		if releaseSeat {
			reason = "leave_table"
		}
		_, _ = m.bridge.CommitSettlement(context.Background(), platform.SettlementCommit{
			IdempotencyKey: fmt.Sprintf("%d:%d:%d", r.id, pid, seq),
			RoomID:         r.id,
			PlayerID:       pid,
			DeltaCoins:     delta,
			FinalCoins:     finalCoins,
			Reason:         reason,
		})
	}
	broadcast(others, update)
	return finalCoins
}

func (m *Manager) HandleFire(r *Room, seatIdx uint32, req *fishingpb.FishingFireRequest) (*fishingpb.FishingErrorNotify, bool) {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 403, Message: "seat not occupied"}, false
	}
	if !m.Deterministic && seat.lastFireMs > 0 && nowMs-seat.lastFireMs < MinFireIntervalMs {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 429, Message: "开炮频率过快"}, false
	}
	bet := int64(seat.cannonBet)
	if seat.coins < bet {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 4001, Message: "金币不足，请降低炮倍或补充灵币"}, false
	}
	seat.coins -= bet
	seat.aimAngleDeg = req.AimAngleDeg
	seat.lastFireMs = nowMs
	r.nextBulletID++
	bid := r.nextBulletID
	r.bullets[bid] = &bulletRecord{
		bulletID:  bid,
		seatIndex: seatIdx,
		playerID:  seat.playerID,
		bet:       seat.cannonBet,
		expiresAt: time.Now().Add(10 * time.Second),
	}
	msg := &fishingpb.FishingFireBroadcast{
		RoomId:         r.id,
		SeatIndex:      seatIdx,
		PlayerId:       seat.playerID,
		BulletId:       bid,
		CannonId:       seat.cannonID,
		CannonBet:      seat.cannonBet,
		AimAngleDeg:    req.AimAngleDeg,
		TargetFishId:   req.TargetFishId,
		RemainingCoins: seat.coins,
		ServerTimeMs:   nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	broadcast(targets, msg)
	return nil, true
}

func (m *Manager) HandleHit(r *Room, seatIdx uint32, req *fishingpb.FishingHitRequest) {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	bullet, okB := r.bullets[req.BulletId]
	if !okB || bullet.seatIndex != seatIdx {
		r.mu.Unlock()
		return
	}
	delete(r.bullets, req.BulletId)

	fish, okF := r.fishes[req.FishId]
	if !okF {
		r.mu.Unlock()
		return
	}

	captured := false
	var reward int64
	if fish.species.IsBoss {
		dmg := bullet.bet * 8
		if m.Deterministic {
			dmg = fish.info.CurHp
		}
		if dmg >= fish.info.CurHp {
			fish.info.CurHp = 0
			captured = true
		} else {
			fish.info.CurHp -= dmg
		}
	} else {
		prob := fish.species.BaseRate
		if prob > 0.85 {
			prob = 0.85
		}
		if m.Deterministic || r.rng.Float64() < prob {
			captured = true
		}
	}

	if captured {
		reward = int64(bullet.bet) * int64(fish.species.Multiplier)
		seat.coins += reward
		delete(r.fishes, req.FishId)
	}

	msg := &fishingpb.FishingCaptureBroadcast{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		PlayerId:     seat.playerID,
		BulletId:     req.BulletId,
		FishId:       req.FishId,
		Captured:     captured,
		RewardCoins:  reward,
		PlayerCoins:  seat.coins,
		FishCurHp:    fish.info.CurHp,
		FishMaxHp:    fish.info.MaxHp,
		IsBoss:       fish.species.IsBoss,
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	broadcast(targets, msg)
}

func (m *Manager) HandleSwitchCannon(r *Room, seatIdx uint32, req *fishingpb.FishingSwitchCannonRequest) {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return
	}
	if req.CannonId >= 1 && req.CannonId <= 6 {
		seat.cannonID = req.CannonId
	}
	if req.CannonBet > 0 {
		bet := req.CannonBet
		if bet < r.seaCfg.MinBet {
			bet = r.seaCfg.MinBet
		}
		if bet > r.seaCfg.MaxBet {
			bet = r.seaCfg.MaxBet
		}
		seat.cannonBet = bet
	}
	update := &fishingpb.FishingSeatUpdate{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		Occupied:     true,
		Seat:         seat.toProto(seatIdx),
		ServerTimeMs: nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	broadcast(targets, update)
}

func (m *Manager) HandleCastSkill(r *Room, seatIdx uint32, req *fishingpb.FishingCastSkillRequest) *fishingpb.FishingErrorNotify {
	nowMs := m.nowMs()
	cost := SkillCost(req.Skill)

	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 403, Message: "seat not occupied"}
	}
	if seat.coins < cost {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 4002, Message: "金币不足，无法释放仙法技能"}
	}
	seat.coins -= cost

	var captures []*fishingpb.FishingCaptureBroadcast
	var extraSpawn *fishingpb.FishSpawnBatch

	switch req.Skill {
	case fishingpb.FishingSkillType_SKILL_ICE:
		r.frozenUntilMs = nowMs + FreezeDurationMs
	case fishingpb.FishingSkillType_SKILL_GUARD:
		seat.guardUntilMs = nowMs + GuardDurationMs
	case fishingpb.FishingSkillType_SKILL_TRACK:
		seat.lockedFishID = req.TargetFishId
	case fishingpb.FishingSkillType_SKILL_GATHER:
		extraSpawn = r.spawnWaveLocked(nowMs, 6, false)
	case fishingpb.FishingSkillType_SKILL_THUNDER, fishingpb.FishingSkillType_SKILL_SURGE:
		maxHits := 4
		if req.Skill == fishingpb.FishingSkillType_SKILL_SURGE {
			maxHits = 3
		}
		hits := 0
		for fid, f := range r.fishes {
			if hits >= maxHits {
				break
			}
			if f.species.IsBoss {
				dmg := seat.cannonBet * 20
				if dmg >= f.info.CurHp {
					f.info.CurHp = 0
				} else {
					f.info.CurHp -= dmg
				}
				captured := f.info.CurHp == 0
				var reward int64
				if captured {
					reward = int64(seat.cannonBet) * int64(f.species.Multiplier)
					seat.coins += reward
					delete(r.fishes, fid)
				}
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
					FishId: fid, Captured: captured, RewardCoins: reward, PlayerCoins: seat.coins,
					FishCurHp: f.info.CurHp, FishMaxHp: f.info.MaxHp, IsBoss: true, ServerTimeMs: nowMs,
				})
				hits++
				continue
			}
			if m.Deterministic || r.rng.Float64() < 0.55 {
				reward := int64(seat.cannonBet) * int64(f.species.Multiplier)
				seat.coins += reward
				delete(r.fishes, fid)
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
					FishId: fid, Captured: true, RewardCoins: reward, PlayerCoins: seat.coins,
					ServerTimeMs: nowMs,
				})
				hits++
			}
		}
	}

	out := &fishingpb.FishingSkillBroadcast{
		RoomId:         r.id,
		SeatIndex:      seatIdx,
		PlayerId:       seat.playerID,
		Skill:          req.Skill,
		TargetX:        req.TargetX,
		TargetY:        req.TargetY,
		TargetFishId:   req.TargetFishId,
		FrozenUntilMs:  r.frozenUntilMs,
		GuardUntilMs:   seat.guardUntilMs,
		RemainingCoins: seat.coins,
		Captures:       captures,
		ServerTimeMs:   nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	broadcast(targets, out)
	if extraSpawn != nil {
		broadcast(targets, extraSpawn)
	}
	return nil
}

func (m *Manager) waveLoop() {
	ticker := time.NewTicker(2500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.tickAllRooms()
		}
	}
}

func (m *Manager) tickAllRooms() {
	now := time.Now()
	nowMs := uint64(now.UnixMilli())

	m.mu.Lock()
	rooms := make([]*Room, 0, len(m.rooms))
	for _, r := range m.rooms {
		rooms = append(rooms, r)
	}
	m.mu.Unlock()

	for _, r := range rooms {
		r.mu.Lock()
		for id, f := range r.fishes {
			if now.After(f.expiresAt) {
				delete(r.fishes, id)
			}
		}
		for id, b := range r.bullets {
			if now.After(b.expiresAt) {
				delete(r.bullets, id)
			}
		}
		var batch *fishingpb.FishSpawnBatch
		if len(r.fishes) < MaxActiveFishes && nowMs >= r.frozenUntilMs {
			r.waveCount++
			need := MaxActiveFishes - len(r.fishes)
			if need > 4 {
				need = 4
			}
			spawnBoss := (r.waveCount%8 == 0) && !r.hasBossLocked()
			batch = r.spawnWaveLocked(nowMs, need, spawnBoss)
		}
		targets := r.allSendersLocked()
		r.mu.Unlock()

		if batch != nil && len(targets) > 0 {
			broadcast(targets, batch)
		}
	}
}

func (r *Room) reserveSeatLocked(idx uint32, playerID uint64, name string, portrait uint32, coins int64) {
	if name == "" {
		name = fmt.Sprintf("渔仙%d", playerID%10000)
	}
	defaultAngle := float32(90)
	if idx >= 2 {
		defaultAngle = 270
	}
	r.seats[idx] = seatRecord{
		occupied:      true,
		playerID:      playerID,
		displayName:   name,
		portraitIndex: portrait,
		cannonID:      1,
		cannonBet:     r.seaCfg.DefaultBet,
		initialCoins:  coins,
		coins:         coins,
		aimAngleDeg:   defaultAngle,
		online:        false,
	}
}

func (r *Room) hasBossLocked() bool {
	for _, f := range r.fishes {
		if f.species.IsBoss {
			return true
		}
	}
	return false
}

func (r *Room) spawnWaveLocked(nowMs uint64, count int, includeBoss bool) *fishingpb.FishSpawnBatch {
	batch := &fishingpb.FishSpawnBatch{
		RoomId:       r.id,
		ServerTimeMs: nowMs,
	}
	span := int(r.seaCfg.MaxSpecies - r.seaCfg.MinSpecies + 1)
	if span < 1 {
		span = 1
	}

	for i := 0; i < count; i++ {
		var sp FishSpecies
		if includeBoss && i == 0 {
			sp = SpeciesByIndex(r.seaCfg.BossIndex)
			batch.BossIncoming = true
			batch.BossActorId = sp.ActorID
		} else {
			idx := r.seaCfg.MinSpecies + uint32(r.rng.Intn(span))
			sp = SpeciesByIndex(idx)
		}

		r.nextFishID++
		fid := r.nextFishID
		leftToRight := r.rng.Intn(2) == 0
		sx := float32(-1080)
		ex := float32(1080)
		if !leftToRight {
			sx, ex = ex, sx
		}
		sy := float32(-260 + r.rng.Intn(520))
		cy := float32(-300 + r.rng.Intn(600))
		ey := float32(-260 + r.rng.Intn(520))
		cx := float32(-240 + r.rng.Intn(480))
		durMs := uint32(13000 + r.rng.Intn(9000))
		if sp.IsBoss {
			durMs = 26000
		}

		info := &fishingpb.FishEntityInfo{
			FishId:       fid,
			SpeciesIndex: sp.Index,
			ActorId:      sp.ActorID,
			PathId:       uint32(1 + r.rng.Intn(12)),
			SpawnTimeMs:  nowMs,
			DurationMs:   durMs,
			Multiplier:   sp.Multiplier,
			IsBoss:       sp.IsBoss,
			MaxHp:        sp.MaxHP,
			CurHp:        sp.MaxHP,
			StartX:       sx,
			StartY:       sy,
			CtrlX:        cx,
			CtrlY:        cy,
			EndX:         ex,
			EndY:         ey,
		}
		r.fishes[fid] = &fishRecord{
			info:      info,
			species:   sp,
			expiresAt: time.Now().Add(time.Duration(durMs+8000) * time.Millisecond),
		}
		batch.Fishes = append(batch.Fishes, info)
	}
	return batch
}

func (r *Room) buildSnapshotLocked(nowMs uint64) *fishingpb.FishingTableSnapshot {
	snap := &fishingpb.FishingTableSnapshot{
		RoomId:        r.id,
		SeaZone:       r.seaCfg.Zone,
		ServerTimeMs:  nowMs,
		FrozenUntilMs: r.frozenUntilMs,
		MinBet:        r.seaCfg.MinBet,
		MaxBet:        r.seaCfg.MaxBet,
	}
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied {
			snap.Seats = append(snap.Seats, r.seats[i].toProto(i))
		}
	}
	for _, f := range r.fishes {
		snap.Fishes = append(snap.Fishes, f.info)
	}
	return snap
}

func (s *seatRecord) toProto(idx uint32) *fishingpb.FishingSeatInfo {
	return &fishingpb.FishingSeatInfo{
		SeatIndex:     idx,
		PlayerId:      s.playerID,
		DisplayName:   s.displayName,
		PortraitIndex: s.portraitIndex,
		CannonId:      s.cannonID,
		CannonBet:     s.cannonBet,
		Coins:         s.coins,
		AimAngleDeg:   s.aimAngleDeg,
		Online:        s.online,
		GuardUntilMs:  s.guardUntilMs,
		LockedFishId:  s.lockedFishID,
	}
}

func (r *Room) allSendersLocked() []Sender {
	var out []Sender
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied && r.seats[i].sender != nil {
			out = append(out, r.seats[i].sender)
		}
	}
	return out
}

func (r *Room) otherSendersLocked(exclude uint32) []Sender {
	var out []Sender
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if i != exclude && r.seats[i].occupied && r.seats[i].sender != nil {
			out = append(out, r.seats[i].sender)
		}
	}
	return out
}

func broadcast(senders []Sender, msg proto.Message) {
	for _, s := range senders {
		_ = s.SendProto(msg)
	}
}
