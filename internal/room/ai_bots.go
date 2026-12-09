package room

import (
	"math"

	fishingpb "buyu_fishing/pb"
)

const (
	BotPlayerIDBase = uint64(900000000)
	MaxBotsPerRoom  = 2
)

type botPersona struct {
	name          string
	portraitIndex uint32
	cannonID      uint32
}

var classicalBotPersonas = []botPersona{
	// 三国
	{name: "青龙关二爷", portraitIndex: HeroPortraitGuanYu, cannonID: 3},
	{name: "卧龙先生", portraitIndex: HeroPortraitZhugeLiang, cannonID: 4},
	{name: "常山赵子龙", portraitIndex: HeroPortraitZhaoYun, cannonID: 5},
	// 水浒
	{name: "禅杖鲁大师", portraitIndex: HeroPortraitLuZhishen, cannonID: 2},
	{name: "豹子头林冲", portraitIndex: HeroPortraitLinChong, cannonID: 4},
	{name: "打虎武二郎", portraitIndex: HeroPortraitWuSong, cannonID: 3},
	// 西游
	{name: "花果山大圣", portraitIndex: HeroPortraitSunWukong, cannonID: 6},
	{name: "天蓬招财君", portraitIndex: HeroPortraitZhuBajie, cannonID: 2},
	{name: "风火小哪吒", portraitIndex: HeroPortraitNeZha, cannonID: 5},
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
func (r *Room) evictOneBotLocked(nowMs uint64) (uint32, bool, *fishingpb.FishingSeatUpdate, *fishingpb.FishingFactionBondUpdate) {
	for i := int(MaxSeatsPerRoom - 1); i >= 0; i-- {
		if r.seats[i].occupied && r.seats[i].isBot {
			idx := uint32(i)
			r.seats[i] = seatRecord{}
			bondUpd := r.recomputeBondLocked(nowMs)
			seatUpd := &fishingpb.FishingSeatUpdate{
				RoomId:       r.id,
				SeatIndex:    idx,
				Occupied:     false,
				ServerTimeMs: nowMs,
			}
			return idx, true, seatUpd, bondUpd
		}
	}
	return 0, false, nil, nil
}

// reconcileBotsLocked maintains lively AI table companions when only 1 human is playing,
// immediately yields seats when a 2nd human joins, and clears all bots when the room is empty.
func (r *Room) reconcileBotsLocked(nowMs uint64) ([]*fishingpb.FishingSeatUpdate, *fishingpb.FishingFactionBondUpdate) {
	// Fair tournaments manage their own 4-seat bracket across rounds; private friend rooms with bots disabled keep seats empty for friends
	if r.tournament != nil || !r.allowBots {
		return nil, nil
	}
	humans, bots := r.countSeatsLocked()
	var seatUpdates []*fishingpb.FishingSeatUpdate
	changed := false

	// If no online human OR >= 2 online humans, remove bots so real players have full control
	if humans == 0 || humans >= 2 {
		if bots > 0 {
			for i := uint32(0); i < MaxSeatsPerRoom; i++ {
				if r.seats[i].occupied && r.seats[i].isBot {
					r.seats[i] = seatRecord{}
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

	// Exactly 1 online human: populate up to 2 lively AI companions (first matching human's classical faction!)
	if bots < MaxBotsPerRoom {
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

		for i := uint32(0); i < MaxSeatsPerRoom && bots < MaxBotsPerRoom; i++ {
			if r.seats[i].occupied {
				continue
			}
			persona := pickBotPersona(humanFaction, usedPortraits, r.rng.Intn(len(classicalBotPersonas)))
			usedPortraits[persona.portraitIndex] = true
			r.nextBotSeq++
			botID := BotPlayerIDBase + r.id*100 + r.nextBotSeq
			r.reserveSeatLocked(i, botID, persona.name, persona.portraitIndex, persona.cannonID, 2, 12, DefaultStartCoins)
			r.seats[i].isBot = true
			r.seats[i].online = true
			bots++
			changed = true
			seatUpdates = append(seatUpdates, &fishingpb.FishingSeatUpdate{
				RoomId:       r.id,
				SeatIndex:    i,
				Occupied:     true,
				Seat:         r.seats[i].toProto(i),
				ServerTimeMs: nowMs,
			})
		}
	}

	if changed {
		return seatUpdates, r.recomputeBondLocked(nowMs)
	}
	return nil, nil
}

func pickBotPersona(preferredFaction fishingpb.FactionBondType, used map[uint32]bool, startOffset int) botPersona {
	if preferredFaction != fishingpb.FactionBondType_FACTION_BOND_NONE {
		for _, p := range classicalBotPersonas {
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

// tickBotsLocked simulates realistic AI companion shots, Boss focus-fire, captures, and friendly emotes.
func (r *Room) tickBotsLocked(nowMs uint64, deterministic bool) (
	fires []*fishingpb.FishingFireBroadcast,
	captures []*fishingpb.FishingCaptureBroadcast,
	emotes []*fishingpb.FishingEmoteBroadcast,
	raceUpd *fishingpb.FishingRaceBroadcast,
	tournamentUpd *fishingpb.FishingTournamentBroadcast,
) {
	if len(r.fishes) == 0 {
		return nil, nil, nil, nil, nil
	}
	// Pick primary target: prioritize Boss (triggers 2+ player Co-op Focus Combo!), otherwise highest-multiplier non-bounty fish
	var targetFish *fishRecord
	for _, f := range r.fishes {
		if f.species.IsBoss && f.info.CurHp > 0 {
			targetFish = f
			break
		}
		if f.info.IsBounty {
			continue // Never steal human player's Table Bounty!
		}
		if targetFish == nil || f.species.Multiplier > targetFish.species.Multiplier {
			targetFish = f
		}
	}
	if targetFish == nil {
		return nil, nil, nil, nil, nil
	}

	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		seat := &r.seats[i]
		if !seat.occupied || !seat.isBot || !seat.online {
			continue
		}
		if seat.coins < int64(seat.cannonBet)*2 {
			seat.coins = DefaultStartCoins
		}
		// Compute plausible aim angle from bot seat toward target fish
		seatX := float64(-360)
		if i%2 == 1 {
			seatX = 360
		}
		seatY := float64(-410)
		if i >= 2 {
			seatY = 410
		}
		dx := float64(targetFish.info.CtrlX) - seatX
		dy := float64(targetFish.info.CtrlY) - seatY
		aimDeg := float32(math.Atan2(dy, dx) * 180.0 / math.Pi)

		seat.coins -= int64(seat.cannonBet)
		seat.aimAngleDeg = aimDeg
		r.nextBulletID++
		bid := r.nextBulletID
		fires = append(fires, &fishingpb.FishingFireBroadcast{
			RoomId:         r.id,
			SeatIndex:      i,
			PlayerId:       seat.playerID,
			BulletId:       bid,
			CannonId:       seat.cannonID,
			CannonBet:      seat.cannonBet,
			AimAngleDeg:    aimDeg,
			TargetFishId:   targetFish.info.FishId,
			RemainingCoins: seat.coins,
			FeverActive:    seat.feverUntilMs > nowMs,
			ServerTimeMs:   nowMs,
		})

		// Register recent hitter so human focusing the same fish immediately gets 2-3x Co-op Focus Combo!
		if targetFish.recentHitters == nil {
			targetFish.recentHitters = make(map[uint64]uint64)
		}
		targetFish.recentHitters[seat.playerID] = nowMs
		var coopFocus uint32
		for _, ts := range targetFish.recentHitters {
			if nowMs >= ts && nowMs-ts <= CoopFocusWindowMs {
				coopFocus++
			}
		}

		if targetFish.species.IsBoss {
			// Chip Boss HP without stealing the killing blow (leave >= 1 HP for human hero kill!)
			if targetFish.info.CurHp > 1 {
				dmg := seat.cannonBet * 6
				if dmg >= targetFish.info.CurHp {
					dmg = targetFish.info.CurHp - 1
				}
				if targetFish.bossDamages == nil {
					targetFish.bossDamages = make(map[uint64]uint32)
				}
				targetFish.bossDamages[seat.playerID] += dmg
				targetFish.info.CurHp -= dmg
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId:         r.id,
					SeatIndex:      i,
					PlayerId:       seat.playerID,
					BulletId:       bid,
					FishId:         targetFish.info.FishId,
					Captured:       false,
					PlayerCoins:    seat.coins,
					FishCurHp:      targetFish.info.CurHp,
					FishMaxHp:      targetFish.info.MaxHp,
					IsBoss:         true,
					CoopFocusCount: coopFocus,
					ServerTimeMs:   nowMs,
				})
			}
			if !deterministic && r.rng.Intn(100) < 18 {
				emotes = append(emotes, &fishingpb.FishingEmoteBroadcast{
					RoomId: r.id, SeatIndex: i, PlayerId: seat.playerID, DisplayName: seat.displayName,
					EmoteId: "focus-boss", Text: QuickEmoteTexts["focus-boss"], ServerTimeMs: nowMs,
				})
			}
		} else {
			// Gentle capture probability so bot catches fish cleanly & competes in 60s Fishing Race
			if deterministic || r.rng.Float64() < 0.28 {
				rw := int64(seat.cannonBet) * int64(targetFish.species.Multiplier)
				seat.coins += rw
				delete(r.fishes, targetFish.info.FishId)
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId:         r.id,
					SeatIndex:      i,
					PlayerId:       seat.playerID,
					BulletId:       bid,
					FishId:         targetFish.info.FishId,
					Captured:       true,
					RewardCoins:    rw,
					PlayerCoins:    seat.coins,
					CoopFocusCount: coopFocus,
					ServerTimeMs:   nowMs,
				})
				if upd := r.addRaceScoreLocked(i, targetFish.species.Multiplier, nowMs); upd != nil {
					raceUpd = upd
				}
				if r.tournament != nil {
					if tUpd := r.addTournamentScoreLocked(i, targetFish.species.Multiplier*10, nowMs); tUpd != nil {
						tournamentUpd = tUpd
					}
				}
				if !deterministic && r.rng.Intn(100) < 20 {
					emotes = append(emotes, &fishingpb.FishingEmoteBroadcast{
						RoomId: r.id, SeatIndex: i, PlayerId: seat.playerID, DisplayName: seat.displayName,
						EmoteId: "nice", Text: QuickEmoteTexts["nice"], ServerTimeMs: nowMs,
					})
				}
				break // Fish was captured; next bot waits for next tick
			}
		}
	}
	return fires, captures, emotes, raceUpd, tournamentUpd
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
	seatUpds, bondUpd := r.reconcileBotsLocked(nowMs)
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
	fires, caps, emotes, raceUpd, tUpd := r.tickBotsLocked(nowMs, m.Deterministic)
	targets := r.allSendersLocked()
	r.mu.Unlock()
	for _, f := range fires {
		broadcast(targets, f)
	}
	for _, c := range caps {
		broadcast(targets, c)
	}
	for _, e := range emotes {
		broadcast(targets, e)
	}
	if raceUpd != nil {
		broadcast(targets, raceUpd)
	}
	if tUpd != nil {
		broadcast(targets, tUpd)
	}
	return len(fires)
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
