package server_test

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"buyu_fishing/internal/codec"
	"buyu_fishing/internal/platform"
	"buyu_fishing/internal/player"
	"buyu_fishing/internal/room"
	"buyu_fishing/internal/server"
	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

func TestSkillCostScalingAndBagLiveSeatSync(t *testing.T) {
	if got := room.SkillCostForBet(fishingpb.FishingSkillType_SKILL_THUNDER, 1); got != 50 {
		t.Fatalf("bet=1 thunder cost = %d, want 50", got)
	}
	if got := room.SkillCostForBet(fishingpb.FishingSkillType_SKILL_THUNDER, 100); got != 5000 {
		t.Fatalf("bet=100 thunder cost = %d, want 5000", got)
	}
	if got := room.SkillCostForBet(fishingpb.FishingSkillType_SKILL_TRACK, 100); got != 10 {
		t.Fatalf("bet=100 track cost = %d, want 10 (utility only)", got)
	}

	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
		Platform:   platform.NewMemoryBridge(20000),
	})
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// Malformed JSON should cleanly fail with code=400 instead of silently running.
	resp, err := http.Post(baseURL+"/api/bag/use", "application/json", strings.NewReader("{bad json"))
	if err != nil {
		t.Fatalf("post bad json: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 JSON error wrapper, got %d", resp.StatusCode)
	}

	// Player enters Palace Sea (MinBet=100) and connects via WebSocket.
	postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 88001, "display_name": "高倍审计"})
	j := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 88001, "display_name": "高倍审计", "sea_zone": 4, "allow_bots": false,
	})
	roomID := uint64(j["room_id"].(float64))
	ws := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(j["battle_ws_port"].(float64))))
	defer ws.conn.Close()

	payload, _ := base64.StdEncoding.DecodeString(j["ticket_payload"].(string))
	sig, _ := base64.StdEncoding.DecodeString(j["ticket_signature"].(string))
	ws.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: roomID, PlayerId: 88001, DisplayName: "高倍审计", TicketPayload: payload, TicketSignature: sig,
	})
	fVerify := ws.readFrame(t)
	var vr fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fVerify.Payload, &vr)
	if !vr.Success || len(vr.Snapshot.Seats) == 0 {
		t.Fatalf("verify failed: %+v", &vr)
	}
	startCoins := vr.Snapshot.Seats[0].Coins

	// Using a coin-pouch over HTTP while seated must immediately update the live table seat!
	bagRes := postJSON(t, baseURL+"/api/bag/use", map[string]any{
		"player_id": 88001, "item_id": "coin-pouch", "count": 1,
	})
	if bagRes["code"].(float64) != 0 {
		t.Fatalf("bag use failed: %+v", bagRes)
	}
	gotSeatCredit := false
	for tries := 0; tries < 6; tries++ {
		fr := ws.readFrame(t)
		if fr.TypeName == "fishing.FishingSeatUpdate" {
			var su fishingpb.FishingSeatUpdate
			_ = proto.Unmarshal(fr.Payload, &su)
			if su.Seat != nil && su.Seat.Coins == startCoins+2500 {
				gotSeatCredit = true
				break
			}
		}
	}
	if !gotSeatCredit {
		t.Fatalf("expected live FishingSeatUpdate with +2500 coins after /api/bag/use")
	}

	// Verify SKILL_GUARD at bet=100 charges >= 1,000 coins (scaled with cannonBet, preventing 25-coin arbitrage).
	coinsBeforeSkill := startCoins + 2500
	ws.sendProto(t, &fishingpb.FishingCastSkillRequest{Skill: fishingpb.FishingSkillType_SKILL_GUARD})
	var skBc fishingpb.FishingSkillBroadcast
	for tries := 0; tries < 6; tries++ {
		fr := ws.readFrame(t)
		if fr.TypeName == "fishing.FishingSkillBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &skBc)
			break
		}
	}
	spent := coinsBeforeSkill - skBc.RemainingCoins
	if spent < 1000 {
		t.Fatalf("expected bet=100 SKILL_GUARD scaled cost >= 1000 coins, got spent=%d", spent)
	}
}

func TestConcurrentWebSocketRoomsAndDebouncedStoreSoak(t *testing.T) {
	savePath := filepath.Join(t.TempDir(), "soak_players.json")
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
		SavePath:   savePath,
		Platform:   platform.NewMemoryBridge(20000),
	})
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	baseURL := "http://" + sv.HTTPAddr()

	const workers = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		pid := uint64(91001 + i)
		wg.Add(1)
		go func(idx int, playerID uint64) {
			defer wg.Done()
			loginPayload, _ := json.Marshal(map[string]any{"player_id": playerID, "display_name": fmt.Sprintf("压测%d", idx)})
			lr, err := http.Post(baseURL+"/api/player/login", "application/json", bytes.NewReader(loginPayload))
			if err != nil {
				errs <- fmt.Errorf("login %d: %w", playerID, err)
				return
			}
			lr.Body.Close()

			joinPayload, _ := json.Marshal(map[string]any{
				"player_id": playerID, "display_name": fmt.Sprintf("压测%d", idx), "sea_zone": 1 + (idx % 2), "allow_bots": false,
			})
			jr, err := http.Post(baseURL+"/api/fishing/join-sea", "application/json", bytes.NewReader(joinPayload))
			if err != nil {
				errs <- fmt.Errorf("join-sea %d: %w", playerID, err)
				return
			}
			var j map[string]any
			err = json.NewDecoder(jr.Body).Decode(&j)
			jr.Body.Close()
			if err != nil || j["room_id"] == nil {
				errs <- fmt.Errorf("decode join-sea %d: %v", playerID, err)
				return
			}

			roomID := uint64(j["room_id"].(float64))
			wsAddr := fmt.Sprintf("127.0.0.1:%d", uint32(j["battle_ws_port"].(float64)))
			conn, err := net.DialTimeout("tcp", wsAddr, 3*time.Second)
			if err != nil {
				errs <- fmt.Errorf("dial ws %d: %w", playerID, err)
				return
			}
			defer conn.Close()
			_, _ = conn.Write([]byte(fmt.Sprintf(
				"GET /ws HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n",
				wsAddr,
			)))
			br := bufio.NewReader(conn)
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					errs <- fmt.Errorf("ws upgrade %d: %w", playerID, err)
					return
				}
				if line == "\r\n" {
					break
				}
			}

			sendMasked := func(msg proto.Message) error {
				raw, err := codec.EncodeMessage(msg)
				if err != nil {
					return err
				}
				mask := [4]byte{0x12, 0x34, 0x56, 0x78}
				var hdr []byte
				hdr = append(hdr, 0x82)
				if len(raw) < 126 {
					hdr = append(hdr, 0x80|byte(len(raw)))
				} else {
					hdr = append(hdr, 0x80|126, byte(len(raw)>>8), byte(len(raw)))
				}
				hdr = append(hdr, mask[:]...)
				masked := make([]byte, len(raw))
				for k := range raw {
					masked[k] = raw[k] ^ mask[k%4]
				}
				_, err = conn.Write(append(hdr, masked...))
				return err
			}

			payload, _ := base64.StdEncoding.DecodeString(j["ticket_payload"].(string))
			sig, _ := base64.StdEncoding.DecodeString(j["ticket_signature"].(string))
			if err := sendMasked(&fishingpb.FishingTokenVerifyRequest{
				RoomId: roomID, PlayerId: playerID, DisplayName: fmt.Sprintf("压测%d", idx),
				TicketPayload: payload, TicketSignature: sig,
			}); err != nil {
				errs <- err
				return
			}
			// Read verify frame header + payload without t.Fatalf
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			var hdr [2]byte
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				errs <- fmt.Errorf("verify hdr %d: %w", playerID, err)
				return
			}
			fl := int(hdr[1] & 0x7F)
			if fl == 126 {
				var ext [2]byte
				if _, err := io.ReadFull(br, ext[:]); err != nil {
					errs <- err
					return
				}
				fl = int(ext[0])<<8 | int(ext[1])
			}
			buf := make([]byte, fl)
			if _, err := io.ReadFull(br, buf); err != nil {
				errs <- err
				return
			}

			if err := sendMasked(&fishingpb.FishingHeartbeatRequest{Seq: uint32(idx + 1), ClientMs: uint64(time.Now().UnixMilli())}); err != nil {
				errs <- err
				return
			}
			for seq := uint32(1); seq <= 5; seq++ {
				if err := sendMasked(&fishingpb.FishingFireRequest{ClientShotSeq: seq, AimAngleDeg: 90}); err != nil {
					errs <- err
					return
				}
				sv.Store().RecordShot(playerID)
				sv.Store().RecordCapture(playerID, uint32(1+(seq%4)), "01-qingqi", 50, false, 0, 0)
				time.Sleep(85 * time.Millisecond)
			}
		}(i, pid)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent worker error: %v", err)
		}
	}

	// Shut down cleanly -> debounced dirty records must be flushed safely to disk.
	sv.Close()
	reloaded := player.NewStore(savePath)
	defer reloaded.Close()
	for i := 0; i < workers; i++ {
		pid := uint64(91001 + i)
		prof := reloaded.GetOrCreate(pid, "", 0)
		if prof.TotalShots == 0 || prof.TotalCaught == 0 {
			t.Fatalf("expected debounced RecordShot/RecordCapture persisted for %d after Close, got shots=%d caught=%d",
				pid, prof.TotalShots, prof.TotalCaught)
		}
	}
}

func TestBalanceSpeciesRTPAudit(t *testing.T) {
	for seaZone, cfg := range room.SeaConfigs {
		var sumBaseRTP float64
		var count int
		for _, sp := range room.FishCatalog {
			if sp.IsBoss || sp.Index < cfg.MinSpecies || sp.Index > cfg.MaxSpecies {
				continue
			}
			baseRTP := float64(sp.Multiplier) * sp.BaseRate
			if baseRTP <= 0 || baseRTP > 1.35 {
				t.Fatalf("species %d (%s) out-of-range baseRTP=%.3f", sp.Index, sp.Name, baseRTP)
			}
			sumBaseRTP += baseRTP
			count++
		}
		if count == 0 {
			t.Fatalf("sea zone %v has no species", seaZone)
		}
		t.Logf("Sea %s (%s): species=%d avgBaseRTP=%.3f", cfg.Name, seaZone.String(), count, sumBaseRTP/float64(count))
	}
}
