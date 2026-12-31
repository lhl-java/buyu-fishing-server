package room

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestConcurrentWorkshopArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.json")
	m := NewManager("", nil, nil)
	defer m.Stop()
	if err := m.OpenShareArchive(path); err != nil {
		t.Fatal(err)
	}
	const count = 48 // exercise at least one shared partition
	replies := make(chan PveWorkshopTemplate, count)
	for i := 1; i <= count; i++ {
		go func(player uint64) {
			tpl, err := m.SaveWorkshopTemplate(player, "creator", PveWorkshopTemplate{
				Title: "多人联机", SeaZone: uint32(player%4 + 1),
			})
			if err != nil {
				t.Error(err)
			}
			replies <- tpl
		}(uint64(i))
	}
	want := make(map[string]PveWorkshopTemplate)
	for i := 0; i < count; i++ {
		tpl := <-replies
		want[tpl.Code] = tpl
	}
	if len(want) != count {
		t.Fatal("duplicate code issued")
	}
	restored := NewManager("", nil, nil)
	defer restored.Stop()
	if err := restored.OpenShareArchive(path); err != nil {
		t.Fatal(err)
	}
	for code, tpl := range want {
		if got, ok := restored.GetWorkshopTemplate(code); !ok || got != tpl {
			t.Fatalf("missing workshop %s", code)
		}
	}
}

func TestShareWriteFailureDoesNotPublishOrPay(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blocked")
	m := NewManager("", nil, nil)
	defer m.Stop()
	if err := m.OpenShareArchive(filepath.Join(dir, "players.json")); err != nil {
		t.Fatal(err)
	}
	// A regular file cannot be used as the snapshot directory, even by an administrator.
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	before := len(m.ListWorkshopTemplates())
	if tpl, err := m.SaveWorkshopTemplate(431, "P", PveWorkshopTemplate{}); err == nil ||
		tpl.Code != "" || len(m.ListWorkshopTemplates()) != before {
		t.Fatal("published an unsaved template")
	}
	join, _, _, err := m.StartBlitzClimaxRoom(context.Background(), 431, "P", 1, 2, "", "localhost", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	r := m.FindRoomForTest(join.RoomId)
	r.mu.Lock()
	r.seats[0].shotsFired = 2
	r.blitz.EndsAtMs = m.nowMs()
	r.mu.Unlock()
	balance := func() int64 { return m.Store().GetOrCreate(431, "", 0).Coins }
	start := balance()
	if result, err := m.SettleBlitzAndIssueDuelCode(join.RoomId, 431); err == nil ||
		result.DuelCode != "" || len(m.seedDuels) != 0 || balance() != start {
		t.Fatal("issued an unsaved duel or paid on failure")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		result, err := m.SettleBlitzAndIssueDuelCode(join.RoomId, 431)
		if err != nil || len(result.DuelCode) != 6 || len(m.seedDuels) != 1 || balance()-start != 1800 {
			t.Fatalf("retry %d: %+v, %v", i, result, err)
		}
	}
}
