package room

import (
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"buyu_fishing/internal/player"
	fishingpb "buyu_fishing/pb"
)

func newTestRoom(seed int64, zone fishingpb.FishingSeaZone, rotMode fishingpb.RotationMode, nowMs uint64) *Room {
	cfg := SeaConfigs[zone]
	r := &Room{
		id:         1001,
		seaCfg:     cfg,
		allowBots:  true,
		fishes:     make(map[uint64]*fishRecord),
		bullets:    make(map[uint64]*bulletRecord),
		swords:     make(map[uint64]*swordRecord),
		redPackets: make(map[uint64]*redPacketRecord),
		rng:        rand.New(rand.NewSource(seed)),
	}
	r.initRotationLocked(nowMs, rotMode)
	r.reserveSeatLocked(0, 10001, "真人道友", HeroPortraitGuanYu, 2, 2, 10, DefaultStartCoins)
	r.seats[0].online = true
	return r
}

func addTestFish(r *Room, spIdx uint32, spawnMs uint64, sx, sy, cx, cy, ex, ey float32, special fishingpb.FishSpecialTag) *fishRecord {
	r.nextFishID++
	sp := SpeciesByIndex(spIdx)
	info := &fishingpb.FishEntityInfo{
		FishId:       r.nextFishID,
		SpeciesIndex: sp.Index,
		ActorId:      sp.ActorID,
		SpawnTimeMs:  spawnMs,
		DurationMs:   18000,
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
		SpecialTag:   special,
	}
	fr := &fishRecord{
		info:        info,
		species:     sp,
		expiresAt:   time.Now().Add(30 * time.Second),
		bossDamages: make(map[uint64]uint32),
	}
	r.fishes[info.FishId] = fr
	return fr
}

func TestBotStaggeredArrivalAndImmediateYield(t *testing.T) {
	t0 := uint64(1_700_000_000_000)
	r := newTestRoom(101, fishingpb.FishingSeaZone_SEA_SHALLOW, fishingpb.RotationMode_ROTATION_MODE_NONE, t0)

	// Non-immediate live reconcile schedules staggered arrival rather than popping 2 bots on frame 0.
	if upds, _ := r.reconcileBotsLocked(t0, false); len(upds) != 0 {
		t.Fatalf("expected 0 instant bots on t0 in live staggered mode, got %d", len(upds))
	}
	if r.botNextFillMs <= t0+1000 {
		t.Fatalf("expected first bot arrival scheduled >1s later, got delta=%dms", r.botNextFillMs-t0)
	}

	// Step past first arrival -> spawns exactly 1 bot (matching human's Three Kingdoms faction).
	t1 := r.botNextFillMs + 10
	upds1, bond1 := r.reconcileBotsLocked(t1, false)
	if len(upds1) != 1 || bond1 == nil || bond1.Bond.BondType != fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS {
		t.Fatalf("expected 1 staggered faction-matched bot at t1, got upds=%d bond=%+v", len(upds1), bond1)
	}
	if r.botNextFillMs <= t1+2000 {
		t.Fatalf("expected second bot arrival staggered >2s after first, got delta=%dms", r.botNextFillMs-t1)
	}

	// Step past second arrival -> spawns 2nd bot; neither bot may claim roomThemeID.
	t2 := r.botNextFillMs + 10
	upds2, _ := r.reconcileBotsLocked(t2, false)
	if len(upds2) != 1 {
		t.Fatalf("expected 2nd staggered bot at t2, got %d", len(upds2))
	}
	for i := 0; i < MaxSeatsPerRoom; i++ {
		if r.seats[i].occupied && r.seats[i].isBot && r.seats[i].roomThemeID != "" {
			t.Fatalf("bot seat %d must never set shared roomThemeID", i)
		}
	}

	// Second real human joins -> immediate reconcile evicts all bots & pending bot state.
	r.reserveSeatLocked(3, 10002, "好友二号", HeroPortraitZhaoYun, 1, 1, 0, DefaultStartCoins)
	r.seats[3].online = true
	r.botHits = append(r.botHits, pendingBotHit{seatIndex: 1, playerID: r.seats[1].playerID, hitAtMs: t2 + 500})
	evicts, _ := r.reconcileBotsLocked(t2+100, true)
	if len(evicts) != 2 || len(r.botHits) != 0 {
		t.Fatalf("expected 2 bots evicted and botHits cleared, got evicts=%d hits=%d", len(evicts), len(r.botHits))
	}
}

func TestBotBezierAimFlightDelayAndHumanCadence(t *testing.T) {
	t0 := uint64(1_700_000_000_000)
	r := newTestRoom(202, fishingpb.FishingSeaZone_SEA_CORAL, fishingpb.RotationMode_ROTATION_MODE_NONE, t0)
	r.reconcileBotsLocked(t0, true)

	// Spawn fish whose real Bezier position at t=0.25 is far from Ctrl=(0, 300) to verify real tracking.
	for k := 0; k < 8; k++ {
		addTestFish(r, uint32(6+k*2), t0-3500, -900, float32(-220+k*60), 0, 340, 900, float32(-180+k*50), fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	}

	var fireTimesBySeat [MaxSeatsPerRoom][]uint64
	totalFires := 0
	totalDelayedCaptures := 0
	sameTickCaptures := 0
	var distinctTargets = map[uint64]bool{}
	var seenBetChange bool

	now := t0
	for step := 0; step < 90; step++ { // 90 * 150ms = 13.5 seconds of simulated live play
		now += 150
		if len(r.fishes) < 5 {
			addTestFish(r, uint32(8+step%12), now-3000, -900, -150, 0, 200, 900, -120, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
		}
		out := r.tickBotsStepLocked(now, false, nil)
		for _, su := range out.seatUpdates {
			if su.Seat != nil && su.Seat.CannonBet != r.seaCfg.DefaultBet {
				seenBetChange = true
			}
		}
		firedIDs := map[uint64]bool{}
		for _, f := range out.fires {
			totalFires++
			firedIDs[f.BulletId] = true
			fireTimesBySeat[f.SeatIndex] = append(fireTimesBySeat[f.SeatIndex], now)
			if f.TargetFishId != 0 {
				distinctTargets[f.TargetFishId] = true
			}
		}
		for _, c := range out.captures {
			if firedIDs[c.BulletId] {
				sameTickCaptures++
			} else {
				totalDelayedCaptures++
			}
		}
	}

	if totalFires < 10 {
		t.Fatalf("expected lively bot firing across 13.5s, got only %d shots", totalFires)
	}
	if sameTickCaptures != 0 || totalDelayedCaptures == 0 {
		t.Fatalf("expected flight-delayed hit resolution (sameTick=%d delayed=%d)", sameTickCaptures, totalDelayedCaptures)
	}
	if len(distinctTargets) < 2 {
		t.Fatalf("expected bots to target multiple distinct fish instead of locking 1 fish, got %d", len(distinctTargets))
	}
	// Verify human-like non-uniform cadence (both quick burst intervals <=350ms and idle pauses >=450ms).
	var hasShortGap, hasIdleGap bool
	for _, ts := range fireTimesBySeat {
		for i := 1; i < len(ts); i++ {
			gap := ts[i] - ts[i-1]
			if gap <= 350 {
				hasShortGap = true
			}
			if gap >= 450 {
				hasIdleGap = true
			}
		}
	}
	if !hasShortGap || !hasIdleGap {
		t.Fatalf("expected both burst cadence (<=350ms) and human idle pauses (>=450ms), got short=%v idle=%v", hasShortGap, hasIdleGap)
	}
	if !seenBetChange {
		t.Fatalf("expected bots to dynamically adjust cannonBet over 13.5s in SEA_CORAL")
	}

	// Verify evalFishPosition matches quadratic Bezier midpoint formula exactly.
	probe := &fishingpb.FishEntityInfo{
		SpawnTimeMs: 1000, DurationMs: 10000,
		StartX: -800, StartY: -200, CtrlX: 0, CtrlY: 400, EndX: 800, EndY: -200,
	}
	x, y, prog, vis := evalFishPosition(probe, 6000, 0)
	if !vis || math.Abs(prog-0.5) > 1e-6 || math.Abs(x-0) > 1e-3 || math.Abs(y-100) > 1e-3 {
		t.Fatalf("Bezier midpoint mismatch: got (%.2f, %.2f, t=%.2f, vis=%v), want (0, 100, 0.5, true)", x, y, prog, vis)
	}
}

func TestBotBossWarningGuardParryAndLowHpYield(t *testing.T) {
	t0 := uint64(1_700_000_000_000)
	r := newTestRoom(303, fishingpb.FishingSeaZone_SEA_SHALLOW, fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT, t0)
	r.reconcileBotsLocked(t0, true)

	boss := addTestFish(r, 34, t0-4000, -800, 0, 0, 100, 800, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	addTestFish(r, 10, t0-4000, -500, -100, 0, -50, 500, -100, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	r.seats[0].guardUntilMs = t0 + GuardDurationMs // Human casts Guard too.

	// Trigger Boss 2.5s telegraph warning -> bots schedule delayed SKILL_GUARD (450..1500ms).
	r.notifyBotsBossWarningLocked(boss, t0)
	for i := 1; i <= 2; i++ {
		if r.seats[i].bot.pendingGuardAtMs != 0 && r.seats[i].bot.pendingGuardAtMs < t0+450 {
			t.Fatalf("bot %d guard reaction too fast (robotic): %dms", i, r.seats[i].bot.pendingGuardAtMs-t0)
		}
	}

	// Force Earth Rebound / high guard probability so both bots definitely guard within 2.5s window.
	for i := 1; i <= 2; i++ {
		if r.seats[i].bot.pendingGuardAtMs == 0 {
			r.seats[i].bot.pendingGuardAtMs = t0 + 700 + uint64(i*200)
		}
	}
	guardBroadcasts := 0
	for ms := t0 + 150; ms <= t0+2100; ms += 150 {
		out := r.tickBotsStepLocked(ms, false, nil)
		for _, sk := range out.skills {
			if sk.Skill == fishingpb.FishingSkillType_SKILL_GUARD {
				guardBroadcasts++
			}
		}
	}
	if guardBroadcasts < 2 {
		t.Fatalf("expected bots to react with SKILL_GUARD during Boss telegraph, got %d", guardBroadcasts)
	}
	atk := r.executeBossAttackLocked(boss, t0+2200)
	if atk.BossExposedPct != 35 || atk.GuardedCount != 3 {
		t.Fatalf("expected full-table 3/3 parry triggering +35%% Boss Expose, got pct=%d guarded=%d/%d",
			atk.BossExposedPct, atk.GuardedCount, atk.TotalActiveSeats)
	}

	// Low-HP Boss natural yield: drop Boss to 5% HP and verify bots peel off & never kill Boss.
	boss.info.CurHp = boss.info.MaxHp * 5 / 100
	boss.exposedUntilMs = 0
	for i := 1; i <= 2; i++ {
		r.seats[i].bot.commandFocusBossUntilMs = 0
		r.seats[i].bot.targetFishID = 0
	}
	nonBossPicks := 0
	for trial := 0; trial < 20; trial++ {
		picked, _, _, _ := r.pickBotTargetLocked(1, r.seats[1].bot, t0+5000, false)
		if picked != nil && !picked.species.IsBoss {
			nonBossPicks++
		}
	}
	if nonBossPicks < 15 {
		t.Fatalf("expected bots to naturally peel off <8%% HP Boss to leave hero kill, got %d/20 non-boss picks", nonBossPicks)
	}
}

func TestBotObeysHumanEmotesAndReactsWithDelay(t *testing.T) {
	t0 := uint64(1_700_000_000_000)
	r := newTestRoom(404, fishingpb.FishingSeaZone_SEA_SHALLOW, fishingpb.RotationMode_ROTATION_MODE_NONE, t0)
	r.reconcileBotsLocked(t0, true)
	// Ensure seat 1 is TacticalSupport with plenty of coins for ice command test.
	r.seats[1].bot.archetype = botStyleTacticalSupport
	r.seats[1].bot.emoteCooldownMs = 0

	// 1. Human sends "ice-now" -> bot schedules delayed SKILL_ICE and freezes table!
	r.notifyBotsHumanEmoteLocked(0, "ice-now", t0)
	if r.seats[1].bot.pendingSkill != fishingpb.FishingSkillType_SKILL_ICE || r.seats[1].bot.pendingSkillAtMs < t0+550 {
		t.Fatalf("expected tactical bot to queue delayed SKILL_ICE, got sk=%v at=%d", r.seats[1].bot.pendingSkill, r.seats[1].bot.pendingSkillAtMs)
	}
	froze := false
	gotReplyEmote := false
	for ms := t0 + 150; ms <= t0+2000; ms += 150 {
		out := r.tickBotsStepLocked(ms, false, nil)
		for _, sk := range out.skills {
			if sk.Skill == fishingpb.FishingSkillType_SKILL_ICE && sk.FrozenUntilMs > ms {
				froze = true
			}
		}
		if len(out.emotes) > 0 {
			gotReplyEmote = true
		}
	}
	if !froze || !gotReplyEmote {
		t.Fatalf("expected bot to obey ice-now (froze=%v) and reply with delayed emote (%v)", froze, gotReplyEmote)
	}

	// 2. Human sends "focus-boss" while a Boss is present -> bots immediately mark commandFocusBossUntilMs!
	t1 := t0 + 2500
	addTestFish(r, 34, t1-2000, -800, 0, 0, 100, 800, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	r.notifyBotsHumanEmoteLocked(0, "focus-boss", t1)
	if r.seats[1].bot.commandFocusBossUntilMs <= t1 || r.seats[2].bot.commandFocusBossUntilMs <= t1 {
		t.Fatalf("expected all bots to honor human focus-boss command")
	}
	// Anti-spam check: immediate follow-up emote within 5.5s table cooldown must be suppressed.
	suppressed := true
	for ms := t1 + 150; ms <= t1+2500; ms += 150 {
		out := r.tickBotsStepLocked(ms, false, nil)
		if len(out.emotes) > 0 {
			suppressed = false
		}
	}
	if !suppressed {
		t.Fatalf("expected table-wide emote cooldown to suppress rapid bot emote spam")
	}
}

func TestBotModesPolarityCloneVoteAndTournamentFairness(t *testing.T) {
	t0 := uint64(1_700_000_000_000)

	// 1. Polarity Tide adaptation: Yang prefers small (<=10x), Yin prefers big (>=15x).
	rPol := newTestRoom(505, fishingpb.FishingSeaZone_SEA_CORAL, fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE, t0)
	rPol.reconcileBotsLocked(t0, true)
	rPol.seats[1].bot.archetype = botStyleSwarmFarmer
	smallFish := addTestFish(rPol, 1, t0-4000, -600, -100, 0, -80, 600, -100, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE) // 2x
	bigFish := addTestFish(rPol, 26, t0-4000, -600, -100, 0, -80, 600, -100, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)  // 40x
	_ = smallFish
	_ = bigFish

	rPol.rotation.activePolarity = 1 // Yang
	yangSmall := 0
	for k := 0; k < 40; k++ {
		p, _, _, _ := rPol.pickBotTargetLocked(1, rPol.seats[1].bot, t0, false)
		if p != nil && p.species.Multiplier <= 10 {
			yangSmall++
		}
	}
	rPol.rotation.activePolarity = 2 // Yin
	yinBig := 0
	for k := 0; k < 40; k++ {
		p, _, _, _ := rPol.pickBotTargetLocked(1, rPol.seats[1].bot, t0, false)
		if p != nil && p.species.Multiplier >= 15 {
			yinBig++
		}
	}
	if yangSmall < 15 || yinBig < 30 {
		t.Fatalf("expected Polarity Tide to shift bot targeting (yangSmall=%d/40 yinBig=%d/40)", yangSmall, yinBig)
	}

	// 2. Clone Frenzy: bots stagger votes cleanly during voting phase.
	rClone := newTestRoom(606, fishingpb.FishingSeaZone_SEA_SHALLOW, fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY, t0)
	rClone.reconcileBotsLocked(t0, true)
	for ms := t0 + 150; ms <= t0+9500; ms += 150 {
		rClone.tickBotsStepLocked(ms, false, nil)
	}
	if len(rClone.rotation.cloneVotes) != 2 {
		t.Fatalf("expected 2 bots to cast Clone Frenzy votes, got %d", len(rClone.rotation.cloneVotes))
	}

	// 3. Fair Tournament: natural player-like names (no robotic prefixes), fair stats, soft rubber-banding, finite chips.
	rTour := newTestRoom(707, fishingpb.FishingSeaZone_SEA_DEEP, fishingpb.RotationMode_ROTATION_MODE_NONE, t0)
	rTour.tournament = &tournamentRoomState{
		id:             9001,
		cup:            &player.TournamentCupSpec{ID: "cup_fortune_grand", TotalRounds: 3, FairChipsPerRound: 10000},
		roundIndex:     2,
		roundStartedMs: t0,
		roundEndsMs:    t0 + 45000,
		settledRewards: make(map[uint64]bool),
	}
	rTour.fillTournamentBotsLocked(2, t0)
	for i := 1; i < MaxSeatsPerRoom; i++ {
		sr := &rTour.seats[i]
		if !sr.isBot || sr.cannonLevel != 1 || sr.cannonPowerPct != 0 || sr.coins != 10000 {
			t.Fatalf("tournament bot seat %d broke fair stat invariants: lvl=%d pow=%d coins=%d", i, sr.cannonLevel, sr.cannonPowerPct, sr.coins)
		}
		if strings.Contains(sr.displayName, "半决赛·") || strings.Contains(sr.displayName, "决赛·") {
			t.Fatalf("tournament bot name %q still has robotic round prefix", sr.displayName)
		}
	}
	// Rubber-banding direction check: trailing vs leading human.
	rTour.tournament.scores[0] = 3000
	rTour.tournament.scores[1] = 500
	cadTrail, biasTrail := rTour.computeRubberBandLocked(1)
	rTour.tournament.scores[0] = 500
	rTour.tournament.scores[1] = 3000
	cadLead, biasLead := rTour.computeRubberBandLocked(1)
	if !(cadTrail < 1.0 && biasTrail > 1.0 && cadLead > 1.0 && biasLead < 1.0) {
		t.Fatalf("unexpected tournament rubber-banding: trail=(%.2f,%.2f) lead=(%.2f,%.2f)", cadTrail, biasTrail, cadLead, biasLead)
	}
	// Finite fair chips: broke tournament bot does NOT print free coins!
	rTour.seats[1].coins = 0
	for ms := t0 + 150; ms <= t0+5000; ms += 150 {
		rTour.tickBotsStepLocked(ms, false, nil)
	}
	if rTour.seats[1].coins != 0 {
		t.Fatalf("tournament bot must never print free coins when broke, got %d", rTour.seats[1].coins)
	}
}
