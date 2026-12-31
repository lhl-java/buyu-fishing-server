package room

import (
	fishingpb "buyu_fishing/pb"
	"context"
	"math"
	"testing"
	"time"
)

func TestWorkshopRulesAndWalletIsolation(t *testing.T) {
	m := NewManager("", nil, nil)
	defer m.Stop()
	for i, variant := range []string{"double_vortex", "mirror_frenzy", "giant_golden_koi"} {
		t.Run(variant, func(t *testing.T) {
			pid := uint64(79100 + i)
			before := m.Store().GetOrCreate(pid, "creator", 1).Coins
			tpl, err := m.SaveWorkshopTemplate(pid, "creator", PveWorkshopTemplate{
				Title: "custom", SeaZone: 2, TidePaceMult: 4, BossRageMult: 9, SuperWeaponMult: 2, FunMutator: variant,
			})
			if err != nil {
				t.Fatal(err)
			}
			join, _, _, err := m.JoinWorkshopTemplateRoom(context.Background(), pid, "creator", 1, tpl.Code, true, "localhost", 1, 2)
			if err != nil {
				t.Fatal(err)
			}
			r := m.FindRoomForTest(join.RoomId)
			func() {
				r.mu.Lock()
				defer r.mu.Unlock()
				if r.seats[0].coins != BlitzStartAmmoCoins || r.tideDuration(16000) != 10000 ||
					math.Abs(r.weaponRange(LaserCorridorHalfWidth)-1.8*LaserCorridorHalfWidth) > .001 {
					t.Fatal("sliders not applied")
				}
				now := uint64(time.Now().UnixMilli())
				wave := r.spawnWaveLocked(now, 4, false)
				a, b := wave.Fishes[0], wave.Fishes[1]
				if a.DurationMs > 13750 {
					t.Fatal("unexpected travel duration")
				}
				switch variant {
				case "double_vortex":
					if a.SpecialTag != FishSpecialVortexCrab || b.SpecialTag != FishSpecialVortexCrab {
						t.Fatal("expected two vortex crabs")
					}
				case "mirror_frenzy":
					if a.StartX != -b.StartX || a.CtrlY != -b.CtrlY || a.EndY != -b.EndY || a.DurationMs != b.DurationMs {
						t.Fatal("paths not mirrored")
					}
				case "giant_golden_koi":
					last := wave.Fishes[3]
					if last.SpecialTag != fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY || last.SpeciesIndex != r.seaCfg.MaxSpecies {
						t.Fatal("golden fish missing")
					}
				}
				boss := r.fishes[r.spawnWaveLocked(now, 1, true).Fishes[0].FishId]
				r.executeBossAttackLocked(boss, now)
				if cooldown := boss.nextAttackMs - now; cooldown < 5000 || cooldown >= BossAttackIntervalMs {
					t.Fatalf("rage interval %d", cooldown)
				}
				r.seats[0].coins += 900000
				if r.takeWalletDeltaLocked(0) != 0 {
					t.Fatal("workshop wallet synced")
				}
			}()
			m.Detach(r, 0, nil, true)
			if after := m.Store().GetOrCreate(pid, "creator", 1).Coins; after != before {
				t.Fatalf("practice balance %d -> %d", before, after)
			}
		})
	}
	plain := &Room{}
	if plain.usesPracticeChips() || plain.tideDuration(16000) != 16000 || plain.weaponRange(100) != 100 {
		t.Fatal("standard room changed")
	}
}
