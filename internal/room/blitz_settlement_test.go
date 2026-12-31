package room

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	fishingpb "buyu_fishing/pb"
)

func TestBlitzSettlementClockWalletAndRetries(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fired     bool
		completed bool
		want      int64
	}{
		{"early exit", true, false, 0},
		{"idle", false, true, 0},
		{"played", true, true, 1800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const pid = 4012
			m := NewManager("", nil, nil)
			defer m.Stop()
			join, _, _, err := m.StartBlitzClimaxRoom(context.Background(), pid, "P", 1, 2, "", "localhost", 1, 2)
			if err != nil {
				t.Fatal(err)
			}
			r := m.FindRoomForTest(join.RoomId)
			before := m.Store().GetOrCreate(pid, "", 0).Coins
			r.mu.Lock()
			if tc.fired {
				r.seats[0].shotsFired = 3
			}
			if tc.completed {
				r.blitz.EndsAtMs = m.nowMs()
			}
			r.seats[0].coins += 5000
			delta := r.takeWalletDeltaLocked(0)
			r.mu.Unlock()
			if delta != 0 {
				t.Fatalf("mode chips leaked to wallet: %d", delta)
			}
			const retries = 12
			replies := make(chan BlitzSettleResult, retries)
			for i := 0; i < retries; i++ {
				go func() {
					result, err := m.SettleBlitzAndIssueDuelCode(join.RoomId, pid)
					if err != nil {
						t.Error(err)
					}
					replies <- result
				}()
			}
			first := <-replies
			for i := 1; i < retries; i++ {
				if got := <-replies; got != first {
					t.Error("retry changed settled result")
				}
			}
			if len(first.DuelCode) != 6 || first.LeisureReward != tc.want {
				t.Fatalf("unexpected result: %+v", first)
			}
			if paid := m.Store().GetOrCreate(pid, "", 0).Coins - before; paid != tc.want {
				t.Fatalf("paid %d once, expected %d", paid, tc.want)
			}
			if fail, _ := m.HandleFire(r, 0, &fishingpb.FishingFireRequest{}); fail == nil {
				t.Error("accepted fire after settlement")
			}
		})
	}
}

func TestDuelReplayPreservesFullWaveSchedule(t *testing.T) {
	m := NewManager("", nil, nil)
	defer m.Stop()
	start := func(pid uint64, code string) *Room {
		join, _, _, err := m.StartBlitzClimaxRoom(context.Background(), pid, "P", 1, 2, code, "localhost", 1, 2)
		if err != nil {
			t.Fatal(err)
		}
		return m.FindRoomForTest(join.RoomId)
	}
	// Advance a virtual match clock. The second player consumes a different
	// amount of combat randomness, clears fish and misses some server ticks.
	run := func(r *Room, varied bool) []*fishingpb.FishSpawnBatch {
		r.mu.Lock()
		defer r.mu.Unlock()
		origin := r.blitz.StartedAtMs
		initial := &fishingpb.FishSpawnBatch{}
		for id := uint64(1); id <= r.nextFishID; id++ {
			initial.Fishes = append(initial.Fishes, r.fishes[id].info)
		}
		out := []*fishingpb.FishSpawnBatch{initial}
		for elapsed := uint64(2500); elapsed < BlitzDurationMs; elapsed += 2500 {
			if varied {
				for i := uint64(0); i < elapsed/1000; i++ {
					r.rng.Int63()
				}
				clear(r.fishes)
				if elapsed%15000 == 0 || elapsed == 12500 {
					continue
				}
			}
			waves, _ := r.advanceBlitzWavesLocked(origin + elapsed)
			out = append(out, waves...)
			if duplicate, _ := r.advanceBlitzWavesLocked(origin + elapsed); len(duplicate) > 0 {
				t.Fatal("wave emitted twice")
			}
		}
		if extra, _ := r.advanceBlitzWavesLocked(origin + BlitzDurationMs); len(extra) > 0 {
			t.Fatal("wave emitted after deadline")
		}
		for i, wave := range out {
			cloned := proto.Clone(wave).(*fishingpb.FishSpawnBatch)
			cloned.RoomId, cloned.ServerTimeMs = 0, 0
			for _, fish := range cloned.Fishes {
				fish.SpawnTimeMs -= origin
			}
			out[i] = cloned
		}
		return out
	}
	first := start(4500, "")
	expect := run(first, false)
	result, err := m.SettleBlitzAndIssueDuelCode(first.id, 4500)
	if err != nil {
		t.Fatal(err)
	}
	actual := run(start(4501, result.DuelCode), true)
	if len(expect) != 18 || len(actual) != len(expect) {
		t.Fatalf("wave counts %d and %d", len(expect), len(actual))
	}
	for i, wave := range actual {
		if !proto.Equal(wave, expect[i]) {
			t.Fatalf("different schedule for wave %d", i)
		}
	}
}
