package room

import (
	"testing"

	fishingpb "buyu_fishing/pb"
)

func TestCapCaptureProbBoundsEveryCatalogFish(t *testing.T) {
	const bet = 100
	for _, sp := range FishCatalog {
		if sp.IsBoss {
			continue
		}
		// Worst case stacks: +20% cannon power, fever and every prob buff hit the 0.88 ceiling,
		// and the reward carries the largest payout stack (polarity x2, fever, hero, bond, co-op).
		prob := 0.88
		reward := int64(bet) * int64(sp.Multiplier) * 2 * 125 * 112 * 125 * 145 / (100 * 100 * 100 * 100)
		p := capCaptureProb(prob, bet, reward, bet*20/100)
		if ev := p*float64(reward) + float64(bet*20/100); ev > TargetRTP*bet+1e-6 {
			t.Fatalf("%s: capped EV %.2f exceeds %.2f", sp.Name, ev, TargetRTP*bet)
		}
	}
}

// Monte Carlo through the real HandleHit path: a cheating client that always reports a hit on the
// highest-value fish, with fever and +20% cannon power, must still lose money over 200k shots.
func TestHandleHitRTPForBestTargetStaysUnderTarget(t *testing.T) {
	m := NewManager("rtp-test-secret", nil, nil)
	defer m.Stop()
	now := m.nowMs()
	r := newTestRoom(7, fishingpb.FishingSeaZone_SEA_PALACE, fishingpb.RotationMode_ROTATION_MODE_NONE, now)

	for _, spIdx := range []uint32{2, 19, 33} {
		const shots, bet = 200_000, 100
		var spent, won int64
		fish := addTestFish(r, spIdx, now-9000, -800, 0, 0, 0, 800, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
		for i := 0; i < shots; i++ {
			if _, alive := r.fishes[fish.info.FishId]; !alive {
				fish = addTestFish(r, spIdx, now-9000, -800, 0, 0, 0, 800, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
			}
			bid := uint64(1_000_000 + i)
			r.bullets[bid] = &bulletRecord{bulletID: bid, seatIndex: 0, playerID: 10001, bet: bet, powerPct: 20, fever: true}
			before := r.seats[0].coins
			m.HandleHit(r, 0, &fishingpb.FishingHitRequest{BulletId: bid, FishId: fish.info.FishId})
			won += r.seats[0].coins - before
			spent += bet
		}
		if rtp := float64(won) / float64(spent); rtp > 1.0 {
			t.Fatalf("species %d: RTP %.3f over %d shots (target %.2f)", spIdx, rtp, shots, TargetRTP)
		} else {
			t.Logf("species %d: RTP %.3f", spIdx, rtp)
		}
	}
}

func TestOffStageHitIsRejected(t *testing.T) {
	m := NewManager("rtp-test-secret", nil, nil)
	defer m.Stop()
	m.Deterministic = true
	now := m.nowMs()
	r := newTestRoom(7, fishingpb.FishingSeaZone_SEA_SHALLOW, fishingpb.RotationMode_ROTATION_MODE_NONE, now)
	fish := addTestFish(r, 10, now+5000, -800, 0, 0, 0, 800, 0, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE) // not spawned yet
	r.bullets[1] = &bulletRecord{bulletID: 1, seatIndex: 0, playerID: 10001, bet: 1}
	before := r.seats[0].coins
	m.HandleHit(r, 0, &fishingpb.FishingHitRequest{BulletId: 1, FishId: fish.info.FishId})
	if r.seats[0].coins != before || r.fishes[fish.info.FishId] == nil {
		t.Fatal("hit on a fish that has not spawned yet must be ignored")
	}
}

func TestWalletDeltaIgnoresTournamentAndTracksCredits(t *testing.T) {
	r := newTestRoom(1, fishingpb.FishingSeaZone_SEA_SHALLOW, fishingpb.RotationMode_ROTATION_MODE_NONE, 0)
	r.seats[0].coins += 500
	if d := r.takeWalletDeltaLocked(0); d != 500 {
		t.Fatalf("delta = %d, want 500", d)
	}
	if d := r.takeWalletDeltaLocked(0); d != 0 {
		t.Fatalf("second delta = %d, want 0", d)
	}
	r.tournament = &tournamentRoomState{}
	r.seats[0].coins += 900
	if d := r.takeWalletDeltaLocked(0); d != 0 {
		t.Fatalf("tournament chips leaked into wallet: %d", d)
	}
}
