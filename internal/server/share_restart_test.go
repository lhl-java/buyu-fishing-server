package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buyu_fishing/internal/room"
)

func TestShareCodesSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Dev: true, SavePath: filepath.Join(dir, "players.json"),
		HTTPAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0", WSAddr: "127.0.0.1:0"}
	start := func() *Server {
		s := New(cfg)
		if err := s.Start(); err != nil {
			s.Close()
			t.Fatal(err)
		}
		return s
	}
	ctx := context.Background()
	first := start()
	tpl, err := first.Manager().SaveWorkshopTemplate(431, "船长", room.PveWorkshopTemplate{
		Title: "回港再战", SeaZone: 3, TidePaceMult: 5, FunMutator: "mirror_frenzy",
	})
	if err != nil {
		t.Fatal(err)
	}
	match, _, oldRoom, err := first.Manager().StartBlitzClimaxRoom(ctx, 431, "船长", 1, 4, "", "localhost", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	score, err := first.Manager().SettleBlitzAndIssueDuelCode(match.RoomId, 431)
	first.Close()
	if err != nil {
		t.Fatal(err)
	}
	second := start()
	defer second.Close()
	if _, _, _, err := second.Manager().JoinBySixCharCode(ctx, 432, "队友", 1, oldRoom, "localhost", 1, 2); err == nil {
		t.Fatal("a live room code must not survive its room")
	}
	if restored, ok := second.Manager().GetWorkshopTemplate(strings.ToLower(tpl.Code)); !ok || restored != tpl {
		t.Fatalf("lost workshop template %s: %+v", tpl.Code, restored)
	}
	joined, kind, _, err := second.Manager().JoinBySixCharCode(ctx, 432, "队友", 1, tpl.Code, "localhost", 1, 2)
	if err != nil || kind != "workshop" || uint32(joined.SeaZone) != tpl.SeaZone {
		t.Fatalf("workshop join failed: %v", err)
	}
	replay, duel, _, err := second.Manager().StartBlitzClimaxRoom(ctx, 433, "挑战者", 1, 1,
		strings.ToLower(score.DuelCode), "localhost", 1, 2)
	if err != nil || replay.SeaZone != match.SeaZone || duel.Seed != score.Seed ||
		duel.TargetScore != score.FinalScore || duel.ChallengerName != "船长" || duel.ChallengerID != 431 {
		t.Fatalf("lost seed, challenger or score: %+v, %v", duel, err)
	}
}

func TestCorruptShareArchiveStopsStartup(t *testing.T) {
	cfg := Config{Dev: true, SavePath: filepath.Join(t.TempDir(), "players.json")}
	first := New(cfg)
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	_, err := first.Manager().SaveWorkshopTemplate(432, "作者", room.PveWorkshopTemplate{})
	first.Close()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(cfg.SavePath + ".shares-*.wal.json")
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one share snapshot, got %v: %v", files, err)
	}
	if err := os.WriteFile(files[0], []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	second := New(cfg)
	defer second.Close()
	if err := second.Start(); err == nil || second.httpLn != nil {
		t.Fatal("corrupt archive silently replaced or port already opened")
	}
}
