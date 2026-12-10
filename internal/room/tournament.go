package room

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"time"

	"buyu_fishing/internal/player"
	fishingpb "buyu_fishing/pb"
)

type tournamentRoomState struct {
	id             uint64
	cup            *player.TournamentCupSpec
	roundIndex     uint32 // 1..cup.TotalRounds
	roundStartedMs uint64
	roundEndsMs    uint64
	scores         [MaxSeatsPerRoom]uint32
	finished       bool
	headline       string
	lastPhase      fishingpb.TournamentPhase
	settledRewards map[uint64]bool
}

type tournamentPayoutJob struct {
	playerID     uint64
	cup          *player.TournamentCupSpec
	roundReached uint32
	finalRank    uint32
	coins        int64
	shards       uint32
	shells       uint32
	tierPts      uint32
	isChampion   bool
}

func tournamentRoundTitle(roundIdx, total uint32) string {
	switch roundIdx {
	case 1:
		return "第 1 轮 · 海选晋级赛 (4 进 2)"
	case 2:
		return "第 2 轮 · 半决赛 (4 进 2)"
	default:
		return fmt.Sprintf("第 %d/%d 轮 · 巅峰决赛 (决冠)", roundIdx, total)
	}
}

func tournamentSeaZoneForRound(cup *player.TournamentCupSpec, roundIdx uint32) fishingpb.FishingSeaZone {
	if cup == nil || len(cup.RoundSeaZones) == 0 {
		return fishingpb.FishingSeaZone_SEA_SHALLOW
	}
	idx := int(roundIdx) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cup.RoundSeaZones) {
		idx = len(cup.RoundSeaZones) - 1
	}
	z := fishingpb.FishingSeaZone(cup.RoundSeaZones[idx])
	if _, ok := SeaConfigs[z]; !ok {
		return fishingpb.FishingSeaZone_SEA_SHALLOW
	}
	return z
}

func tournamentDurationMsForRound(cup *player.TournamentCupSpec, roundIdx uint32) uint64 {
	if cup == nil || len(cup.RoundDurationsSec) == 0 {
		return 45000
	}
	idx := int(roundIdx) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cup.RoundDurationsSec) {
		idx = len(cup.RoundDurationsSec) - 1
	}
	return uint64(cup.RoundDurationsSec[idx]) * 1000
}

func tournamentAdvanceCutoff(roundIdx, total uint32) uint32 {
	if roundIdx < total {
		return 2
	}
	return 1
}

// EnrollTournament deducts entry fee (0 for free Rookie Cup), places player into an open
// Round-1 fair tournament table (or creates one filled with AI rivals to 4 seats),
// issues identical free tournament chips (10,000+), and returns a battle join ticket.
func (m *Manager) EnrollTournament(
	ctx context.Context,
	playerID uint64,
	displayName string,
	portraitIndex uint32,
	cupID string,
	host string,
	tcpPort, wsPort uint32,
) (*fishingpb.JoinSeaResponse, uint64, string, error) {
	if playerID == 0 {
		return nil, 0, "", errors.New("player_id is required")
	}
	if cupID == "" {
		cupID = "cup_rookie_spring"
	}
	cup, prof, err := m.store.DeductTournamentEntry(playerID, cupID)
	if err != nil {
		return nil, 0, "", err
	}
	if displayName != "" && prof.DisplayName == "" {
		prof.DisplayName = displayName
	}
	frameID, roomThemeID, titleBadge := m.store.GetEquippedCosmetics(playerID)
	nowMs := m.nowMs()
	fairChips := cup.FairChipsPerRound
	if fairChips <= 0 {
		fairChips = 10000
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var chosen *Room
	var seatIdx uint32

	// Try joining an existing Round-1 table for the same cup that still has < 4 humans and > 15s remaining
	for _, r := range m.rooms {
		r.mu.Lock()
		if r.tournament != nil && !r.tournament.finished &&
			r.tournament.cup.ID == cup.ID &&
			r.tournament.roundIndex == 1 &&
			r.tournament.roundEndsMs > nowMs+15000 {
			// Check if player already seated
			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				if r.seats[i].occupied && r.seats[i].playerID == playerID {
					chosen = r
					seatIdx = i
					break
				}
			}
			// Otherwise take a bot seat so real players compete head-to-head
			if chosen == nil {
				for i := int(MaxSeatsPerRoom - 1); i >= 0; i-- {
					if r.seats[i].occupied && r.seats[i].isBot {
						seatIdx = uint32(i)
						r.reserveSeatLocked(seatIdx, playerID, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, 1, 0, fairChips)
						r.seats[seatIdx].avatarFrameID = frameID
						r.seats[seatIdx].roomThemeID = roomThemeID
						r.seats[seatIdx].titleBadge = titleBadge
						r.seats[seatIdx].equippedSeaSeal = prof.EquippedSeaSeal
						r.tournament.scores[seatIdx] = 0
						chosen = r
						break
					}
				}
			}
		}
		r.mu.Unlock()
		if chosen != nil {
			break
		}
	}

	if chosen == nil {
		roomID := m.nextRoomID.Add(1)
		tID := m.nextTournamentID.Add(1)
		zone := tournamentSeaZoneForRound(cup, 1)
		cfg := SeaConfigs[zone]
		durMs := tournamentDurationMsForRound(cup, 1)

		r := &Room{
			id:         roomID,
			seaCfg:     cfg,
			fishes:     make(map[uint64]*fishRecord),
			bullets:    make(map[uint64]*bulletRecord),
			swords:     make(map[uint64]*swordRecord),
			redPackets: make(map[uint64]*redPacketRecord),
			rng:        rand.New(rand.NewSource(time.Now().UnixNano() + int64(roomID))),
			tournament: &tournamentRoomState{
				id:             tID,
				cup:            cup,
				roundIndex:     1,
				roundStartedMs: nowMs,
				roundEndsMs:    nowMs + durMs,
				headline:       fmt.Sprintf("【%s】第 1 轮海选开赛！全员公平 %d 筹码，前 2 名晋级半决赛！", cup.Title, fairChips),
				lastPhase:      fishingpb.TournamentPhase_TOURNAMENT_PHASE_IN_ROUND,
				settledRewards: make(map[uint64]bool),
			},
		}
		// Seat 0 = human competitor with uniform fair cannon stats (powerPct=0, level=1) & fair chips!
		r.reserveSeatLocked(0, playerID, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, 1, 0, fairChips)
		r.seats[0].avatarFrameID = frameID
		r.seats[0].roomThemeID = roomThemeID
		r.seats[0].titleBadge = titleBadge
		r.seats[0].equippedSeaSeal = prof.EquippedSeaSeal
		r.initRotationLocked(nowMs, fishingpb.RotationMode_ROTATION_MODE_NONE)
		r.fillTournamentBotsLocked(1, nowMs)
		r.spawnWaveLocked(nowMs, 10, false)
		m.rooms[roomID] = r
		chosen = r
		seatIdx = 0
	}

	deadline := time.Now().Unix() + TicketTTLSec
	payload, sig := m.signTicket(chosen.id, playerID, seatIdx, deadline)
	resp := &fishingpb.JoinSeaResponse{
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
	}
	return resp, chosen.tournament.id, cup.Title, nil
}

func (r *Room) fillTournamentBotsLocked(roundIdx uint32, nowMs uint64) {
	if r.tournament == nil {
		return
	}
	usedPortraits := map[uint32]bool{}
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied {
			usedPortraits[r.seats[i].portraitIndex] = true
		}
	}
	fairChips := r.tournament.cup.FairChipsPerRound
	if fairChips <= 0 {
		fairChips = 10000
	}
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied {
			continue
		}
		persona := pickBotPersona(fishingpb.FactionBondType_FACTION_BOND_NONE, usedPortraits, r.rng.Intn(len(classicalBotPersonas)))
		usedPortraits[persona.portraitIndex] = true
		// 100% fair tournament: zero stat advantage (level=1, powerPct=0, identical fairChips) + natural player-style persona!
		r.initBotSeatLocked(i, persona, 1, 0, fairChips, nowMs, true)
		r.tournament.scores[i] = 0
	}
	_ = roundIdx
}

func (r *Room) addTournamentScoreLocked(seatIdx uint32, points uint32, nowMs uint64) *fishingpb.FishingTournamentBroadcast {
	if r.tournament == nil || r.tournament.finished || seatIdx >= MaxSeatsPerRoom || points == 0 {
		return nil
	}
	r.tournament.scores[seatIdx] += points
	return &fishingpb.FishingTournamentBroadcast{
		RoomId:       r.id,
		Tournament:   r.buildTournamentProtoLocked(fishingpb.TournamentPhase_TOURNAMENT_PHASE_IN_ROUND, r.tournament.headline, nil),
		ServerTimeMs: nowMs,
	}
}

type rankedSeat struct {
	seatIdx uint32
	score   uint32
	isHuman bool
}

func (r *Room) rankTournamentSeatsLocked() []rankedSeat {
	list := make([]rankedSeat, 0, MaxSeatsPerRoom)
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if !r.seats[i].occupied {
			continue
		}
		list = append(list, rankedSeat{
			seatIdx: i,
			score:   r.tournament.scores[i],
			isHuman: !r.seats[i].isBot,
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		if list[i].isHuman != list[j].isHuman {
			return list[i].isHuman
		}
		return list[i].seatIdx < list[j].seatIdx
	})
	return list
}

func calcTournamentPayout(cup *player.TournamentCupSpec, roundIdx uint32, rank uint32, isFinal bool) (coins int64, shards, shells, tierPts uint32) {
	if cup == nil {
		return 1000, 3, 2, 20
	}
	if isFinal {
		switch rank {
		case 1:
			return cup.ChampionCoins, cup.ChampionShards, cup.ChampionShells, cup.ChampionTierPoints
		case 2:
			return cup.ChampionCoins * 55 / 100, cup.ChampionShards * 60 / 100, cup.ChampionShells * 60 / 100, cup.ChampionTierPoints * 65 / 100
		case 3:
			return cup.ChampionCoins * 30 / 100, cup.ChampionShards * 35 / 100, cup.ChampionShells * 35 / 100, cup.ChampionTierPoints * 45 / 100
		default:
			return cup.ChampionCoins * 18 / 100, cup.ChampionShards * 20 / 100, cup.ChampionShells * 20 / 100, cup.ChampionTierPoints * 30 / 100
		}
	}
	// Consolation reward for eliminated players in Round 1 or Round 2 (never walk away empty-handed!)
	if roundIdx == 1 {
		return cup.ChampionCoins * 12 / 100, 5, 3, 30
	}
	return cup.ChampionCoins * 25 / 100, 10, 8, 65
}

func (r *Room) buildTournamentProtoLocked(
	phase fishingpb.TournamentPhase,
	headline string,
	payoutMap map[uint32]tournamentPayoutJob,
) *fishingpb.FishingTournamentState {
	if r.tournament == nil {
		return nil
	}
	t := r.tournament
	cutoff := tournamentAdvanceCutoff(t.roundIndex, t.cup.TotalRounds)
	ranked := r.rankTournamentSeatsLocked()
	standings := make([]*fishingpb.TournamentStandingEntry, 0, len(ranked))
	for idx, rs := range ranked {
		rank := uint32(idx + 1)
		sr := &r.seats[rs.seatIdx]
		qual := rank <= cutoff
		elim := !qual && (phase == fishingpb.TournamentPhase_TOURNAMENT_PHASE_ROUND_ADVANCE ||
			phase == fishingpb.TournamentPhase_TOURNAMENT_PHASE_ELIMINATED)
		entry := &fishingpb.TournamentStandingEntry{
			Rank:          rank,
			SeatIndex:     rs.seatIdx,
			PlayerId:      sr.playerID,
			DisplayName:   sr.displayName,
			PortraitIndex: sr.portraitIndex,
			Score:         rs.score,
			Qualified:     qual,
			Eliminated:    elim,
		}
		if p, ok := payoutMap[rs.seatIdx]; ok {
			entry.RewardCoins = p.coins
			entry.RewardShards = p.shards
			entry.RewardShells = p.shells
			entry.RewardTierPts = p.tierPts
		}
		standings = append(standings, entry)
	}
	return &fishingpb.FishingTournamentState{
		TournamentId:   t.id,
		CupId:          t.cup.ID,
		CupTitle:       t.cup.Title,
		RoundIndex:     t.roundIndex,
		TotalRounds:    t.cup.TotalRounds,
		RoundTitle:     tournamentRoundTitle(t.roundIndex, t.cup.TotalRounds),
		SeaZone:        r.seaCfg.Zone,
		AdvanceCutoff:  cutoff,
		RoundStartedMs: t.roundStartedMs,
		RoundEndsMs:    t.roundEndsMs,
		Phase:          phase,
		Headline:       headline,
		Standings:      standings,
	}
}

type targetedMessage struct {
	sender Sender
	msg    *fishingpb.FishingTournamentBroadcast
}

// settleTournamentRoundLocked resolves the active round:
// - Rounds 1..2: eliminates ranks 3..4 (with consolation payouts) and escalates qualifiers into the next Sea Zone!
// - Round 3 (Final): settles full podium rewards, marks tournament finished, and grants permanent tier points.
func (r *Room) settleTournamentRoundLocked(nowMs uint64) (
	broadcastAll *fishingpb.FishingTournamentBroadcast,
	directElims []targetedMessage,
	seatUpdates []*fishingpb.FishingSeatUpdate,
	nextWave *fishingpb.FishSpawnBatch,
	payouts []tournamentPayoutJob,
) {
	if r.tournament == nil || r.tournament.finished {
		return nil, nil, nil, nil, nil
	}
	t := r.tournament
	ranked := r.rankTournamentSeatsLocked()
	isFinal := t.roundIndex >= t.cup.TotalRounds

	if isFinal {
		t.finished = true
		payoutMap := map[uint32]tournamentPayoutJob{}
		champName := "冠军道友"
		for idx, rs := range ranked {
			rank := uint32(idx + 1)
			sr := &r.seats[rs.seatIdx]
			if rank == 1 {
				champName = sr.displayName
			}
			coins, shards, shells, tierPts := calcTournamentPayout(t.cup, t.roundIndex, rank, true)
			job := tournamentPayoutJob{
				playerID:     sr.playerID,
				cup:          t.cup,
				roundReached: t.roundIndex,
				finalRank:    rank,
				coins:        coins,
				shards:       shards,
				shells:       shells,
				tierPts:      tierPts,
				isChampion:   rank == 1,
			}
			payoutMap[rs.seatIdx] = job
			if !sr.isBot && !t.settledRewards[sr.playerID] {
				t.settledRewards[sr.playerID] = true
				payouts = append(payouts, job)
			}
		}
		t.headline = fmt.Sprintf("★ 【%s】决赛圆满落幕！恭喜 %s 勇夺总冠军！", t.cup.Title, champName)
		t.lastPhase = fishingpb.TournamentPhase_TOURNAMENT_PHASE_FINISHED
		broadcastAll = &fishingpb.FishingTournamentBroadcast{
			RoomId:       r.id,
			Tournament:   r.buildTournamentProtoLocked(fishingpb.TournamentPhase_TOURNAMENT_PHASE_FINISHED, t.headline, payoutMap),
			ServerTimeMs: nowMs,
		}
		return broadcastAll, nil, nil, nil, payouts
	}

	// Non-final round (4 进 2): settle eliminated seats (ranks 3..4) first!
	cutoff := tournamentAdvanceCutoff(t.roundIndex, t.cup.TotalRounds)
	elimPayoutMap := map[uint32]tournamentPayoutJob{}
	eliminatedSeats := map[uint32]bool{}
	anyHumanQualified := false

	for idx, rs := range ranked {
		rank := uint32(idx + 1)
		sr := &r.seats[rs.seatIdx]
		if rank <= cutoff {
			if !sr.isBot {
				anyHumanQualified = true
			}
		} else {
			eliminatedSeats[rs.seatIdx] = true
			coins, shards, shells, tierPts := calcTournamentPayout(t.cup, t.roundIndex, rank, false)
			job := tournamentPayoutJob{
				playerID:     sr.playerID,
				cup:          t.cup,
				roundReached: t.roundIndex,
				finalRank:    rank,
				coins:        coins,
				shards:       shards,
				shells:       shells,
				tierPts:      tierPts,
				isChampion:   false,
			}
			elimPayoutMap[rs.seatIdx] = job
			if !sr.isBot && !t.settledRewards[sr.playerID] {
				t.settledRewards[sr.playerID] = true
				payouts = append(payouts, job)
			}
		}
	}

	// Send dedicated ELIMINATED broadcast to eliminated human players BEFORE replacing their seats!
	elimHeadline := fmt.Sprintf("本轮止步第 %d 轮（需前 %d 名晋级），已发放保底奖池与永久段位积分！", t.roundIndex, cutoff)
	elimProto := r.buildTournamentProtoLocked(fishingpb.TournamentPhase_TOURNAMENT_PHASE_ELIMINATED, elimHeadline, elimPayoutMap)
	for sIdx := range eliminatedSeats {
		sr := &r.seats[sIdx]
		if !sr.isBot && sr.sender != nil {
			directElims = append(directElims, targetedMessage{
				sender: sr.sender,
				msg: &fishingpb.FishingTournamentBroadcast{
					RoomId:       r.id,
					Tournament:   elimProto,
					ServerTimeMs: nowMs,
				},
			})
		}
		// Vacate eliminated seat (bot or eliminated human) and clear any queued bot hits/emotes.
		r.clearBotSeatLocked(sIdx)
		t.scores[sIdx] = 0
	}

	if !anyHumanQualified {
		t.finished = true
		t.lastPhase = fishingpb.TournamentPhase_TOURNAMENT_PHASE_ELIMINATED
		return nil, directElims, nil, nil, payouts
	}

	// Escalate surviving qualifiers to Round N+1 & higher Sea Zone!
	t.roundIndex++
	nextZone := tournamentSeaZoneForRound(t.cup, t.roundIndex)
	r.seaCfg = SeaConfigs[nextZone]
	t.roundStartedMs = nowMs
	t.roundEndsMs = nowMs + tournamentDurationMsForRound(t.cup, t.roundIndex)

	// Carry over 15% of previous score as earned lead & reset fair tournament chips!
	fairChips := t.cup.FairChipsPerRound
	if fairChips <= 0 {
		fairChips = 10000
	}
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied {
			r.seats[i].coins = fairChips
			r.seats[i].cannonBet = r.seaCfg.DefaultBet
			t.scores[i] = t.scores[i] * 15 / 100
		}
	}
	r.fillTournamentBotsLocked(t.roundIndex, nowMs)

	// Refresh ocean & spawn escalated fish wave (Round 3 Final spawns a Sea Boss immediately!)
	r.fishes = make(map[uint64]*fishRecord)
	r.bullets = make(map[uint64]*bulletRecord)
	r.botHits = nil
	includeBoss := t.roundIndex >= t.cup.TotalRounds
	nextWave = r.spawnWaveLocked(nowMs, 10, includeBoss)

	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied {
			seatUpdates = append(seatUpdates, &fishingpb.FishingSeatUpdate{
				RoomId:       r.id,
				SeatIndex:    i,
				Occupied:     true,
				Seat:         r.seats[i].toProto(i),
				ServerTimeMs: nowMs,
			})
		}
	}

	t.headline = fmt.Sprintf("恭喜晋级 %s！海域升级至【%s】，已重置全员公平筹码！",
		tournamentRoundTitle(t.roundIndex, t.cup.TotalRounds), r.seaCfg.Name)
	t.lastPhase = fishingpb.TournamentPhase_TOURNAMENT_PHASE_ROUND_ADVANCE
	broadcastAll = &fishingpb.FishingTournamentBroadcast{
		RoomId:       r.id,
		Tournament:   r.buildTournamentProtoLocked(fishingpb.TournamentPhase_TOURNAMENT_PHASE_ROUND_ADVANCE, t.headline, nil),
		ServerTimeMs: nowMs,
	}
	return broadcastAll, directElims, seatUpdates, nextWave, payouts
}

func (m *Manager) applyTournamentPayouts(payouts []tournamentPayoutJob) {
	for _, p := range payouts {
		if p.playerID == 0 || p.playerID >= BotPlayerIDBase {
			continue
		}
		m.store.RecordTournamentResult(
			p.playerID, p.cup, p.roundReached, p.finalRank,
			p.coins, p.shards, p.shells, p.tierPts, p.isChampion,
		)
	}
}

// AdvanceTournamentRoundNow triggers immediate round settlement / advancement (used by tests & wave tick).
func (m *Manager) AdvanceTournamentRoundNow(roomID uint64) *fishingpb.FishingTournamentBroadcast {
	m.mu.Lock()
	r, ok := m.rooms[roomID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	bcAll, directElims, seatUpds, nextWave, payouts := r.settleTournamentRoundLocked(nowMs)
	targets := r.allSendersLocked()
	r.mu.Unlock()

	m.applyTournamentPayouts(payouts)
	for _, d := range directElims {
		_ = d.sender.SendProto(d.msg)
	}
	for _, su := range seatUpds {
		broadcast(targets, su)
	}
	if nextWave != nil {
		broadcast(targets, nextWave)
	}
	if bcAll != nil {
		broadcast(targets, bcAll)
		return bcAll
	}
	if len(directElims) > 0 {
		return directElims[0].msg
	}
	return nil
}
