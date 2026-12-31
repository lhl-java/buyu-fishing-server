package room

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"buyu_fishing/internal/platform"
	"buyu_fishing/internal/player"
	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

const (
	MaxSeatsPerRoom        = 4
	DefaultStartCoins      = int64(20000)
	TicketTTLSec           = 120
	FreezeDurationMs       = 5000
	GuardDurationMs        = 10000
	FeverDurationMs        = 8000
	BountyDurationMs       = 45000
	MaxActiveFishes        = 20
	MinFireIntervalMs      = 80
	MinFeverFireIntervalMs = 45
	CoopFocusWindowMs      = 2500
	BossAttackIntervalMs   = 9000

	// Playable Classical Daoist Hero portrait indices (0..5 = default Harbor/Dao Child)
	HeroPortraitGuanYu     = uint32(6)  // 三国·关羽：青龙斩王（Boss/大鱼伤害+12%，合击额外+10%）
	HeroPortraitLuZhishen  = uint32(7)  // 水浒·鲁智深：禅杖破浪（护持13秒且反震彩金翻倍，灵爆清场+1）
	HeroPortraitSunWukong  = uint32(8)  // 西游·孙悟空：大圣神通（紫电连锁+1目标，金鱼王/悬赏额外+2碎片与+15%彩金）
	HeroPortraitZhugeLiang = uint32(9)  // 三国·诸葛亮：卧龙奇门（技能灵币消耗-25%，冰封持续6.5秒）
	HeroPortraitZhaoYun    = uint32(10) // 三国·赵云：常山银枪（狂暴持续10秒，狂暴Boss伤害额外+12%）
	HeroPortraitLinChong   = uint32(11) // 水浒·林冲：风雪枪魂（中大鱼捕获率+10%，仙气蓄力+15%）
	HeroPortraitWuSong     = uint32(12) // 水浒·武松：伏虎劲力（Boss/高倍鱼收益+12%，护持反震额外+15仙气）
	HeroPortraitZhuBajie   = uint32(13) // 西游·猪八戒：天蓬招财（常规灵鱼收益+10%，额外+1灵贝）
	HeroPortraitNeZha      = uint32(14) // 西游·哪吒：风火乾坤（连锁/灵爆收益+15%，灵爆对Boss破甲+35%）
)

var QuickEmoteTexts = map[string]string{
	"focus-boss": "集火 Boss！别放跑了！",
	"ice-now":    "快放冰封定住鱼群！",
	"nice":       "好枪法，漂亮！",
	"haha":       "哈哈，大丰收！",
	"thanks":     "多谢道友相助！",
	"hold-on":    "稳住炮倍，鱼潮快来了！",
}

type Sender interface {
	SendProto(msg proto.Message) error
	Close() error
}

type RoomSummary struct {
	RoomID        uint64 `json:"room_id"`
	RoomCode      string `json:"room_code"`
	SeaZone       uint32 `json:"sea_zone"`
	SeaName       string `json:"sea_name"`
	OccupiedSeats int    `json:"occupied_seats"`
	MaxSeats      int    `json:"max_seats"`
	MinBet        uint32 `json:"min_bet"`
	MaxBet        uint32 `json:"max_bet"`
}

type catchBucket struct {
	actorID    string
	count      uint32
	totalCoins int64
}

type seatRecord struct {
	occupied       bool
	playerID       uint64
	displayName    string
	portraitIndex  uint32
	cannonID       uint32
	cannonLevel    uint32
	cannonPowerPct uint32
	cannonBet      uint32
	initialCoins   int64
	walletSynced   int64 // seat coins already reflected in the player.Store wallet
	coins          int64
	aimAngleDeg    float32
	online         bool
	guardUntilMs   uint64
	lockedFishID   uint64
	spiritEnergy   uint32
	feverUntilMs   uint64
	comboCount     uint32
	lastFireMs     uint64
	shotsFired     uint32
	coinsSpent     int64
	coinsWon       int64
	shardsGained   uint32
	shellsGained   uint32
	totalCaught    uint32
	swordReady     bool
	isBot          bool
	bot            *botBrainState
	avatarFrameID     string
	roomThemeID       string
	titleBadge        string
	equippedSeaSeal   uint32 // 1..4 free single-slot Sea Seal
	parryStreakStacks uint32 // 0..5 growing Boss-counter stacks (+8% Boss dmg/stack)
	laserReady          bool
	laserBet            uint32
	roguePerks          []string
	pendingRogueOffer   []string
	rogueOfferExpiresMs uint64
	nextRogueMilestone  uint32
	bonusGame           *bonusEggGameState
	lastBonusEggMs      uint64
	catches             map[uint32]*catchBucket
	sender              Sender
}

type bulletRecord struct {
	bulletID  uint64
	seatIndex uint32
	playerID  uint64
	bet       uint32
	powerPct  uint32
	fever     bool
	fromSword bool
	expiresAt time.Time
}

type fishRecord struct {
	info            *fishingpb.FishEntityInfo
	species         FishSpecies
	expiresAt       time.Time
	bossDamages     map[uint64]uint32 // playerID -> cumulative damage on Boss
	recentHitters   map[uint64]uint64 // playerID -> last hit timestamp ms (for Co-op Focus Combo)
	nextAttackMs    uint64            // next Boss enraged tidal counter-attack impact timestamp
	attackWarnSent  bool              // whether 2.5s pre-attack warning telegraph was broadcast for this cycle
	exposedPct      uint32            // 0 / 20 / 35 Boss Expose vulnerability percentage
	exposedUntilMs  uint64            // Boss Expose expiration timestamp ms
	bossSpent       int64             // coins humans actually bet on this Boss; caps its loot pool
}

type Room struct {
	duelMu          sync.Mutex // serialize PK code issuance without nesting room and manager locks
	mu              sync.Mutex
	id              uint64
	seaCfg          SeaConfig
	seats           [MaxSeatsPerRoom]seatRecord
	fishes          map[uint64]*fishRecord
	bullets         map[uint64]*bulletRecord
	swords          map[uint64]*swordRecord
	redPackets      map[uint64]*redPacketRecord
	activeBounty    *fishingpb.TableBountyInfo
	activeBond         *fishingpb.FactionBondInfo
	activeRace         *fishingpb.FishingRaceState
	tournament         *tournamentRoomState
	rotation           *rotationRoomState
	isPrivate          bool
	hostPlayerID       uint64
	allowBots          bool
	hostRoomThemeID    string
	hostRoomThemeOwner string
	frozenUntilMs      uint64
	waveCount       uint64
	rng             *rand.Rand
	nextFishID      uint64
	nextBulletID    uint64
	nextBountyID    uint64
	nextSwordID     uint64
	nextWheelID     uint64
	nextRedPacketID uint64
	nextRaceID       uint64
	nextBotSeq       uint64
	botHits          []pendingBotHit
	botPendingEmotes []pendingBotEmote
	botNextFillMs    uint64
	botLastEmoteMs   uint64

	// V6 Signature Modes & Async Dual-Brain PVE fields
	roomCode           string
	roomSeed           int64
	coopResonancePct   uint32
	coopContributors   map[uint32]uint64
	lastCoopUltimateMs uint64
	workshopTemplate   *PveWorkshopTemplate
	blitz              *BlitzRoomState
	activeMacro        *MacroDirective
	slowBrainInFlight  bool
	nextSlowBrainAtMs  uint64
}

type Manager struct {
	mu                sync.Mutex
	secret            []byte
	bridge            platform.Bridge
	store             *player.Store
	advisor           *FreeLLMAdvisor
	rooms             map[uint64]*Room
	roomCodes         map[string]uint64
	shareWriter       sync.Mutex
	archive           *shareArchive
	workshopTemplates map[string]*PveWorkshopTemplate
	seedDuels         map[string]*SeedDuelRecord
	nextRoomID           atomic.Uint64
	nextTournamentID     atomic.Uint64
	settleSeq            atomic.Uint64
	bootNonce            int64 // keeps settlement idempotency keys unique across restarts
	factionLeylineScores [3]atomic.Uint32 // [ThreeKingdoms, Liangshan, JourneyWest]
	stopCh               chan struct{}
	stopOnce      sync.Once
	Deterministic bool
}

func NewManager(ticketSecret string, bridge platform.Bridge, store *player.Store) *Manager {
	if ticketSecret == "" {
		ticketSecret = "buyu-dev-fishing-ticket-secret"
	}
	if bridge == nil {
		bridge = platform.NewMemoryBridge(DefaultStartCoins)
	}
	if store == nil {
		store = player.NewStore("")
	}
	m := &Manager{
		secret:  []byte(ticketSecret),
		bridge:  bridge,
		store:   store,
		advisor: NewFreeLLMAdvisor(""),
		rooms:   make(map[uint64]*Room),
		stopCh:  make(chan struct{}),
	}
	m.initSignatureRegistriesLocked()
	m.bootNonce = time.Now().UnixNano()
	m.nextRoomID.Store(1000)
	m.nextTournamentID.Store(5000)
	go m.waveLoop()
	go m.botLoop()
	return m
}

func (m *Manager) Store() *player.Store { return m.store }

// FindRoomForTest returns the room pointer for deterministic unit tests.
func (m *Manager) FindRoomForTest(roomID uint64) *Room {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rooms[roomID]
}

func (m *Manager) FreeLLMStatus() []ProviderStatusView {
	if m.advisor == nil {
		return nil
	}
	return m.advisor.StatusViews()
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
		if r.tournament != nil || r.isPrivate {
			continue
		}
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
			if r.seats[i].occupied && !r.seats[i].isBot {
				occ++
			}
		}
		out = append(out, RoomSummary{
			RoomID:        r.id,
			RoomCode:      r.roomCode,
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

// JoinRoomOptions controls optional private friend table creation and AI companion fill.
type JoinRoomOptions struct {
	PrivateRoom  bool
	AllowBots    *bool
	TemplateCode string
}

func (m *Manager) GetRoomMeta(roomID uint64) (isPrivate bool, hostPlayerID uint64, allowBots bool) {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return false, 0, true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.isPrivate, r.hostPlayerID, r.allowBots
}

func (m *Manager) AllocateSeat(ctx context.Context, req *fishingpb.JoinSeaRequest, host string, tcpPort, wsPort uint32) (*fishingpb.JoinSeaResponse, error) {
	return m.AllocateSeatWithOptions(ctx, req, JoinRoomOptions{}, host, tcpPort, wsPort)
}

func (m *Manager) AllocateSeatWithOptions(ctx context.Context, req *fishingpb.JoinSeaRequest, opts JoinRoomOptions, host string, tcpPort, wsPort uint32) (*fishingpb.JoinSeaResponse, error) {
	if req == nil || req.PlayerId == 0 {
		return nil, errors.New("player_id is required")
	}
	seaZone := req.SeaZone
	cfg, ok := SeaConfigs[seaZone]
	if !ok {
		seaZone = fishingpb.FishingSeaZone_SEA_SHALLOW
		cfg = SeaConfigs[seaZone]
	}
	desiredRot := req.RotationMode
	if desiredRot < fishingpb.RotationMode_ROTATION_MODE_NONE || desiredRot > fishingpb.RotationMode_ROTATION_MODE_FACTION_LEYLINE {
		desiredRot = fishingpb.RotationMode_ROTATION_MODE_NONE
	}
	reusable := func(r *Room) bool { // r.mu held
		if opts.PrivateRoom && req.PreferredRoomId == 0 {
			return false // creating a fresh private room
		}
		return (req.PreferredRoomId == 0 || r.id == req.PreferredRoomId) &&
			(req.PreferredRoomId != 0 || (r.seaCfg.Zone == seaZone && r.rotationModeLocked() == desiredRot && !r.isPrivate))
	}
	// Settle other tables first so the new seat starts from the up-to-date wallet.
	m.releaseStaleSeats(req.PlayerId, reusable)

	prof := m.store.GetOrCreate(req.PlayerId, req.DisplayName, req.PortraitIndex)
	startCoins := prof.Coins // standalone: the player.Store wallet is the only authority
	if _, local := m.bridge.(*platform.MemoryBridge); !local {
		bal, err := m.bridge.LoadBalance(ctx, req.PlayerId)
		if err != nil {
			return nil, fmt.Errorf("platform balance unavailable: %w", err)
		}
		startCoins = bal
	}
	cLevel, cPower := m.store.GetCannonLevelAndPower(req.PlayerId, prof.EquippedCannon)

	m.mu.Lock()
	defer m.mu.Unlock()

	var chosen *Room
	var seatIdx uint32

	for _, r := range m.rooms {
		if r.tournament != nil {
			continue
		}
		if opts.PrivateRoom && req.PreferredRoomId == 0 {
			break // Explicitly creating a fresh private friend room
		}
		r.mu.Lock()
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if r.seats[i].occupied && r.seats[i].playerID == req.PlayerId && !r.seats[i].isBot && reusable(r) {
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

	if chosen == nil && req.PreferredRoomId != 0 {
		if r, exists := m.rooms[req.PreferredRoomId]; exists && r.tournament == nil { // tournaments only via EnrollTournament
			nowMs := m.nowMs()
			var evictedUpd *fishingpb.FishingSeatUpdate
			var evictedBond *fishingpb.FishingFactionBondUpdate
			var targets []Sender
			r.mu.Lock()
			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				if !r.seats[i].occupied {
					chosen = r
					seatIdx = i
					r.reserveSeatLocked(i, req.PlayerId, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, cLevel, cPower, startCoins)
					break
				}
			}
			if chosen == nil {
				if idx, ok := func() (uint32, bool) {
					eIdx, eOk, sUpd, bUpd := r.evictOneBotLocked(nowMs)
					evictedUpd, evictedBond = sUpd, bUpd
					return eIdx, eOk
				}(); ok {
					chosen = r
					seatIdx = idx
					r.reserveSeatLocked(idx, req.PlayerId, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, cLevel, cPower, startCoins)
					targets = r.allSendersLocked()
				}
			}
			r.mu.Unlock()
			if evictedUpd != nil {
				broadcast(targets, evictedUpd)
			}
			if evictedBond != nil {
				broadcast(targets, evictedBond)
			}
		}
	}

	if chosen == nil && !opts.PrivateRoom {
		nowMs := m.nowMs()
		// Smart tier/cannon-proximity room ranking (prefers close power rooms with live humans, zero queue deadlock)
		type roomCand struct {
			r     *Room
			score int
		}
		var cands []roomCand
		for _, r := range m.rooms {
			if r.tournament != nil || r.isPrivate || r.seaCfg.Zone != seaZone {
				continue
			}
			r.mu.Lock()
			if r.rotationModeLocked() == desiredRot {
				cands = append(cands, roomCand{r: r, score: r.matchProximityScoreLocked(cPower)})
			}
			r.mu.Unlock()
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].score != cands[j].score {
				return cands[i].score < cands[j].score
			}
			return cands[i].r.id < cands[j].r.id
		})
		for _, c := range cands {
			r := c.r
			var evictedUpd *fishingpb.FishingSeatUpdate
			var evictedBond *fishingpb.FishingFactionBondUpdate
			var targets []Sender
			r.mu.Lock()
			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				if !r.seats[i].occupied {
					chosen = r
					seatIdx = i
					r.reserveSeatLocked(i, req.PlayerId, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, cLevel, cPower, startCoins)
					r.seats[i].equippedSeaSeal = prof.EquippedSeaSeal
					break
				}
			}
			if chosen == nil {
				if idx, ok := func() (uint32, bool) {
					eIdx, eOk, sUpd, bUpd := r.evictOneBotLocked(nowMs)
					evictedUpd, evictedBond = sUpd, bUpd
					return eIdx, eOk
				}(); ok {
					chosen = r
					seatIdx = idx
					r.reserveSeatLocked(idx, req.PlayerId, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, cLevel, cPower, startCoins)
					r.seats[idx].equippedSeaSeal = prof.EquippedSeaSeal
					targets = r.allSendersLocked()
				}
			}
			r.mu.Unlock()
			if evictedUpd != nil {
				broadcast(targets, evictedUpd)
			}
			if evictedBond != nil {
				broadcast(targets, evictedBond)
			}
			if chosen != nil {
				break
			}
		}
	}

	if chosen == nil {
		id := m.nextRoomID.Add(1)
		nowMs := m.nowMs()
		allowBots := true
		if opts.AllowBots != nil {
			allowBots = *opts.AllowBots
		}
		r := &Room{
			id:           id,
			seaCfg:       cfg,
			isPrivate:    opts.PrivateRoom,
			hostPlayerID: req.PlayerId,
			allowBots:    allowBots,
			fishes:       make(map[uint64]*fishRecord),
			bullets:      make(map[uint64]*bulletRecord),
			swords:       make(map[uint64]*swordRecord),
			redPackets:   make(map[uint64]*redPacketRecord),
			rng:          rand.New(rand.NewSource(time.Now().UnixNano() + int64(id))),
		}
		r.initRotationLocked(nowMs, desiredRot)
		m.assignRoomCodeLocked(r)
		if opts.TemplateCode != "" {
			if tpl, exists := m.workshopTemplates[normalizeCode(opts.TemplateCode)]; exists && tpl != nil {
				cp := *tpl
				r.workshopTemplate = &cp
			}
		}
		r.reserveSeatLocked(0, req.PlayerId, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, cLevel, cPower, startCoins)
		r.seats[0].equippedSeaSeal = prof.EquippedSeaSeal
		r.spawnWaveLocked(nowMs, 8, false)
		r.startNewBountyLocked(nowMs)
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

// SpawnBossNow is an explicit helper (used by waves and tests) to trigger a Co-op Boss raid.
func (m *Manager) SpawnBossNow(roomID uint64) *fishingpb.FishEntityInfo {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	batch := r.spawnWaveLocked(nowMs, 1, true)
	targets := r.allSendersLocked()
	r.mu.Unlock()
	if len(batch.Fishes) == 0 {
		return nil
	}
	broadcast(targets, batch)
	return batch.Fishes[0]
}

// SpawnSpecialFishNow spawns a special function fish (Chain Lightning / Shockwave Bomb / Golden Lucky).
func (m *Manager) SpawnSpecialFishNow(roomID uint64, tag fishingpb.FishSpecialTag) *fishingpb.FishEntityInfo {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	batch := r.spawnWaveLocked(nowMs, 1, false)
	if len(batch.Fishes) > 0 {
		batch.Fishes[0].SpecialTag = tag
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()
	if len(batch.Fishes) == 0 {
		return nil
	}
	broadcast(targets, batch)
	return batch.Fishes[0]
}

// TriggerBossAttackNow triggers an active Boss's tidal shockwave counter-attack immediately (used by tick & tests).
func (m *Manager) TriggerBossAttackNow(roomID uint64) *fishingpb.FishingBossAttackBroadcast {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	var out *fishingpb.FishingBossAttackBroadcast
	var rotMsg *fishingpb.FishingRotationBroadcast
	for _, f := range r.fishes {
		if f.species.IsBoss && f.info.CurHp > 0 {
			out = r.executeBossAttackLocked(f, nowMs)
			if r.rotation != nil && r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT && out.GuardedCount == 0 {
				rotMsg = &fishingpb.FishingRotationBroadcast{
					RoomId:       r.id,
					Rotation:     r.buildRotationProtoLocked(nowMs, m),
					ServerTimeMs: nowMs,
				}
			}
			break
		}
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()
	if out != nil && len(targets) > 0 {
		broadcast(targets, out)
		if rotMsg != nil {
			broadcast(targets, rotMsg)
		}
	}
	return out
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
	equippedSeal := m.store.GetEquippedSeaSeal(playerID)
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
	seat.equippedSeaSeal = equippedSeal
	seat.avatarFrameID, seat.roomThemeID, seat.titleBadge = m.store.GetEquippedCosmetics(playerID)
	if r.rotation != nil && r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY && !r.rotation.cloneVoting && r.rotation.cloneCannonID >= 1 {
		seat.cannonID = r.rotation.cloneCannonID
	}
	if seat.sender != nil && seat.sender != sender {
		_ = seat.sender.Close()
	}
	seat.sender = sender
	seat.online = true
	seaZone := uint32(r.seaCfg.Zone)
	var botEvicts []*fishingpb.FishingSeatUpdate
	if humans, bots := r.countSeatsLocked(); humans >= 2 && bots > 0 {
		botEvicts, _ = r.reconcileBotsLocked(nowMs, true)
	}
	bondUpdate := r.recomputeBondLocked(nowMs)
	snapshot := r.buildSnapshotLocked(nowMs, m)
	update := &fishingpb.FishingSeatUpdate{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		Occupied:     true,
		Seat:         seat.toProto(seatIdx),
		ServerTimeMs: nowMs,
	}
	others := r.otherSendersLocked(seatIdx)
	r.mu.Unlock()

	m.store.SetPresence(playerID, true, seaZone, roomID)
	for _, be := range botEvicts {
		broadcast(others, be)
	}
	broadcast(others, update)
	if bondUpdate != nil {
		broadcast(others, bondUpdate)
	}

	return r, seatIdx, &fishingpb.FishingTokenVerifyResponse{
		Success:      true,
		SeatIndex:    seatIdx,
		ServerTimeMs: nowMs,
		Snapshot:     snapshot,
	}
}

// takeWalletDeltaLocked returns the seat's coin change since the last wallet sync and marks it synced.
// Tournament and Blitz chips never touch the wallet, including intermediate
// wheel, red-packet and race payouts before a player leaves the table.
func (r *Room) takeWalletDeltaLocked(idx uint32) int64 {
	if r.tournament != nil || r.usesPracticeChips() || idx >= MaxSeatsPerRoom || r.seats[idx].isBot {
		return 0
	}
	s := &r.seats[idx]
	d := s.coins - s.walletSynced
	s.walletSynced = s.coins
	return d
}

// releaseStaleSeats settles and frees every non-tournament seat pid holds that this join will not reuse,
// so one wallet never backs two live tables.
func (m *Manager) releaseStaleSeats(pid uint64, reusable func(r *Room) bool) {
	type held struct {
		r      *Room
		idx    uint32
		sender Sender
	}
	var stale []held
	m.mu.Lock()
	for _, r := range m.rooms {
		if r.tournament != nil {
			continue
		}
		r.mu.Lock()
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if s := &r.seats[i]; s.occupied && !s.isBot && s.playerID == pid && !reusable(r) {
				stale = append(stale, held{r, i, s.sender})
			}
		}
		r.mu.Unlock()
	}
	m.mu.Unlock()
	for _, h := range stale {
		m.Detach(h.r, h.idx, h.sender, true)
		if h.sender != nil {
			_ = h.sender.Close()
		}
	}
}

// HasLiveWalletSeat reports whether pid's wallet is currently backing a non-tournament table seat.
func (m *Manager) HasLiveWalletSeat(pid uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rooms {
		if r.tournament != nil {
			continue
		}
		r.mu.Lock()
		for i := uint32(0); i < MaxSeatsPerRoom; i++ {
			if s := &r.seats[i]; s.occupied && !s.isBot && s.playerID == pid {
				r.mu.Unlock()
				return true
			}
		}
		r.mu.Unlock()
	}
	return false
}

// TargetRTP caps the expected coins returned per coin bet on any single shot or skill strike,
// so no choice of target, hero, buff or bet switch can beat the house.
const TargetRTP = 0.95

// capCaptureProb clamps prob so prob*expectedReward + refund stays within TargetRTP*cost.
func capCaptureProb(prob float64, cost, expectedReward, refund int64) float64 {
	if expectedReward <= 0 {
		return prob
	}
	budget := TargetRTP*float64(cost) - float64(refund)
	if budget <= 0 {
		return 0
	}
	if limit := budget / float64(expectedReward); prob > limit {
		return limit
	}
	return prob
}

// sweepRewardEstimateLocked upper-bounds the extra payout of a chain-lightning / shockwave fish:
// up to 5 swept fish at the room's average multiplier, with the largest sweep bonus stack (~1.6x).
func (r *Room) sweepRewardEstimateLocked(exceptID uint64, bet uint32) int64 {
	var sum, n int64
	for id, f := range r.fishes {
		if id != exceptID && !f.species.IsBoss {
			sum += int64(f.species.Multiplier)
			n++
		}
	}
	if n == 0 {
		return 0
	}
	sweep := n
	if sweep > 5 {
		sweep = 5
	}
	return int64(bet) * sum / n * sweep * 16 / 10
}

// bagItemCoinValue is the coin shop price of one skill charm, used as its EV budget so a charm bought
// cheaply never yields a max-bet skill's worth of loot.
func bagItemCoinValue(itemID string) int64 {
	for _, it := range player.ShopCatalog {
		if it.GrantItemID == itemID && it.Currency == "coins" && it.GrantCount > 0 {
			return it.Price / int64(it.GrantCount)
		}
	}
	return 0
}

func (m *Manager) Detach(r *Room, seatIdx uint32, sender Sender, releaseSeat bool) *fishingpb.FishingLeaveTableResponse {
	if r == nil || seatIdx >= MaxSeatsPerRoom {
		return &fishingpb.FishingLeaveTableResponse{Success: true}
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if seat.sender != sender { // stale or replaced session never settles or frees someone else's seat
		r.mu.Unlock()
		return &fishingpb.FishingLeaveTableResponse{Success: true, FinalCoins: seat.coins}
	}
	pid := seat.playerID
	finalCoins := seat.coins
	delta := seat.coins - seat.initialCoins
	seat.initialCoins = seat.coins
	walletDelta := r.takeWalletDeltaLocked(seatIdx)

	resp := &fishingpb.FishingLeaveTableResponse{
		Success:      true,
		FinalCoins:   finalCoins,
		ShotsFired:   seat.shotsFired,
		CoinsSpent:   seat.coinsSpent,
		CoinsWon:     seat.coinsWon,
		ShardsGained: seat.shardsGained,
		ShellsGained: seat.shellsGained,
		TotalCaught:  seat.totalCaught,
	}
	for spIdx, bucket := range seat.catches {
		resp.Catches = append(resp.Catches, &fishingpb.CaughtSpeciesCount{
			SpeciesIndex: spIdx,
			ActorId:      bucket.actorID,
			Count:        bucket.count,
			TotalCoins:   bucket.totalCoins,
		})
	}
	sort.Slice(resp.Catches, func(i, j int) bool { return resp.Catches[i].TotalCoins > resp.Catches[j].TotalCoins })

	seat.sender = nil
	seat.online = false
	if releaseSeat {
		seat.occupied = false
		seat.playerID = 0
		seat.swordReady = false
		seat.resetTableCasualExtras()
	}
	if humans, bots := r.countSeatsLocked(); humans == 0 && bots > 0 {
		_, _ = r.reconcileBotsLocked(nowMs, true)
	}
	bondUpdate := r.recomputeBondLocked(nowMs)
	update := &fishingpb.FishingSeatUpdate{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		Occupied:     seat.occupied,
		Seat:         seat.toProto(seatIdx),
		ServerTimeMs: nowMs,
	}
	isSpecialAmmoRoom := r.tournament != nil || r.usesPracticeChips()
	others := r.allSendersLocked()
	r.mu.Unlock()

	if pid != 0 {
		m.store.SetPresence(pid, false, 0, 0)
		if releaseSeat {
			m.store.ExpireMatchTrials(pid)
		}
		// Tournament, workshop & Blitz Climax rooms use dedicated fair chips; never overwrite main wallet with mode chips!
		if !isSpecialAmmoRoom {
			m.store.AddCoins(pid, walletDelta)
			seq := m.settleSeq.Add(1)
			reason := "disconnect_checkpoint"
			if releaseSeat {
				reason = "leave_table"
			}
			_, _ = m.bridge.CommitSettlement(context.Background(), platform.SettlementCommit{
				IdempotencyKey: fmt.Sprintf("%d:%d:%d:%d", m.bootNonce, r.id, pid, seq),
				RoomID:         r.id,
				PlayerID:       pid,
				DeltaCoins:     delta,
				FinalCoins:     finalCoins,
				Reason:         reason,
			})
		}
	}
	broadcast(others, update)
	if bondUpdate != nil {
		broadcast(others, bondUpdate)
	}
	return resp
}

func (m *Manager) HandleFire(r *Room, seatIdx uint32, req *fishingpb.FishingFireRequest) (*fishingpb.FishingErrorNotify, bool) {
	nowMs := m.nowMs()
	r.mu.Lock()
	if r.blitz != nil && (r.blitz.Settled || nowMs >= r.blitz.EndsAtMs) {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 409, Message: "极速局已结束"}, false
	}
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 403, Message: "seat not occupied"}, false
	}
	feverActive := seat.feverUntilMs > nowMs
	minInterval := uint64(MinFireIntervalMs)
	if feverActive {
		minInterval = MinFeverFireIntervalMs
	}
	if !m.Deterministic && seat.lastFireMs > 0 && nowMs-seat.lastFireMs < minInterval {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 429, Message: "开炮频率过快"}, false
	}
	bet := int64(seat.cannonBet)
	if seat.coins < bet {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 4001, Message: "灵币不足，请降低炮倍或打开背包使用钱袋"}, false
	}
	seat.coins -= bet
	seat.coinsSpent += bet
	seat.shotsFired++
	seat.aimAngleDeg = req.AimAngleDeg
	seat.lastFireMs = nowMs
	pid := seat.playerID
	coopReadyEv := r.addCoopResonanceLocked(seatIdx, 4, nowMs)

	r.nextBulletID++
	bid := r.nextBulletID
	r.bullets[bid] = &bulletRecord{
		bulletID:  bid,
		seatIndex: seatIdx,
		playerID:  seat.playerID,
		bet:       seat.cannonBet,
		powerPct:  seat.cannonPowerPct,
		fever:     feverActive,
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
		FeverActive:    feverActive,
		ServerTimeMs:   nowMs,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if !r.usesPracticeChips() {
		m.store.RecordShot(pid)
	}
	broadcast(targets, msg)
	if coopReadyEv != nil {
		broadcast(targets, coopReadyEv)
	}
	return nil, true
}

func (m *Manager) HandleHit(r *Room, seatIdx uint32, req *fishingpb.FishingHitRequest) {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	bullet, okB := r.bullets[req.BulletId]
	if okB && bullet.seatIndex == seatIdx {
		delete(r.bullets, req.BulletId)
	} else if sw, okS := r.swords[req.BulletId]; okS && sw.seatIndex == seatIdx && !sw.bursted && sw.pierceLeft > 0 {
		sw.pierceLeft--
		bullet = &bulletRecord{
			bulletID:  sw.swordID,
			seatIndex: sw.seatIndex,
			playerID:  sw.playerID,
			bet:       sw.bet,
			powerPct:  sw.powerPct + 35,
			fever:     true,
			fromSword: true,
		}
	} else {
		r.mu.Unlock()
		return
	}

	fish, okF := r.fishes[req.FishId]
	if !okF {
		r.mu.Unlock()
		return
	}
	// The client names the fish it hit: only accept fish that are actually on the shared stage right now
	// (generous margin for latency and sprite size). The bullet stays consumed either way.
	if fx, fy, _, _ := evalFishPosition(fish.info, nowMs, r.frozenUntilMs); fish.info.SpawnTimeMs > nowMs+300 || math.Abs(fx) > 1160 || math.Abs(fy) > 700 {
		r.mu.Unlock()
		return
	}

	captured := false
	var reward int64
	var dropShards, dropShells uint32
	bountyClaimed := false
	var bossSettle *fishingpb.FishingBossSettleBroadcast
	var bountyNotify *fishingpb.FishingBountyNotify
	var swordReadyNotify *fishingpb.FishingSwordReadyNotify
	var wheelBroadcast *fishingpb.FishingFortuneWheelBroadcast
	var wheelShards uint32
	var raceUpdate *fishingpb.FishingRaceBroadcast
	var racePts uint32
	var triggeredSpecial fishingpb.FishSpecialTag
	var chainFishIDs []uint64
	var casualTableEvents []*fishingpb.FishingEmoteBroadcast
	type directEmoteMsg struct {
		sender Sender
		msg    *fishingpb.FishingEmoteBroadcast
	}
	var casualDirectEvents []directEmoteMsg
	var coopFocusCount uint32
	var seaSealRefund int64
	hitExposedBoss := false
	activeBond := r.activeBondTypeLocked()
	weeklyAffix := r.weeklyAffixLocked()
	rotMode := r.rotationModeLocked()
	var rotationUpdate *fishingpb.FishingRotationBroadcast

	type extraCatchRecord struct {
		spIdx  uint32
		actor  string
		reward int64
	}
	var extraCatches []extraCatchRecord

	// Track distinct teammates focusing this fish within CoopFocusWindowMs (2.5s)
	if fish.recentHitters == nil {
		fish.recentHitters = make(map[uint64]uint64)
	}
	fish.recentHitters[seat.playerID] = nowMs
	for hitterID, ts := range fish.recentHitters {
		if nowMs >= ts && nowMs-ts <= CoopFocusWindowMs {
			coopFocusCount++
		} else {
			delete(fish.recentHitters, hitterID)
		}
	}

	type bossMailNotice struct {
		playerID uint64
		coins    int64
		shards   uint32
		isKiller bool
	}
	var bossMails []bossMailNotice

	if fish.species.IsBoss {
		enrageThresholdNum, enrageThresholdDen := uint32(1), uint32(2)
		if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_FIRE_FEVER {
			// 火潮·狂暴周：Boss 提前至 60% 血量进入狂暴怒态
			enrageThresholdNum, enrageThresholdDen = 6, 10
		}
		wasAboveEnrage := fish.info.CurHp*enrageThresholdDen > fish.info.MaxHp*enrageThresholdNum
		dmg := bullet.bet * (8 + bullet.powerPct/5)
		if bullet.fever {
			dmg = dmg * 13 / 10
			if seat.portraitIndex == HeroPortraitZhaoYun {
				// 赵云·常山银枪：狂暴期间对 Boss 伤害额外 +12%
				dmg = dmg * 112 / 100
			}
		}
		if seat.portraitIndex == HeroPortraitGuanYu {
			// 关羽·青龙斩王：对海域 Boss 基础伤害 +12%
			dmg = dmg * 112 / 100
		}
		if activeBond == fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS {
			// 三国齐心阵营羁绊：全桌对 Boss 伤害 +10%
			dmg = dmg * 110 / 100
		}
		// 单槽免费海印 #1：破甲海印（Boss 伤害 +12%，追踪锁定或贯海仙剑共鸣额外 +15%）
		if seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_BREAK_ARMOR) {
			dmg = dmg * 112 / 100
			if bullet.fromSword || seat.lockedFishID == fish.info.FishId {
				dmg = dmg * 115 / 100
			}
		}
		// 局内成长叠层被动「破招蓄锋」：每次成功护持反击叠加 +8% Boss 伤害（上限 5 层 = +40%）
		if seat.parryStreakStacks > 0 {
			dmg = dmg * (100 + 8*seat.parryStreakStacks) / 100
		}
		if seat.hasRoguePerk("boss_breaker") {
			dmg = dmg * 122 / 100
		}
		// 金潮·锋芒周：对 Boss 伤害 +15%
		if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_METAL_SHARP {
			dmg = dmg * 115 / 100
		}
		// 阴阳潮汐·阴潮期：大鱼与 Boss 穿甲 +25%
		if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE && r.rotation != nil && r.rotation.activePolarity == 2 {
			dmg = dmg * 125 / 100
		}
		// Boss 破绽期（+35% 全员化解 / +20% 部分化解）
		if fish.exposedPct > 0 && fish.exposedUntilMs > nowMs {
			hitExposedBoss = true
			dmg = dmg * (100 + fish.exposedPct) / 100
		}
		if coopFocusCount >= 2 {
			// 2-player focus +15%, 3-player +30%, 4-player +45% (Guan Yu adds +10% extra co-op Boss burst)
			bonusPct := 100 + 15*(coopFocusCount-1)
			if seat.portraitIndex == HeroPortraitGuanYu {
				bonusPct += 10
			}
			dmg = dmg * bonusPct / 100
		}
		if fish.bossDamages == nil {
			fish.bossDamages = make(map[uint64]uint32)
		}
		fish.bossSpent += int64(bullet.bet)
		if dmg >= fish.info.CurHp {
			fish.bossDamages[seat.playerID] += fish.info.CurHp
			fish.info.CurHp = 0
			captured = true
		} else {
			fish.bossDamages[seat.playerID] += dmg
			fish.info.CurHp -= dmg
			if wasAboveEnrage && fish.info.CurHp*enrageThresholdDen <= fish.info.MaxHp*enrageThresholdNum {
				// Entering Co-op Enrage! Give table 4.5s to notice & cast Guard before tidal counter-attack
				fish.nextAttackMs = nowMs + 4500
			}
		}
		if captured {
			// Co-op Boss Raid split: 60% by damage share across all participating seats + 40% killer jackpot!
			totalPool := int64(bullet.bet) * int64(fish.species.Multiplier)
			if coopFocusCount >= 2 {
				totalPool = totalPool * int64(100+15*(coopFocusCount-1)) / 100
			}
			if hitExposedBoss {
				totalPool = totalPool * int64(100+fish.exposedPct) / 100
				if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_METAL_SHARP {
					totalPool = totalPool * 120 / 100
				}
			}
			if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE && r.rotation != nil && r.rotation.activePolarity == 2 {
				totalPool *= 2
			}
			if seat.portraitIndex == HeroPortraitWuSong {
				// 武松·伏虎劲力：Boss 终结战利品池 +12%
				totalPool = totalPool * 112 / 100
			}
			if activeBond == fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN {
				// 梁山聚义阵营羁绊：Boss 共斗奖池 +10%（木潮周额外加成）
				bondPct := int64(110)
				if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WOOD_FORTUNE {
					bondPct = 125
				}
				totalPool = totalPool * bondPct / 100
			}
			// Pool is paid from what the table actually bet on the Boss, never from the killer's bet alone
			// (fixed HP + bet-scaled pool let a max-bet last hit cash out hundreds of times its cost).
			if capPool := int64(float64(fish.bossSpent) * TargetRTP); totalPool > capPool {
				totalPool = capPool
			}
			killerBonus := totalPool * 40 / 100
			coopPool := totalPool - killerBonus

			var totalDmg uint32
			for _, d := range fish.bossDamages {
				totalDmg += d
			}
			if totalDmg == 0 {
				totalDmg = 1
			}

			bossSettle = &fishingpb.FishingBossSettleBroadcast{
				RoomId:         r.id,
				FishId:         req.FishId,
				BossActorId:    fish.species.ActorID,
				TotalPoolCoins: totalPool,
				ServerTimeMs:   nowMs,
			}

			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				sr := &r.seats[i]
				if !sr.occupied {
					continue
				}
				d := fish.bossDamages[sr.playerID]
				if d == 0 {
					continue
				}
				share := coopPool * int64(d) / int64(totalDmg)
				isKiller := sr.playerID == seat.playerID
				if isKiller {
					share += killerBonus
					reward = share
				}
				shards := uint32(6 + (10 * d / totalDmg))
				sr.coins += share
				sr.coinsWon += share
				sr.shardsGained += shards
				if isKiller {
					dropShards = shards
				}
				bossSettle.Entries = append(bossSettle.Entries, &fishingpb.BossContributionEntry{
					SeatIndex:   i,
					PlayerId:    sr.playerID,
					DisplayName: sr.displayName,
					Damage:      d,
					CoopCoins:   share,
					DropShards:  shards,
					IsKiller:    isKiller,
				})
				if !sr.isBot {
					bossMails = append(bossMails, bossMailNotice{
						playerID: sr.playerID, coins: share / 10, shards: 3, isKiller: isKiller,
					})
				}
			}
			delete(r.fishes, req.FishId)
		}
	} else {
		prob := fish.species.BaseRate * (1.0 + float64(bullet.powerPct)/100.0)
		if bullet.fever {
			prob *= 1.15
		}
		if seat.portraitIndex == HeroPortraitGuanYu && fish.species.Multiplier >= 30 {
			prob *= 1.12
		}
		if seat.portraitIndex == HeroPortraitLinChong && fish.species.Multiplier >= 15 {
			prob *= 1.10
		}
		if coopFocusCount >= 2 && fish.species.Multiplier >= 25 {
			prob *= 1.0 + 0.10*float64(coopFocusCount-1)
		}
		if activeBond == fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS && fish.species.Multiplier >= 20 {
			prob *= 1.08
		}
		// 阴阳潮汐·倍率易势：阳潮小鱼捕获率 +25%，阴潮大鱼捕获率 +20%
		if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE && r.rotation != nil {
			if r.rotation.activePolarity == 1 && fish.species.Multiplier <= 10 {
				prob *= 1.25
			} else if r.rotation.activePolarity == 2 && fish.species.Multiplier >= 15 {
				prob *= 1.20
			}
		}
		if prob > 0.88 {
			prob = 0.88
		}
		// 单槽免费海印 #4：招财海印（命中悬赏鱼或 >=20倍大鱼返还 20% 当发炮弹灵币）
		var shotRefund int64
		if seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_FORTUNE_REFUND) &&
			(fish.info.IsBounty || fish.species.Multiplier >= 20) {
			refund := int64(bullet.bet) * 20 / 100
			if refund < 1 {
				refund = 1
			}
			shotRefund = refund
			seaSealRefund += refund
			seat.coins += refund
		}
		// Reward if caught: all deterministic payout multipliers, applied before the roll so the
		// capture chance can be capped to TargetRTP whatever target, hero or buff stack is chosen.
		caughtReward := int64(bullet.bet) * int64(fish.species.Multiplier)
		if rotMode == fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE && r.rotation != nil {
			if (r.rotation.activePolarity == 1 && fish.species.Multiplier <= 10) ||
				(r.rotation.activePolarity == 2 && fish.species.Multiplier >= 15) {
				caughtReward *= 2
			}
		}
		if bullet.fever {
			caughtReward = caughtReward * 125 / 100
		}
		if seat.portraitIndex == HeroPortraitWuSong && fish.species.Multiplier >= 25 {
			caughtReward = caughtReward * 112 / 100
		} else if seat.portraitIndex == HeroPortraitZhuBajie && fish.species.Multiplier < 25 {
			caughtReward = caughtReward * 110 / 100
		}
		if activeBond == fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN {
			// 梁山聚义阵营羁绊：全桌捕鱼爆金收益 +10%（木潮周提升至 +25%）
			bondPct := int64(110)
			if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WOOD_FORTUNE {
				bondPct = 125
			}
			caughtReward = caughtReward * bondPct / 100
		}
		if coopFocusCount >= 2 && fish.species.Multiplier >= 25 {
			caughtReward = caughtReward * int64(100+15*(coopFocusCount-1)) / 100
		}
		expected := caughtReward
		switch fish.info.SpecialTag {
		case fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY:
			expected = expected * 2 * 120 * 115 / 10000 // upper bound of the golden payout stack below
		case fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING,
			fishingpb.FishSpecialTag_FISH_SPECIAL_SHOCKWAVE_BOMB,
			FishSpecialSameSpeciesNet,
			FishSpecialVortexCrab:
			expected += r.sweepRewardEstimateLocked(req.FishId, bullet.bet)
		case FishSpecialLaserCrate:
			// Account for the free Azure Dragon Laser super-weapon value so crate capture stays within TargetRTP
			expected += int64(bullet.bet) * 35
		}
		prob = capCaptureProb(prob, int64(bullet.bet), expected, shotRefund)
		if m.Deterministic || r.rng.Float64() < prob {
			captured = true
			reward = caughtReward

			// Special Function Fish triggers!
			switch fish.info.SpecialTag {
			case fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY:
				triggeredSpecial = fish.info.SpecialTag
				reward *= 2
				if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_METAL_SHARP {
					reward = reward * 120 / 100
				}
				extraShards := uint32(3)
				if seat.portraitIndex == HeroPortraitSunWukong {
					// 孙悟空·大圣神通：招财金鱼王额外 +15% 彩金与 +2 灵玉碎片
					reward = reward * 115 / 100
					extraShards += 2
				}
				dropShards += extraShards
				dropShells += 2
				seat.shardsGained += extraShards
				seat.shellsGained += 2
			case fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING, fishingpb.FishSpecialTag_FISH_SPECIAL_SHOCKWAVE_BOMB:
				triggeredSpecial = fish.info.SpecialTag
				maxSweep := 3
				if fish.info.SpecialTag == fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING && seat.portraitIndex == HeroPortraitSunWukong {
					// 孙悟空·大圣神通：紫电连锁额外多电击 1 条鱼
					maxSweep = 4
				}
				if fish.info.SpecialTag == fishingpb.FishSpecialTag_FISH_SPECIAL_SHOCKWAVE_BOMB {
					maxSweep = 4
					if seat.portraitIndex == HeroPortraitLuZhishen {
						// 鲁智深·禅杖破浪：灵爆震海清场上限 +1 条
						maxSweep = 5
					}
				}
				if seat.hasRoguePerk("ricochet_plus") {
					maxSweep++
				}
				swept := 0
				for otherID, other := range r.fishes {
					if otherID == req.FishId {
						continue
					}
					if other.species.IsBoss {
						if fish.info.SpecialTag == fishingpb.FishSpecialTag_FISH_SPECIAL_SHOCKWAVE_BOMB && other.info.CurHp > 1 {
							// Bomb shockwave chips Boss armor without stealing last-hit settlement
							chip := bullet.bet * 15
							if seat.portraitIndex == HeroPortraitNeZha {
								// 哪吒·风火乾坤：灵爆对 Boss 破甲伤害 +35%
								chip = chip * 135 / 100
							}
							if chip >= other.info.CurHp {
								chip = other.info.CurHp - 1
							}
							if other.bossDamages == nil {
								other.bossDamages = make(map[uint64]uint32)
							}
							other.bossDamages[seat.playerID] += chip
							other.info.CurHp -= chip
						}
						continue
					}
					if swept >= maxSweep {
						break
					}
					subReward := int64(bullet.bet) * int64(other.species.Multiplier)
					if seat.portraitIndex == HeroPortraitNeZha {
						subReward = subReward * 115 / 100
					}
					if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_FIRE_FEVER {
						// 火潮·狂暴周：紫电连锁与灵爆溅射收益 +20%
						subReward = subReward * 120 / 100
					}
					if seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO) &&
						fish.info.SpecialTag == fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING {
						// 连锁海印：紫电连锁收益额外 +15%
						subReward = subReward * 115 / 100
					}
					reward += subReward
					seat.totalCaught++
					if seat.catches == nil {
						seat.catches = make(map[uint32]*catchBucket)
					}
					sb, ok := seat.catches[other.species.Index]
					if !ok {
						sb = &catchBucket{actorID: other.species.ActorID}
						seat.catches[other.species.Index] = sb
					}
					sb.count++
					sb.totalCoins += subReward
					chainFishIDs = append(chainFishIDs, otherID)
					extraCatches = append(extraCatches, extraCatchRecord{
						spIdx: other.species.Index, actor: other.species.ActorID, reward: subReward,
					})
					racePts += other.species.Multiplier
					delete(r.fishes, otherID)
					swept++
				}
			case fishingpb.FishSpecialTag_FISH_SPECIAL_SWORD_CRATE:
				triggeredSpecial = fish.info.SpecialTag
				seat.swordReady = true
				swordReadyNotify = &fishingpb.FishingSwordReadyNotify{
					RoomId:       r.id,
					SeatIndex:    seatIdx,
					PlayerId:     seat.playerID,
					DisplayName:  seat.displayName,
					ServerTimeMs: nowMs,
				}
			case FishSpecialSameSpeciesNet:
				// 一网打尽 / 大三元：优先秒杀全场所有同类鱼，同类不足时补扫同档鱼
				triggeredSpecial = FishSpecialSameSpeciesNet
				maxSweep := MaxSameSpeciesNetSweep
				if seat.hasRoguePerk("ricochet_plus") {
					maxSweep++
				}
				swept := 0
				for pass := 0; pass < 2 && swept < maxSweep; pass++ {
					if pass == 1 && swept >= 2 {
						break
					}
					for otherID, other := range r.fishes {
						if otherID == req.FishId || other.species.IsBoss || swept >= maxSweep {
							continue
						}
						if pass == 0 && other.species.Index != fish.species.Index {
							continue
						}
						if pass == 1 {
							diff := int(other.species.Multiplier) - int(fish.species.Multiplier)
							if diff < -5 || diff > 5 {
								continue
							}
						}
						sub := int64(bullet.bet) * int64(other.species.Multiplier)
						if seat.hasRoguePerk("net_magnet") {
							sub = sub * 115 / 100
						}
						reward += sub
						seat.totalCaught++
						if seat.catches == nil {
							seat.catches = make(map[uint32]*catchBucket)
						}
						sb, ok := seat.catches[other.species.Index]
						if !ok {
							sb = &catchBucket{actorID: other.species.ActorID}
							seat.catches[other.species.Index] = sb
						}
						sb.count++
						sb.totalCoins += sub
						chainFishIDs = append(chainFishIDs, otherID)
						extraCatches = append(extraCatches, extraCatchRecord{
							spIdx: other.species.Index, actor: other.species.ActorID, reward: sub,
						})
						racePts += other.species.Multiplier
						delete(r.fishes, otherID)
						swept++
					}
				}
				casualTableEvents = append(casualTableEvents, makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:same_species_net", map[string]any{
					"species": fish.species.Name,
					"count":   swept + 1,
					"coins":   reward,
				}, nowMs))
			case FishSpecialLaserCrate:
				// 青龙蓄能激光炮：锁定捕获当下炮倍（防高倍切换套利）并通知全桌就绪
				triggeredSpecial = FishSpecialLaserCrate
				seat.laserReady = true
				seat.laserBet = bullet.bet
				casualTableEvents = append(casualTableEvents, makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:laser_ready", map[string]any{
					"seat":      seatIdx,
					"player_id": seat.playerID,
					"bet":       bullet.bet,
				}, nowMs))
			case FishSpecialVortexCrab:
				// 玄涡黑洞蟹：在蟹体坐标展开太极灵涡，吸聚并爆破周边鱼群
				triggeredSpecial = FishSpecialVortexCrab
				vx, vy, _, _ := evalFishPosition(fish.info, nowMs, r.frozenUntilMs)
				maxSweep := MaxVortexSweepTargets
				if seat.hasRoguePerk("ricochet_plus") {
					maxSweep++
				}
				type vCand struct {
					id   uint64
					rec  *fishRecord
					dist float64
				}
				var vc []vCand
				for otherID, other := range r.fishes {
					if otherID == req.FishId {
						continue
					}
					ox, oy, _, _ := evalFishPosition(other.info, nowMs, r.frozenUntilMs)
					d := math.Hypot(ox-vx, oy-vy)
					if d <= r.weaponRange(VortexCaptureRadius) || m.Deterministic {
						vc = append(vc, vCand{id: otherID, rec: other, dist: d})
					}
				}
				sort.Slice(vc, func(i, j int) bool { return vc[i].dist < vc[j].dist })
				swept := 0
				for _, item := range vc {
					if item.rec.species.IsBoss {
						if item.rec.info.CurHp > 1 {
							chip := bullet.bet * 20
							if seat.hasRoguePerk("boss_breaker") {
								chip = chip * 122 / 100
							}
							if chip >= item.rec.info.CurHp {
								chip = item.rec.info.CurHp - 1
							}
							if item.rec.bossDamages == nil {
								item.rec.bossDamages = make(map[uint64]uint32)
							}
							item.rec.bossDamages[seat.playerID] += chip
							item.rec.info.CurHp -= chip
						}
						continue
					}
					if swept >= maxSweep {
						break
					}
					sub := int64(bullet.bet) * int64(item.rec.species.Multiplier)
					if seat.hasRoguePerk("net_magnet") {
						sub = sub * 115 / 100
					}
					reward += sub
					seat.totalCaught++
					if seat.catches == nil {
						seat.catches = make(map[uint32]*catchBucket)
					}
					sb, ok := seat.catches[item.rec.species.Index]
					if !ok {
						sb = &catchBucket{actorID: item.rec.species.ActorID}
						seat.catches[item.rec.species.Index] = sb
					}
					sb.count++
					sb.totalCoins += sub
					chainFishIDs = append(chainFishIDs, item.id)
					extraCatches = append(extraCatches, extraCatchRecord{
						spIdx: item.rec.species.Index, actor: item.rec.species.ActorID, reward: sub,
					})
					racePts += item.rec.species.Multiplier
					delete(r.fishes, item.id)
					swept++
				}
				casualTableEvents = append(casualTableEvents, makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:vortex_burst", map[string]any{
					"seat":     seatIdx,
					"x":        vx,
					"y":        vy,
					"count":    swept + 1,
					"coins":    reward,
					"fish_ids": chainFishIDs,
				}, nowMs))
			}

			seat.coins += reward
			seat.coinsWon += reward
			if fish.species.Multiplier >= 20 {
				sDrop := 1 + fish.species.Multiplier/25
				dropShards += sDrop
				seat.shardsGained += sDrop
			}
			if fish.species.Multiplier >= 10 {
				sShell := uint32(1)
				if seat.portraitIndex == HeroPortraitZhuBajie {
					// 猪八戒·天蓬招财：灵贝掉落额外 +1
					sShell++
				}
				dropShells += sShell
				seat.shellsGained += sShell
			}
			delete(r.fishes, req.FishId)
		}
	}

	var tournamentUpdate *fishingpb.FishingTournamentBroadcast
	if captured {
		if activeBond == fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST && (fish.species.IsBoss || fish.species.Multiplier >= 10) {
			// 齐天闹海阵营羁绊：捕获中大鱼或 Boss 额外 +1 灵玉碎片
			dropShards++
			seat.shardsGained++
		}
		if fish.species.IsBoss {
			racePts += 50
		} else {
			pts := fish.species.Multiplier
			if pts == 0 {
				pts = 1
			}
			racePts += pts
		}
		raceUpdate = r.addRaceScoreLocked(seatIdx, racePts, nowMs)
		if r.tournament != nil {
			tPts := racePts * 10
			if fish.species.IsBoss {
				tPts += 500
			} else if triggeredSpecial != fishingpb.FishSpecialTag_FISH_SPECIAL_NONE {
				tPts += 150
			}
			tournamentUpdate = r.addTournamentScoreLocked(seatIdx, tPts, nowMs)
		}

		if !m.Deterministic && (fish.species.IsBoss || (triggeredSpecial == fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY && r.rng.Intn(100) < 40)) {
			wheelBroadcast, _, _, wheelShards = r.triggerWheelLocked(seatIdx, nowMs, false)
		}

		seat.totalCaught++
		seat.comboCount++
		gainEnergy := uint32(12)
		if fish.species.IsBoss || fish.species.Multiplier >= 20 {
			gainEnergy = 40
		}
		if seat.portraitIndex < HeroPortraitGuanYu {
			// 青云道童 / 仙港渔仙·聚气仙缘：仙气蓄力 +20%
			gainEnergy = gainEnergy * 120 / 100
		} else if seat.portraitIndex == HeroPortraitLinChong {
			// 林冲·风雪枪魂：连击蓄气 +15%
			gainEnergy = gainEnergy * 115 / 100
		}
		if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_FIRE_FEVER {
			// 火潮·狂暴周：全桌仙气蓄力 +30%
			gainEnergy = gainEnergy * 130 / 100
		}
		if seat.hasRoguePerk("fever_surge") {
			gainEnergy = gainEnergy * 135 / 100
		}
		if seat.hasRoguePerk("lucky_shower") && seat.totalCaught%6 == 0 {
			gainEnergy += 15
			dropShards++
			seat.shardsGained++
		}
		seat.spiritEnergy += gainEnergy
		if seat.spiritEnergy >= 100 {
			seat.spiritEnergy = 0
			feverDur := uint64(FeverDurationMs)
			if seat.portraitIndex == HeroPortraitZhaoYun {
				// 赵云·常山银枪：狂暴持续延长至 10 秒
				feverDur = 10000
			}
			if seat.hasRoguePerk("fever_surge") {
				feverDur += 2500
			}
			seat.feverUntilMs = nowMs + feverDur
		}

		// 肉鸽免费三选一局内词条（离桌自动清零）+ 龙宫砸金蛋免费连环彩蛋
		if !seat.isBot && seat.sender != nil {
			if offerEv := r.maybeTriggerRogueOfferLocked(seatIdx, fish.species.IsBoss, nowMs); offerEv != nil {
				casualDirectEvents = append(casualDirectEvents, directEmoteMsg{sender: seat.sender, msg: offerEv})
			}
			triggerEgg := fish.species.IsBoss ||
				(fish.species.Multiplier >= 40 && (m.Deterministic || r.rng.Intn(100) < 35)) ||
				(triggeredSpecial == fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY && !m.Deterministic && r.rng.Intn(100) < 30)
			if triggerEgg {
				if eggEv := r.maybeStartBonusEggLocked(seatIdx, bullet.bet, fish.species.Name, nowMs); eggEv != nil {
					casualDirectEvents = append(casualDirectEvents, directEmoteMsg{sender: seat.sender, msg: eggEv})
				}
			}
		}

		// 三界灵脉·阵营争锋周：捕获同步计入全服阵营灵脉占领度
		if rotMode == fishingpb.RotationMode_ROTATION_MODE_FACTION_LEYLINE {
			m.recordFactionLeylinePoints(seat.portraitIndex, racePts)
			rotationUpdate = &fishingpb.FishingRotationBroadcast{
				RoomId:       r.id,
				Rotation:     r.buildRotationProtoLocked(nowMs, m),
				ServerTimeMs: nowMs,
			}
		}

		// Check Table Bounty Target claim!
		if r.activeBounty != nil && r.activeBounty.WinnerPlayerId == 0 && r.activeBounty.TargetSpeciesIdx == fish.species.Index {
			r.activeBounty.WinnerPlayerId = seat.playerID
			r.activeBounty.WinnerName = seat.displayName
			bShards := r.activeBounty.RewardShards
			bShells := r.activeBounty.RewardShells
			if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WOOD_FORTUNE {
				// 木潮·聚宝周：全桌悬赏奖励 +25%
				bShards += maxU32(1, bShards/4)
				bShells += maxU32(1, bShells/4)
			}
			if seat.portraitIndex == HeroPortraitSunWukong {
				bShards += 2
			}
			dropShards += bShards
			dropShells += bShells
			seat.shardsGained += bShards
			seat.shellsGained += bShells
			bountyClaimed = true
			bountyNotify = &fishingpb.FishingBountyNotify{
				RoomId:       r.id,
				Bounty:       r.activeBounty,
				ServerTimeMs: nowMs,
			}
		}

		if seat.catches == nil {
			seat.catches = make(map[uint32]*catchBucket)
		}
		b, ok := seat.catches[fish.species.Index]
		if !ok {
			b = &catchBucket{actorID: fish.species.ActorID}
			seat.catches[fish.species.Index] = b
		}
		b.count++
		b.totalCoins += reward
	}

	pid := seat.playerID
	spIdx := fish.species.Index
	actorID := fish.species.ActorID
	spName := fish.species.Name
	isBoss := fish.species.IsBoss
	if captured && !seat.isBot && (isBoss || fish.species.Multiplier >= 20) {
		r.notifyBotsBigCatchLocked(seatIdx, isBoss, nowMs)
	}

	msg := &fishingpb.FishingCaptureBroadcast{
		RoomId:           r.id,
		SeatIndex:        seatIdx,
		PlayerId:         seat.playerID,
		BulletId:         req.BulletId,
		FishId:           req.FishId,
		Captured:         captured,
		RewardCoins:      reward,
		PlayerCoins:      seat.coins,
		FishCurHp:        fish.info.CurHp,
		FishMaxHp:        fish.info.MaxHp,
		IsBoss:           isBoss,
		SpiritEnergy:     seat.spiritEnergy,
		FeverUntilMs:     seat.feverUntilMs,
		ComboCount:       seat.comboCount,
		DropShards:       dropShards,
		DropShells:       dropShells,
		BountyClaimed:    bountyClaimed,
		ServerTimeMs:     nowMs,
		TriggeredSpecial: triggeredSpecial,
		ChainFishIds:     chainFishIDs,
		CoopFocusCount:   coopFocusCount,
		SeaSealRefundCoins: seaSealRefund,
		HitExposedBoss:     hitExposedBoss,
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if r.usesPracticeChips() {
		bossMails = nil
	} else if captured {
		m.store.RecordCapture(pid, spIdx, actorID, reward, isBoss, dropShards+wheelShards, dropShells)
		for _, ec := range extraCatches {
			m.store.RecordCapture(pid, ec.spIdx, ec.actor, ec.reward, false, 0, 0)
		}
	}
	for _, bm := range bossMails {
		title := "同桌共斗 Boss 分红奖励"
		if bm.isKiller {
			title = "诛龙致命一击·Boss 战利品"
		}
		m.store.SendMail(bm.playerID, title,
			fmt.Sprintf("恭喜道友在 %s 同桌击破海域 Boss（%s），额外发放共斗分红！", r.seaCfg.Name, spName),
			bm.coins, bm.shards, 5, "chest", 1)
	}

	broadcast(targets, msg)
	if bossSettle != nil {
		broadcast(targets, bossSettle)
	}
	if bountyNotify != nil {
		broadcast(targets, bountyNotify)
	}
	if swordReadyNotify != nil {
		broadcast(targets, swordReadyNotify)
	}
	if wheelBroadcast != nil {
		broadcast(targets, wheelBroadcast)
	}
	if raceUpdate != nil {
		broadcast(targets, raceUpdate)
	}
	if tournamentUpdate != nil {
		broadcast(targets, tournamentUpdate)
	}
	if rotationUpdate != nil {
		broadcast(targets, rotationUpdate)
	}
	for _, ce := range casualTableEvents {
		broadcast(targets, ce)
	}
	for _, de := range casualDirectEvents {
		_ = de.sender.SendProto(de.msg)
	}
}

func (m *Manager) HandleSwitchCannon(r *Room, seatIdx uint32, req *fishingpb.FishingSwitchCannonRequest) {
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return
	}
	pid := seat.playerID
	r.mu.Unlock()

	// Only unlocked cannons may be equipped (locked cannon 6 would otherwise grant +20% for free).
	var lvl, power uint32
	unlocked := false
	if req.CannonId >= 1 && req.CannonId <= 6 {
		lvl, power, unlocked = m.store.CannonStats(pid, req.CannonId)
	}

	r.mu.Lock()
	seat = &r.seats[seatIdx]
	if !seat.occupied || seat.playerID != pid {
		r.mu.Unlock()
		return
	}
	if unlocked {
		seat.cannonID = req.CannonId
		seat.cannonLevel = lvl
		seat.cannonPowerPct = power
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

func (m *Manager) HandleEmote(r *Room, seatIdx uint32, req *fishingpb.FishingEmoteRequest) {
	nowMs := m.nowMs()
	text, ok := QuickEmoteTexts[req.EmoteId]
	if !ok {
		text = QuickEmoteTexts["nice"]
	}
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return
	}
	out := &fishingpb.FishingEmoteBroadcast{
		RoomId:       r.id,
		SeatIndex:    seatIdx,
		PlayerId:     seat.playerID,
		DisplayName:  seat.displayName,
		EmoteId:      req.EmoteId,
		Text:         text,
		ServerTimeMs: nowMs,
	}
	if !seat.isBot {
		r.notifyBotsHumanEmoteLocked(seatIdx, req.EmoteId, nowMs)
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	broadcast(targets, out)
}

func (m *Manager) HandleCastSkill(r *Room, seatIdx uint32, req *fishingpb.FishingCastSkillRequest) *fishingpb.FishingErrorNotify {
	nowMs := m.nowMs()

	// Check player ID first without holding r.mu across store lock
	r.mu.Lock()
	if !r.seats[seatIdx].occupied {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 403, Message: "seat not occupied"}
	}
	pid := r.seats[seatIdx].playerID
	r.mu.Unlock()

	usedBagItem := false
	bagItemKey := ""
	switch req.Skill {
	case fishingpb.FishingSkillType_SKILL_ICE:
		bagItemKey = "ice"
	case fishingpb.FishingSkillType_SKILL_THUNDER:
		bagItemKey = "thunder"
	}
	if !r.usesPracticeChips() && bagItemKey != "" && m.store.ConsumeBagItem(pid, bagItemKey, 1) {
		usedBagItem = true
	}

	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 403, Message: "seat not occupied"}
	}
	var cost int64
	if !usedBagItem {
		cost = SkillCostForBet(req.Skill, seat.cannonBet)
	}
	weeklyAffix := r.weeklyAffixLocked()
	if cost > 0 && seat.portraitIndex == HeroPortraitZhugeLiang {
		// 诸葛亮·卧龙奇门：技能灵币消耗 -25%
		cost = cost * 75 / 100
	}
	if cost > 0 && r.activeBondTypeLocked() == fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST {
		// 齐天闹海阵营羁绊：全桌仙法灵币消耗 -20%
		cost = cost * 80 / 100
	}
	if cost > 0 && weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WATER_FROST {
		// 水潮·玄冰周：全部仙法灵币消耗 -20%
		cost = cost * 80 / 100
	}
	if cost > 0 && weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WOOD_FORTUNE &&
		(req.Skill == fishingpb.FishingSkillType_SKILL_GATHER || req.Skill == fishingpb.FishingSkillType_SKILL_GUARD) {
		// 木潮·聚宝周：释放聚鱼/护持返还 30% 灵币
		cost = cost * 70 / 100
	}
	if cost > 0 && seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE) &&
		req.Skill == fishingpb.FishingSkillType_SKILL_GUARD {
		// 聚气海印：释放护持返还 35% 技能灵币
		cost = cost * 65 / 100
	}
	if cost > 0 && r.rotation != nil &&
		r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY &&
		!r.rotation.cloneVoting &&
		r.rotation.cloneSkill == req.Skill {
		// 万炮同源·克隆狂欢：胜出仙法灵币消耗减半
		cost = cost / 2
	}
	if cost > 0 && seat.hasRoguePerk("skill_frugal") {
		cost = cost * 75 / 100
		if cost < 1 {
			cost = 1
		}
	}
	if seat.coins < cost {
		r.mu.Unlock()
		return &fishingpb.FishingErrorNotify{Code: 4002, Message: "灵币不足，无法释放仙法技能"}
	}
	seat.coins -= cost
	seat.coinsSpent += cost

	var captures []*fishingpb.FishingCaptureBroadcast
	var extraSpawn *fishingpb.FishSpawnBatch

	switch req.Skill {
	case fishingpb.FishingSkillType_SKILL_ICE:
		freezeDur := uint64(FreezeDurationMs)
		if seat.portraitIndex == HeroPortraitZhugeLiang {
			// 诸葛亮·卧龙奇门：全桌冰封延长至 6.5 秒
			freezeDur = 6500
		}
		if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WATER_FROST {
			// 水潮·玄冰周：冰封持续 +25%
			freezeDur = freezeDur * 125 / 100
		}
		r.frozenUntilMs = nowMs + freezeDur
	case fishingpb.FishingSkillType_SKILL_GUARD:
		dur := uint64(GuardDurationMs)
		if seat.portraitIndex == HeroPortraitLuZhishen {
			// 鲁智深·禅杖破浪：护持灵盾持续延长至 13 秒
			dur = 13000
		}
		seat.guardUntilMs = nowMs + dur
		if seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE) {
			// 聚气海印：释放护持额外 +18 仙气
			seat.spiritEnergy += 18
			if seat.spiritEnergy >= 100 {
				seat.spiritEnergy = 0
				feverDur := uint64(FeverDurationMs)
				if seat.portraitIndex == HeroPortraitZhaoYun {
					feverDur = 10000
				}
				seat.feverUntilMs = nowMs + feverDur
			}
		}
	case fishingpb.FishingSkillType_SKILL_TRACK:
		seat.lockedFishID = req.TargetFishId
	case fishingpb.FishingSkillType_SKILL_GATHER:
		extraSpawn = r.spawnFormationLocked(nowMs, "聚鱼灵阵")
	case fishingpb.FishingSkillType_SKILL_THUNDER, fishingpb.FishingSkillType_SKILL_SURGE:
		if req.Skill == fishingpb.FishingSkillType_SKILL_THUNDER &&
			seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO) &&
			r.frozenUntilMs > nowMs {
			// 连锁海印共鸣：全桌冰封期间释放雷网自动延长冰封 1.5 秒
			r.frozenUntilMs += 1500
		}
		maxHits := 4
		if req.Skill == fishingpb.FishingSkillType_SKILL_SURGE {
			maxHits = 3
			if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WATER_FROST {
				// 水潮·玄冰周：激流强化 +1 命中目标
				maxHits = 4
			}
		}
		hits := 0
		// EV budget per target: coins actually paid (or the bag charm's shop value), spread over the targets.
		skillBudget := cost
		if usedBagItem {
			skillBudget = bagItemCoinValue(bagItemKey)
		}
		perTargetCost := skillBudget / int64(maxHits)
		for fid, f := range r.fishes {
			if hits >= maxHits {
				break
			}
			if f.species.IsBoss {
				dmg := seat.cannonBet * 20
				if req.Skill == fishingpb.FishingSkillType_SKILL_SURGE && weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WATER_FROST {
					dmg = dmg * 125 / 100
				}
				hitExposed := false
				if f.exposedPct > 0 && f.exposedUntilMs > nowMs {
					hitExposed = true
					dmg = dmg * (100 + f.exposedPct) / 100
				}
				if dmg >= f.info.CurHp {
					dmg = f.info.CurHp - 1 // skills chip armour but never take the Boss last hit / loot pool
				}
				if f.bossDamages == nil {
					f.bossDamages = make(map[uint64]uint32)
				}
				if dmg >= f.info.CurHp {
					f.bossDamages[seat.playerID] += f.info.CurHp
					f.info.CurHp = 0
				} else {
					f.bossDamages[seat.playerID] += dmg
					f.info.CurHp -= dmg
				}
				captured := f.info.CurHp == 0
				var reward int64
				if captured {
					reward = int64(seat.cannonBet) * int64(f.species.Multiplier)
					if hitExposed {
						reward = reward * int64(100+f.exposedPct) / 100
					}
					if req.Skill == fishingpb.FishingSkillType_SKILL_THUNDER &&
						seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO) {
						reward = reward * 115 / 100
					}
					seat.coins += reward
					seat.coinsWon += reward
					delete(r.fishes, fid)
				}
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
					FishId: fid, Captured: captured, RewardCoins: reward, PlayerCoins: seat.coins,
					FishCurHp: f.info.CurHp, FishMaxHp: f.info.MaxHp, IsBoss: true, ServerTimeMs: nowMs,
					HitExposedBoss: hitExposed,
				})
				hits++
				continue
			}
			skillProb := 0.55
			if req.Skill == fishingpb.FishingSkillType_SKILL_SURGE && weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WATER_FROST {
				skillProb = 0.68
			}
			reward := int64(seat.cannonBet) * int64(f.species.Multiplier)
			if req.Skill == fishingpb.FishingSkillType_SKILL_THUNDER &&
				seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_CHAIN_ECHO) {
				reward = reward * 115 / 100
			}
			skillProb = capCaptureProb(skillProb, perTargetCost, reward, 0)
			hits++ // every strike counts, hit or miss (was: rolled until 4 catches)
			if m.Deterministic || r.rng.Float64() < skillProb {
				seat.coins += reward
				seat.coinsWon += reward
				seat.totalCaught++
				delete(r.fishes, fid)
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
					FishId: fid, Captured: true, RewardCoins: reward, PlayerCoins: seat.coins,
					ServerTimeMs: nowMs,
				})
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
		UsedBagItem:    usedBagItem,
	}
	var seatSync *fishingpb.FishingSeatUpdate
	if req.Skill == fishingpb.FishingSkillType_SKILL_GUARD &&
		seat.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE) {
		seatSync = &fishingpb.FishingSeatUpdate{
			RoomId:       r.id,
			SeatIndex:    seatIdx,
			Occupied:     true,
			Seat:         seat.toProto(seatIdx),
			ServerTimeMs: nowMs,
		}
	}
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if !r.usesPracticeChips() {
		m.store.RecordSkillCast(pid)
	}
	broadcast(targets, out)
	if seatSync != nil {
		broadcast(targets, seatSync)
	}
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
	if m.Deterministic {
		return
	}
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
		for id, sw := range r.swords {
			if now.After(sw.expiresAt) {
				delete(r.swords, id)
			}
		}
		for id, rp := range r.redPackets {
			if nowMs > rp.expiresAtMs {
				delete(r.redPackets, id)
			}
		}

		var batch *fishingpb.FishSpawnBatch
		var bountyNotify *fishingpb.FishingBountyNotify
		var bossAttack *fishingpb.FishingBossAttackBroadcast
		var raceUpdate *fishingpb.FishingRaceBroadcast
		var tournamentUpdate *fishingpb.FishingTournamentBroadcast
		var tournamentDirectElims []targetedMessage
		var tournamentSeatUpds []*fishingpb.FishingSeatUpdate
		var tournamentPayouts []tournamentPayoutJob
		var raceWinPid uint64
		var raceWinDelta int64
		var raceWinShards uint32

		// Weekly rotation mode timer ticks (Clone vote finalize, Polarity flip, Koi Escort waves)
		var rotBroadcast *fishingpb.FishingRotationBroadcast
		var rotSeatUpds []*fishingpb.FishingSeatUpdate
		rotBroadcast, rotSeatUpds = r.tickRotationLocked(nowMs, m)
		casualTickEvents := r.tickCasualExtrasLocked(nowMs)

		// Fair Multi-Round Tournament timer settlement & automatic escalation
		if r.tournament != nil && !r.tournament.finished && nowMs >= r.tournament.roundEndsMs {
			var tNextWave *fishingpb.FishSpawnBatch
			tournamentUpdate, tournamentDirectElims, tournamentSeatUpds, tNextWave, tournamentPayouts = r.settleTournamentRoundLocked(nowMs)
			if tNextWave != nil {
				batch = tNextWave
			}
		}

		// Check 60s Fishing Race completion
		if r.activeRace != nil && r.activeRace.Active && nowMs >= r.activeRace.EndsAtMs {
			raceUpdate, raceWinPid, _, raceWinShards = r.finishRaceLocked(nowMs)
			if raceUpdate != nil && raceUpdate.Race.LeaderSeatIndex >= 0 && int(raceUpdate.Race.LeaderSeatIndex) < MaxSeatsPerRoom {
				raceWinDelta = r.takeWalletDeltaLocked(uint32(raceUpdate.Race.LeaderSeatIndex))
			}
		}

		// Trigger Boss Enrage 2.5s Telegraph Warning + Tidal Counter-Attack every BossAttackIntervalMs when unfrozen
		if nowMs >= r.frozenUntilMs {
			enrageNum, enrageDen := uint32(1), uint32(2)
			if r.weeklyAffixLocked() == fishingpb.WeeklyTideAffix_TIDE_AFFIX_FIRE_FEVER {
				enrageNum, enrageDen = 6, 10
			}
			for _, f := range r.fishes {
				if f.species.IsBoss && f.info.CurHp > 0 && f.info.CurHp*enrageDen <= f.info.MaxHp*enrageNum {
					if f.nextAttackMs == 0 {
						f.nextAttackMs = nowMs + 5000
						f.attackWarnSent = false
					} else if !f.attackWarnSent && nowMs+2600 >= f.nextAttackMs && nowMs < f.nextAttackMs {
						f.attackWarnSent = true
						bossAttack = r.buildBossAttackWarningLocked(f, nowMs)
						r.notifyBotsBossWarningLocked(f, nowMs)
						break
					} else if nowMs >= f.nextAttackMs {
						f.attackWarnSent = false
						bossAttack = r.executeBossAttackLocked(f, nowMs)
						if r.rotation != nil && r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT && bossAttack.GuardedCount == 0 {
							rotBroadcast = &fishingpb.FishingRotationBroadcast{
								RoomId:       r.id,
								Rotation:     r.buildRotationProtoLocked(nowMs, m),
								ServerTimeMs: nowMs,
							}
						}
						if r.weeklyAffixLocked() == fishingpb.WeeklyTideAffix_TIDE_AFFIX_WOOD_FORTUNE && batch == nil {
							batch = r.spawnWaveLocked(nowMs, 2, false)
						}
						break
					}
				}
			}
		}

		var scheduled []*fishingpb.FishSpawnBatch
		if r.blitz != nil {
			scheduled, bountyNotify = r.advanceBlitzWavesLocked(nowMs)
		} else if r.activeBounty == nil || nowMs >= r.activeBounty.ExpiresAtMs || r.activeBounty.WinnerPlayerId != 0 {
			if r.waveCount%6 == 0 {
				b := r.startNewBountyLocked(nowMs)
				bountyNotify = &fishingpb.FishingBountyNotify{RoomId: r.id, Bounty: b, ServerTimeMs: nowMs}
			}
		}

		if r.blitz == nil && batch == nil && len(r.fishes) < MaxActiveFishes && nowMs >= r.frozenUntilMs {
			r.waveCount++
			if !m.Deterministic && r.tournament == nil && r.activeRace == nil && r.waveCount%12 == 0 {
				raceUpdate = r.startRaceLocked(nowMs)
			}
			switch {
			case r.waveCount%10 == 0 && !r.hasBossLocked():
				batch = r.spawnWaveLocked(nowMs, 2, true)
				r.notifyBotsWaveEventLocked(true, false, nowMs)
			case r.waveCount%5 == 0:
				formations := []string{"八卦灵阵", "双龙戏珠", "锦鲤长河", "灵龟护阵", "一网打尽潮"}
				name := formations[int(r.waveCount/5)%len(formations)]
				batch = r.spawnFormationLocked(nowMs, name)
				r.notifyBotsWaveEventLocked(false, true, nowMs)
			default:
				need := MaxActiveFishes - len(r.fishes)
				if need > 4 {
					need = 4
				}
				batch = r.spawnWaveLocked(nowMs, need, false)
			}
		}
		targets := r.allSendersLocked()
		r.mu.Unlock()

		if len(tournamentPayouts) > 0 {
			m.applyTournamentPayouts(tournamentPayouts)
		}
		for _, de := range tournamentDirectElims {
			_ = de.sender.SendProto(de.msg)
		}

		if raceWinPid != 0 && !r.usesPracticeChips() {
			m.store.AddCoins(raceWinPid, raceWinDelta)
			if raceWinShards > 0 {
				m.store.RecordCapture(raceWinPid, 0, "", 0, false, raceWinShards, 0)
			}
		}

		if len(targets) > 0 {
			for _, tsu := range tournamentSeatUpds {
				broadcast(targets, tsu)
			}
			if bossAttack != nil {
				broadcast(targets, bossAttack)
			}
			for _, rsu := range rotSeatUpds {
				broadcast(targets, rsu)
			}
			if rotBroadcast != nil {
				broadcast(targets, rotBroadcast)
			}
			if batch != nil {
				broadcast(targets, batch)
			}
			for _, wave := range scheduled {
				broadcast(targets, wave)
			}
			if bountyNotify != nil {
				broadcast(targets, bountyNotify)
			}
			if raceUpdate != nil {
				broadcast(targets, raceUpdate)
			}
			if tournamentUpdate != nil {
				broadcast(targets, tournamentUpdate)
			}
			for _, cte := range casualTickEvents {
				broadcast(targets, cte)
			}
		}
	}
}

func (r *Room) reserveSeatLocked(idx uint32, playerID uint64, name string, portrait, cannonID, cannonLevel, powerPct uint32, coins int64) {
	if name == "" {
		name = fmt.Sprintf("渔仙%d", playerID%10000)
	}
	if cannonID < 1 || cannonID > 6 {
		cannonID = 1
	}
	if r.usesPracticeChips() {
		coins = BlitzStartAmmoCoins
	}
	defaultAngle := float32(90)
	if idx >= 2 {
		defaultAngle = 270
	}
	r.seats[idx] = seatRecord{
		occupied:           true,
		playerID:           playerID,
		displayName:        name,
		portraitIndex:      portrait,
		cannonID:           cannonID,
		cannonLevel:        cannonLevel,
		cannonPowerPct:     powerPct,
		cannonBet:          r.seaCfg.DefaultBet,
		initialCoins:       coins,
		walletSynced:       coins,
		coins:              coins,
		aimAngleDeg:        defaultAngle,
		online:             false,
		nextRogueMilestone: 10,
		catches:            make(map[uint32]*catchBucket),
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

func bossAttackTitleForActor(actorID string) string {
	switch actorID {
	case "34-jinlongli":
		return "金鲤翻浪"
	case "36-xuanjing":
		return "玄渊震汐"
	default:
		return "龙威海啸"
	}
}

func (r *Room) buildBossAttackWarningLocked(boss *fishRecord, nowMs uint64) *fishingpb.FishingBossAttackBroadcast {
	rem := uint32(2500)
	if boss.nextAttackMs > nowMs {
		rem = uint32(boss.nextAttackMs - nowMs)
	}
	return &fishingpb.FishingBossAttackBroadcast{
		RoomId:       r.id,
		FishId:       boss.info.FishId,
		BossActorId:  boss.species.ActorID,
		AttackTitle:  bossAttackTitleForActor(boss.species.ActorID),
		ServerTimeMs: nowMs,
		WarningMs:    rem,
	}
}

func (r *Room) executeBossAttackLocked(boss *fishRecord, nowMs uint64) *fishingpb.FishingBossAttackBroadcast {
	weeklyAffix := r.weeklyAffixLocked()
	attackInterval := uint64(BossAttackIntervalMs)
	if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_EARTH_REBOUND {
		// 土潮·反震周：Boss 反击更频密，提供更多一键护持反震机会
		attackInterval = 7000
	}
	if tpl := r.workshopTemplate; tpl != nil {
		// Preserve a full warning tick even at the fastest allowed rage setting.
		attackInterval = max(5000, uint64(float64(attackInterval)/tpl.BossRageMult))
	}
	boss.nextAttackMs = nowMs + attackInterval
	boss.attackWarnSent = false
	attackTitle := bossAttackTitleForActor(boss.species.ActorID)

	out := &fishingpb.FishingBossAttackBroadcast{
		RoomId:       r.id,
		FishId:       boss.info.FishId,
		BossActorId:  boss.species.ActorID,
		AttackTitle:  attackTitle,
		ServerTimeMs: nowMs,
	}
	var guardedCount, activeCount uint32
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		sr := &r.seats[i]
		if !sr.occupied {
			continue
		}
		activeCount++
		guarded := sr.guardUntilMs > nowMs
		var counterCoins int64
		if guarded {
			guardedCount++
			if sr.parryStreakStacks < MaxParryStreakStacks {
				sr.parryStreakStacks++
			}
			// Guard shield counters the Boss shockwave: +35 Spirit Energy (can ignite Fever!) + counter bonus coins!
			counterCoins = int64(sr.cannonBet) * 15
			if sr.portraitIndex == HeroPortraitLuZhishen {
				// 鲁智深·禅杖破浪：灵盾反震彩金翻倍！
				counterCoins *= 2
			}
			if r.activeBondTypeLocked() == fishingpb.FactionBondType_FACTION_BOND_LIANGSHAN {
				// 梁山聚义阵营羁绊：全桌护持反震彩金 +20%
				counterCoins = counterCoins * 120 / 100
			}
			if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_EARTH_REBOUND {
				// 土潮·反震周：护持反震彩金翻倍！
				counterCoins *= 2
			}
			if sr.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE) {
				// 聚气海印：反震返还 35% 护持技能费（bet=1 时为 +9 灵币）并额外 +18 仙气
				guardFee := SkillCostForBet(fishingpb.FishingSkillType_SKILL_GUARD, sr.cannonBet)
				counterCoins += (guardFee*35 + 50) / 100
			}
			sr.coins += counterCoins
			sr.coinsWon += counterCoins
			reboundEnergy := uint32(35)
			if sr.portraitIndex == HeroPortraitWuSong {
				// 武松·伏虎劲力：护持反震额外 +15 仙气
				reboundEnergy += 15
			}
			if weeklyAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_EARTH_REBOUND {
				reboundEnergy += 20
			}
			if sr.equippedSeaSeal == uint32(fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE) {
				reboundEnergy += 18
			}
			sr.spiritEnergy += reboundEnergy
			if sr.spiritEnergy >= 100 {
				sr.spiritEnergy = 0
				feverDur := uint64(FeverDurationMs)
				if sr.portraitIndex == HeroPortraitZhaoYun {
					feverDur = 10000
				}
				sr.feverUntilMs = nowMs + feverDur
			}
		} else {
			sr.parryStreakStacks = 0
			// Unprotected seat loses up to 25 Spirit Energy (never deducts coins)
			if sr.spiritEnergy > 25 {
				sr.spiritEnergy -= 25
			} else {
				sr.spiritEnergy = 0
			}
		}
		out.Outcomes = append(out.Outcomes, &fishingpb.BossAttackSeatOutcome{
			SeatIndex:       i,
			PlayerId:        sr.playerID,
			Guarded:         guarded,
			CounterCoins:    counterCoins,
			NewSpiritEnergy: sr.spiritEnergy,
			FeverUntilMs:    sr.feverUntilMs,
			PlayerCoins:     sr.coins,
		})
	}
	// Boss Expose window: full-table parry triggers +35% Expose; partial parry triggers +20% Expose for 8s!
	if activeCount > 0 && guardedCount > 0 {
		exposePct := uint32(20)
		if guardedCount >= activeCount {
			exposePct = 35
		}
		boss.exposedPct = exposePct
		boss.exposedUntilMs = nowMs + BossExposeDurationMs
		out.BossExposedPct = exposePct
		out.BossExposedUntilMs = boss.exposedUntilMs
		r.notifyBotsBossExposeLocked(nowMs)
	} else if r.rotation != nil && r.rotation.mode == fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT && r.rotation.escortHP > 0 {
		// Koi Escort co-op mode: unguarded Boss tidal wave chips the Escort Koi HP
		if r.rotation.escortHP > 20 {
			r.rotation.escortHP -= 20
		} else {
			r.rotation.escortHP = 0
		}
	}
	out.GuardedCount = guardedCount
	out.TotalActiveSeats = activeCount
	return out
}

func (r *Room) startNewBountyLocked(nowMs uint64) *fishingpb.TableBountyInfo {
	return r.newBountyWithRNGLocked(nowMs, r.rng)
}

func (r *Room) newBountyWithRNGLocked(nowMs uint64, rng *rand.Rand) *fishingpb.TableBountyInfo {
	r.nextBountyID++
	span := int(r.seaCfg.MaxSpecies - r.seaCfg.MinSpecies + 1)
	if span < 1 {
		span = 1
	}
	spIdx := r.seaCfg.MinSpecies + uint32(rng.Intn(span))
	sp := SpeciesByIndex(spIdx)
	r.activeBounty = &fishingpb.TableBountyInfo{
		BountyId:         r.nextBountyID,
		TargetSpeciesIdx: sp.Index,
		TargetActorId:    sp.ActorID,
		TargetName:       sp.Name,
		RewardShells:     6,
		RewardShards:     5,
		ExpiresAtMs:      nowMs + BountyDurationMs,
	}
	return r.activeBounty
}

func (r *Room) spawnFormationLocked(nowMs uint64, formationName string) *fishingpb.FishSpawnBatch {
	return r.spawnChoreographedFormationLocked(nowMs, formationName)
}

func (r *Room) spawnWaveLocked(nowMs uint64, count int, includeBoss bool) *fishingpb.FishSpawnBatch {
	return r.spawnWaveWithRNGLocked(nowMs, count, includeBoss, r.rng)
}

func (r *Room) spawnWaveWithRNGLocked(nowMs uint64, count int, includeBoss bool, rng *rand.Rand) *fishingpb.FishSpawnBatch {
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
			idx := r.seaCfg.MinSpecies + uint32(rng.Intn(span))
			sp = SpeciesByIndex(idx)
		}

		r.nextFishID++
		fid := r.nextFishID
		leftToRight := rng.Intn(2) == 0
		sx := float32(-1080)
		ex := float32(1080)
		if !leftToRight {
			sx, ex = ex, sx
		}
		sy := float32(-260 + rng.Intn(520))
		cy := float32(-300 + rng.Intn(600))
		ey := float32(-260 + rng.Intn(520))
		cx := float32(-240 + rng.Intn(480))
		durMs := uint32(13000 + rng.Intn(9000))
		if sp.IsBoss {
			durMs = 28000
		}

		specialTag := fishingpb.FishSpecialTag_FISH_SPECIAL_NONE
		if !sp.IsBoss {
			roll := rng.Intn(100)
			switch {
			case roll < 6:
				specialTag = fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING
			case roll < 11:
				specialTag = fishingpb.FishSpecialTag_FISH_SPECIAL_SHOCKWAVE_BOMB
			case roll < 17:
				specialTag = fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY
			case roll < 21:
				specialTag = fishingpb.FishSpecialTag_FISH_SPECIAL_SWORD_CRATE
			case roll < 25:
				specialTag = FishSpecialSameSpeciesNet
			case roll < 28:
				specialTag = FishSpecialLaserCrate
			case roll < 31:
				specialTag = FishSpecialVortexCrab
			}
		}

		if tpl := r.workshopTemplate; tpl != nil && !sp.IsBoss {
			durMs = r.tideDuration(durMs)
			switch tpl.FunMutator {
			case "giant_golden_koi":
				if i == count-1 {
					sp = SpeciesByIndex(r.seaCfg.MaxSpecies)
					specialTag = fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY
				}
			case "double_vortex":
				if i < 2 {
					specialTag = FishSpecialVortexCrab
				}
			case "mirror_frenzy":
				if i%2 == 1 && !batch.Fishes[i-1].IsBoss {
					prev := batch.Fishes[i-1]
					sx, sy, cx, cy, ex, ey = -prev.StartX, -prev.StartY, -prev.CtrlX, -prev.CtrlY, -prev.EndX, -prev.EndY
					durMs = prev.DurationMs
				}
			}
		}
		maxHP := sp.MaxHP
		if sp.IsBoss && r.weeklyAffixLocked() == fishingpb.WeeklyTideAffix_TIDE_AFFIX_METAL_SHARP {
			// 金潮·锋芒周：Boss 开局额外附带 12% 金甲护盾血量
			maxHP = maxHP * 112 / 100
		}
		info := &fishingpb.FishEntityInfo{
			FishId:       fid,
			SpeciesIndex: sp.Index,
			ActorId:      sp.ActorID,
			PathId:       uint32(1 + rng.Intn(12)),
			SpawnTimeMs:  nowMs,
			DurationMs:   durMs,
			Multiplier:   sp.Multiplier,
			IsBoss:       sp.IsBoss,
			MaxHp:        maxHP,
			CurHp:        maxHP,
			StartX:       sx,
			StartY:       sy,
			CtrlX:        cx,
			CtrlY:        cy,
			EndX:         ex,
			EndY:         ey,
			IsBounty:     r.activeBounty != nil && r.activeBounty.TargetSpeciesIdx == sp.Index,
			SpecialTag:   specialTag,
		}
		r.fishes[fid] = &fishRecord{
			info:        info,
			species:     sp,
			expiresAt:   time.Now().Add(time.Duration(durMs+8000) * time.Millisecond),
			bossDamages: make(map[uint64]uint32),
		}
		batch.Fishes = append(batch.Fishes, info)
	}
	return batch
}

func (r *Room) buildSnapshotLocked(nowMs uint64, mgr *Manager) *fishingpb.FishingTableSnapshot {
	exposedPct, exposedUntil := r.activeBossExposeLocked(nowMs)
	snap := &fishingpb.FishingTableSnapshot{
		RoomId:             r.id,
		SeaZone:            r.seaCfg.Zone,
		ServerTimeMs:       nowMs,
		FrozenUntilMs:      r.frozenUntilMs,
		MinBet:             r.seaCfg.MinBet,
		MaxBet:             r.seaCfg.MaxBet,
		ActiveBounty:       r.activeBounty,
		ActiveBond:         r.activeBond,
		ActiveRace:         cloneRaceState(r.activeRace),
		WeeklyTideAffix:    r.weeklyAffixLocked(),
		ActiveRotation:     r.buildRotationProtoLocked(nowMs, mgr),
		BossExposedPct:     exposedPct,
		BossExposedUntilMs: exposedUntil,
	}
	if r.tournament != nil {
		snap.ActiveTournament = r.buildTournamentProtoLocked(r.tournament.lastPhase, r.tournament.headline, nil)
	}
	if r.hostRoomThemeID != "" {
		snap.SharedRoomThemeId = r.hostRoomThemeID
		snap.SharedRoomThemeOwner = r.hostRoomThemeOwner
	}
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied {
			snap.Seats = append(snap.Seats, r.seats[i].toProto(i))
			if snap.SharedRoomThemeId == "" && r.seats[i].roomThemeID != "" {
				snap.SharedRoomThemeId = r.seats[i].roomThemeID
				snap.SharedRoomThemeOwner = r.seats[i].displayName
			}
		}
	}
	for _, f := range r.fishes {
		snap.Fishes = append(snap.Fishes, f.info)
	}
	return snap
}

func (s *seatRecord) toProto(idx uint32) *fishingpb.FishingSeatInfo {
	return &fishingpb.FishingSeatInfo{
		SeatIndex:         idx,
		PlayerId:          s.playerID,
		DisplayName:       s.displayName,
		PortraitIndex:     s.portraitIndex,
		CannonId:          s.cannonID,
		CannonBet:         s.cannonBet,
		Coins:             s.coins,
		AimAngleDeg:       s.aimAngleDeg,
		Online:            s.online,
		GuardUntilMs:      s.guardUntilMs,
		LockedFishId:      s.lockedFishID,
		SpiritEnergy:      s.spiritEnergy,
		FeverUntilMs:      s.feverUntilMs,
		ComboCount:        s.comboCount,
		CannonLevel:       s.cannonLevel,
		SwordReady:        s.swordReady,
		AvatarFrameId:     s.avatarFrameID,
		RoomThemeId:       s.roomThemeID,
		TitleBadge:        s.titleBadge,
		EquippedSeaSeal:   fishingpb.SeaSealId(s.equippedSeaSeal),
		ParryStreakStacks: s.parryStreakStacks,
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
