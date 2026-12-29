package room

import (
	"testing"

	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

type stubSender struct {
	msgs []proto.Message
}

func (s *stubSender) SendProto(msg proto.Message) error {
	s.msgs = append(s.msgs, msg)
	return nil
}

func (s *stubSender) Close() error { return nil }

func TestChoreographedFormationsAndSameSpeciesNet(t *testing.T) {
	m := NewManager("v5-test-secret", nil, nil)
	defer m.Stop()
	m.Deterministic = true
	now := m.nowMs()
	r := newTestRoom(101, fishingpb.FishingSeaZone_SEA_CORAL, fishingpb.RotationMode_ROTATION_MODE_NONE, now)
	m.mu.Lock()
	m.rooms[r.id] = r
	m.mu.Unlock()

	for _, name := range []string{"八卦灵阵", "双龙戏珠", "锦鲤长河", "灵龟护阵", "一网打尽潮"} {
		r.fishes = make(map[uint64]*fishRecord)
		batch := r.spawnFormationLocked(now, name)
		if len(batch.Fishes) < 9 {
			t.Fatalf("formation %s spawned only %d fishes", name, len(batch.Fishes))
		}
	}

	// Verify 一网打尽 sweeps all same-species fishes in one hit
	r.fishes = make(map[uint64]*fishRecord)
	leader := addTestFish(r, 10, now-5000, -400, 0, 0, 0, 400, 0, FishSpecialSameSpeciesNet)
	for i := 0; i < 4; i++ {
		addTestFish(r, 10, now-5000, -200+float32(i*80), 0, 0, 0, 400, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	}
	otherSp := addTestFish(r, 12, now-5000, 0, 120, 0, 120, 400, 120, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	r.bullets[501] = &bulletRecord{bulletID: 501, seatIndex: 0, playerID: 10001, bet: 10}
	beforeCoins := r.seats[0].coins
	m.HandleHit(r, 0, &fishingpb.FishingHitRequest{BulletId: 501, FishId: leader.info.FishId})

	if _, stillAlive := r.fishes[otherSp.info.FishId]; !stillAlive {
		t.Fatal("same-species net should keep unrelated species alive when >=2 same-species exist")
	}
	if len(r.fishes) != 1 {
		t.Fatalf("expected all 5 same-species fishes swept leaving 1 fish, got %d", len(r.fishes))
	}
	if r.seats[0].coins <= beforeCoins {
		t.Fatal("expected positive coins from same-species net sweep")
	}
}

func TestDragonLaserBetLockAndVortexCrab(t *testing.T) {
	m := NewManager("v5-test-secret", nil, nil)
	defer m.Stop()
	m.Deterministic = true
	now := m.nowMs()
	r := newTestRoom(102, fishingpb.FishingSeaZone_SEA_PALACE, fishingpb.RotationMode_ROTATION_MODE_NONE, now)
	m.mu.Lock()
	m.rooms[r.id] = r
	m.mu.Unlock()

	// Catch laser crate at bet=10, then switch cannonBet to 1000 -> laser must still pay at bet=10!
	crate := addTestFish(r, 18, now-5000, 0, 0, 0, 0, 400, 0, FishSpecialLaserCrate)
	r.bullets[601] = &bulletRecord{bulletID: 601, seatIndex: 0, playerID: 10001, bet: 10}
	m.HandleHit(r, 0, &fishingpb.FishingHitRequest{BulletId: 601, FishId: crate.info.FishId})
	if !r.seats[0].laserReady || r.seats[0].laserBet != 10 {
		t.Fatalf("expected laserReady=true laserBet=10, got ready=%v bet=%d", r.seats[0].laserReady, r.seats[0].laserBet)
	}

	r.seats[0].cannonBet = 1000
	for i := 0; i < 5; i++ {
		addTestFish(r, 20, now-5000, -200+float32(i*80), 0, 0, 0, 600, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	}
	res, err := m.FireDragonLaser(r.id, 10001, 45)
	if err != nil {
		t.Fatalf("FireDragonLaser failed: %v", err)
	}
	if res.SweptCount == 0 || res.TotalCoins > 650 {
		t.Fatalf("laser must sweep fishes AND cap payout using locked bet=10 (<=650), got count=%d coins=%d", res.SweptCount, res.TotalCoins)
	}
	if r.seats[0].laserReady {
		t.Fatal("laserReady must clear after firing")
	}

	// Verify Vortex Crab sweeps nearby fishes
	crab := addTestFish(r, 24, now-5000, 0, 0, 0, 0, 200, 0, FishSpecialVortexCrab)
	addTestFish(r, 18, now-5000, 60, 40, 60, 40, 200, 40, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	addTestFish(r, 18, now-5000, -70, -30, -70, -30, 200, -30, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	r.bullets[602] = &bulletRecord{bulletID: 602, seatIndex: 0, playerID: 10001, bet: 10}
	m.HandleHit(r, 0, &fishingpb.FishingHitRequest{BulletId: 602, FishId: crab.info.FishId})
	if len(r.fishes) != 0 {
		t.Fatalf("expected vortex crab to sweep nearby fishes, remaining=%d", len(r.fishes))
	}
}

func TestRoguePerkZeroGrindOfferPickAndLeaveReset(t *testing.T) {
	m := NewManager("v5-test-secret", nil, nil)
	defer m.Stop()
	m.Deterministic = true
	now := m.nowMs()
	r := newTestRoom(103, fishingpb.FishingSeaZone_SEA_SHALLOW, fishingpb.RotationMode_ROTATION_MODE_NONE, now)
	snd := &stubSender{}
	r.seats[0].sender = snd
	r.seats[0].totalCaught = 14
	r.seats[0].nextRogueMilestone = 15
	m.mu.Lock()
	m.rooms[r.id] = r
	m.mu.Unlock()

	f := addTestFish(r, 5, now-5000, 0, 0, 0, 0, 400, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	r.bullets[701] = &bulletRecord{bulletID: 701, seatIndex: 0, playerID: 10001, bet: 1}
	m.HandleHit(r, 0, &fishingpb.FishingHitRequest{BulletId: 701, FishId: f.info.FishId})

	if len(r.seats[0].pendingRogueOffer) != 3 {
		t.Fatalf("expected 3 free rogue perk choices at milestone 15, got %v", r.seats[0].pendingRogueOffer)
	}
	pickID := r.seats[0].pendingRogueOffer[0]
	spec, active, err := m.PickRoguePerk(r.id, 10001, pickID)
	if err != nil || spec.ID != pickID || len(active) != 1 {
		t.Fatalf("PickRoguePerk failed: spec=%+v active=%v err=%v", spec, active, err)
	}

	// Leaving table must completely clear temporary rogue perks (zero grind / zero carryover!)
	m.Detach(r, 0, snd, true)
	if len(r.seats[0].roguePerks) != 0 || r.seats[0].laserReady {
		t.Fatal("leaving table must reset all temporary rogue perks and super weapons")
	}
}

func TestBonusEggMiniGameCashOutAndConsolationFloor(t *testing.T) {
	m := NewManager("v5-test-secret", nil, nil)
	defer m.Stop()
	m.Deterministic = true
	now := m.nowMs()
	r := newTestRoom(104, fishingpb.FishingSeaZone_SEA_CORAL, fishingpb.RotationMode_ROTATION_MODE_NONE, now)
	m.mu.Lock()
	m.rooms[r.id] = r
	m.mu.Unlock()

	// Flow A: Stage 1 guaranteed win -> Stage 2 win -> Cash Out
	ev := r.maybeStartBonusEggLocked(0, 10, "玄武灵龟", now)
	if ev == nil || r.seats[0].bonusGame == nil || !r.seats[0].bonusGame.Active {
		t.Fatal("expected bonus egg game started")
	}
	r1, err := m.ActBonusEggGame(r.id, 10001, "pick_egg", 0)
	if err != nil || !r1.Won || r1.Stage != 2 || r1.Finished {
		t.Fatalf("stage 1 must be guaranteed win: %+v err=%v", r1, err)
	}
	r2, err := m.ActBonusEggGame(r.id, 10001, "pick_egg", 0)
	if err != nil || !r2.Won || r2.Stage != 3 || r2.AccumulatedCoins != r1.AccumulatedCoins*2 {
		t.Fatalf("stage 2 win should double coins: %+v err=%v", r2, err)
	}
	before := r.seats[0].coins
	r3, err := m.ActBonusEggGame(r.id, 10001, "cash_out", 0)
	if err != nil || !r3.Finished || r.seats[0].coins != before+r2.AccumulatedCoins {
		t.Fatalf("cash_out failed: %+v err=%v", r3, err)
	}

	// Flow B: Stage 2 miss still grants 40% consolation floor (never empty-handed!)
	r.seats[0].lastBonusEggMs = 0
	r.maybeStartBonusEggLocked(0, 10, "金龙锦鲤", now+60000)
	_, _ = m.ActBonusEggGame(r.id, 10001, "pick_egg", 0)
	beforeLoss := r.seats[0].coins
	rLoss, err := m.ActBonusEggGame(r.id, 10001, "pick_egg", 2) // eggIndex != 0 misses in Deterministic mode
	if err != nil || rLoss.Won || !rLoss.Finished || rLoss.FinalPayout <= 0 || r.seats[0].coins != beforeLoss+rLoss.FinalPayout {
		t.Fatalf("stage 2 miss must still pay 40%% consolation floor: %+v err=%v", rLoss, err)
	}
}
