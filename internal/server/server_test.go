package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"buyu_fishing/internal/codec"
	"buyu_fishing/internal/platform"
	"buyu_fishing/internal/player"
	"buyu_fishing/internal/server"
	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

func postJSON(t *testing.T, url string, payload any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(payload)
	resp, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("POST %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return out
}

type joinRespJSON struct {
	Code            int    `json:"code"`
	RoomID          uint64 `json:"room_id"`
	SeatIndex       uint32 `json:"seat_index"`
	BattleTCPPort   uint32 `json:"battle_tcp_port"`
	BattleWSPort    uint32 `json:"battle_ws_port"`
	TicketPayload   string `json:"ticket_payload"`
	TicketSignature string `json:"ticket_signature"`
}

func joinSeaHTTP(t *testing.T, baseURL string, playerID uint64, name string, seaZone uint32, preferredRoom uint64) joinRespJSON {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"player_id":         playerID,
		"display_name":      name,
		"portrait_index":    1,
		"sea_zone":          seaZone,
		"preferred_room_id": preferredRoom,
	})
	resp, err := http.Post(baseURL+"/api/fishing/join-sea", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("join-sea http error: %v", err)
	}
	defer resp.Body.Close()
	var out joinRespJSON
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Code != 0 {
		t.Fatalf("join-sea failed: %v %+v", err, out)
	}
	return out
}

type testWSClient struct {
	conn net.Conn
	br   *bufio.Reader
}

func dialWS(t *testing.T, addr string) *testWSClient {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial ws %s: %v", addr, err)
	}
	req := fmt.Sprintf("GET /ws HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n", addr)
	_, _ = conn.Write([]byte(req))
	br := bufio.NewReader(conn)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("ws handshake read: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	return &testWSClient{conn: conn, br: br}
}

func (c *testWSClient) sendProto(t *testing.T, msg proto.Message) {
	t.Helper()
	payload, _ := codec.EncodeMessage(msg)
	mask := [4]byte{0x12, 0x34, 0x56, 0x78}
	var hdr []byte
	hdr = append(hdr, 0x82)
	n := len(payload)
	if n < 126 {
		hdr = append(hdr, 0x80|byte(n))
	} else {
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	}
	hdr = append(hdr, mask[:]...)
	masked := make([]byte, n)
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	_, _ = c.conn.Write(append(hdr, masked...))
}

func (c *testWSClient) readFrame(t *testing.T) codec.Frame {
	t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var hdr [2]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		t.Fatalf("ws read hdr: %v", err)
	}
	length := int(hdr[1] & 0x7F)
	if length == 126 {
		var ext [2]byte
		_, _ = io.ReadFull(c.br, ext[:])
		length = int(binary.BigEndian.Uint16(ext[:]))
	}
	raw := make([]byte, length)
	_, _ = io.ReadFull(c.br, raw)
	frame, _, err := codec.DecodeFrameBytes(raw)
	if err != nil {
		t.Fatalf("decode muduo in ws: %v", err)
	}
	return frame
}

func TestFullMultiplayerGameplayAndMetaSystems(t *testing.T) {
	ledger := platform.NewMemoryBridge(20000)
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
		Platform:   ledger,
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Meta-game login, cannon unlock/upgrade, bag use, shop buy, sign-in, mail, friends, ranking
	loginRes := postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 10001, "display_name": "青云道长", "portrait_index": 0})
	if loginRes["code"].(float64) != 0 {
		t.Fatalf("login failed: %+v", loginRes)
	}
	if r := postJSON(t, baseURL+"/api/cannon/unlock", map[string]any{"player_id": 10001, "cannon_id": 2}); r["code"].(float64) != 0 {
		t.Fatalf("cannon unlock failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/cannon/upgrade", map[string]any{"player_id": 10001, "cannon_id": 2}); r["code"].(float64) != 0 {
		t.Fatalf("cannon upgrade failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/bag/use", map[string]any{"player_id": 10001, "item_id": "coin-pouch", "count": 1}); r["code"].(float64) != 0 {
		t.Fatalf("bag use failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/bag/use", map[string]any{"player_id": 10001, "item_id": "key", "count": 1}); r["code"].(float64) != 0 {
		t.Fatalf("bag key vault use failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/shop/buy", map[string]any{"player_id": 10001, "shop_id": "shop_ice", "count": 1}); r["code"].(float64) != 0 {
		t.Fatalf("shop buy failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/signin/claim", map[string]any{"player_id": 10001, "day": 1}); r["code"].(float64) != 0 {
		t.Fatalf("signin claim failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/mail/claim", map[string]any{"player_id": 10001, "mail_id": 0}); r["code"].(float64) != 0 {
		t.Fatalf("mail claim failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/friends/add", map[string]any{"player_id": 10001, "friend_id": 10002}); r["code"].(float64) != 0 {
		t.Fatalf("friend add failed: %+v", r)
	}
	if r := postJSON(t, baseURL+"/api/player/profile", map[string]any{"player_id": 10001, "display_name": "齐天渔圣", "portrait_index": 8}); r["code"].(float64) != 0 {
		t.Fatalf("classical hero profile update failed: %+v", r)
	} else if prof := r["profile"].(map[string]any); uint32(prof["portrait_index"].(float64)) != 8 {
		t.Fatalf("expected classical hero portrait_index 8 (Sun Wukong), got %v", prof["portrait_index"])
	}
	// Verify second-batch hero (index 14 = Ne Zha) also persists cleanly on P2
	if r := postJSON(t, baseURL+"/api/player/profile", map[string]any{"player_id": 10002, "display_name": "风火哪吒", "portrait_index": 14}); r["code"].(float64) != 0 {
		t.Fatalf("P2 profile update failed: %+v", r)
	} else if prof := r["profile"].(map[string]any); uint32(prof["portrait_index"].(float64)) != 14 {
		t.Fatalf("expected second-batch hero portrait_index 14 (Ne Zha), got %v", prof["portrait_index"])
	}

	// 2. Two players join same table (P1 TCP, P2 WebSocket) -> verify Emote, Co-op Boss Raid split, Settlement!
	j1 := joinSeaHTTP(t, baseURL, 10001, "青云道长", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), 0)
	j2 := joinSeaHTTP(t, baseURL, 10002, "微信渔仙", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), j1.RoomID)

	tcpConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", j1.BattleTCPPort), 3*time.Second)
	if err != nil {
		t.Fatalf("tcp dial: %v", err)
	}
	defer tcpConn.Close()

	p1Payload, _ := base64.StdEncoding.DecodeString(j1.TicketPayload)
	p1Sig, _ := base64.StdEncoding.DecodeString(j1.TicketSignature)
	rawV1, _ := codec.EncodeMessage(&fishingpb.FishingTokenVerifyRequest{
		RoomId: j1.RoomID, PlayerId: 10001, DisplayName: "青云道长",
		TicketPayload: p1Payload, TicketSignature: p1Sig,
	})
	_, _ = tcpConn.Write(rawV1)
	f1, _ := codec.ReadStreamFrame(tcpConn)
	var v1 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(f1.Payload, &v1)
	if !v1.Success || v1.Snapshot.ActiveBounty == nil {
		t.Fatalf("expected active room bounty in snapshot, got %+v", &v1)
	}

	ws := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j2.BattleWSPort))
	defer ws.conn.Close()
	p2Payload, _ := base64.StdEncoding.DecodeString(j2.TicketPayload)
	p2Sig, _ := base64.StdEncoding.DecodeString(j2.TicketSignature)
	ws.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j2.RoomID, PlayerId: 10002, DisplayName: "微信渔仙",
		TicketPayload: p2Payload, TicketSignature: p2Sig,
	})
	fV2 := ws.readFrame(t)                // VerifyResp (contains active 齐天闹海 bond!)
	var v2 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fV2.Payload, &v2)
	if !v2.Success || v2.Snapshot.ActiveBond == nil || v2.Snapshot.ActiveBond.BondType != fishingpb.FactionBondType_FACTION_BOND_JOURNEY_WEST || v2.Snapshot.ActiveBond.MemberCount != 2 {
		t.Fatalf("expected Journey-to-the-West faction bond (Sun Wukong + Ne Zha) in P2 snapshot, got %+v", v2.Snapshot.GetActiveBond())
	}
	_, _ = codec.ReadStreamFrame(tcpConn) // SeatUpdate for P2
	fBond, _ := codec.ReadStreamFrame(tcpConn) // FishingFactionBondUpdate for P1
	if fBond.TypeName != "fishing.FishingFactionBondUpdate" {
		t.Fatalf("expected FishingFactionBondUpdate on P1 TCP, got %s", fBond.TypeName)
	}
	var bondUpd fishingpb.FishingFactionBondUpdate
	_ = proto.Unmarshal(fBond.Payload, &bondUpd)
	if !bondUpd.NewlyActivated || bondUpd.Bond.Title != "齐天闹海" {
		t.Fatalf("unexpected faction bond broadcast: %+v", &bondUpd)
	}

	// 3. P2 sends quick tactical emote over WS -> P1 receives FishingEmoteBroadcast on TCP
	ws.sendProto(t, &fishingpb.FishingEmoteRequest{EmoteId: "focus-boss"})
	em1, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	if em1.TypeName != "fishing.FishingEmoteBroadcast" {
		t.Fatalf("expected EmoteBroadcast on TCP, got %s", em1.TypeName)
	}

	// 4. Spawn Boss -> P1 & P2 both damage Boss -> P2 lands killing blow -> verify Co-op BossSettle split + Raid Mail!
	boss := sv.Manager().SpawnBossNow(j1.RoomID)
	if boss == nil || !boss.IsBoss {
		t.Fatalf("failed to spawn Boss")
	}
	_, _ = codec.ReadStreamFrame(tcpConn) // FishSpawnBatch (boss)
	_ = ws.readFrame(t)                   // FishSpawnBatch (boss)

	// Switch P1 & P2 to max bet (20) so they chip and kill Boss cleanly
	rawSw, _ := codec.EncodeMessage(&fishingpb.FishingSwitchCannonRequest{CannonId: 2, CannonBet: 20})
	_, _ = tcpConn.Write(rawSw)
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	// P1 fires & hits Boss (deals partial damage, Boss still alive)
	rawFire1, _ := codec.EncodeMessage(&fishingpb.FishingFireRequest{ClientShotSeq: 1, AimAngleDeg: 90, TargetFishId: boss.FishId})
	_, _ = tcpConn.Write(rawFire1)
	fFire1, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var fb1 fishingpb.FishingFireBroadcast
	_ = proto.Unmarshal(fFire1.Payload, &fb1)

	rawHit1, _ := codec.EncodeMessage(&fishingpb.FishingHitRequest{BulletId: fb1.BulletId, FishId: boss.FishId})
	_, _ = tcpConn.Write(rawHit1)
	fCap1, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var cap1 fishingpb.FishingCaptureBroadcast
	_ = proto.Unmarshal(fCap1.Payload, &cap1)
	if cap1.Captured || cap1.FishCurHp >= cap1.FishMaxHp {
		t.Fatalf("expected partial Boss damage from P1, got cur=%d max=%d", cap1.FishCurHp, cap1.FishMaxHp)
	}

	// 4b. P2 also hits the same Boss -> verify Co-op Focus Combo (coop_focus_count == 2)!
	ws.sendProto(t, &fishingpb.FishingFireRequest{ClientShotSeq: 1, AimAngleDeg: 90, TargetFishId: boss.FishId})
	_, _ = codec.ReadStreamFrame(tcpConn)
	fFire2 := ws.readFrame(t)
	var fb2 fishingpb.FishingFireBroadcast
	_ = proto.Unmarshal(fFire2.Payload, &fb2)

	ws.sendProto(t, &fishingpb.FishingHitRequest{BulletId: fb2.BulletId, FishId: boss.FishId})
	_, _ = codec.ReadStreamFrame(tcpConn)
	fCap2 := ws.readFrame(t)
	var cap2 fishingpb.FishingCaptureBroadcast
	_ = proto.Unmarshal(fCap2.Payload, &cap2)
	if cap2.CoopFocusCount != 2 {
		t.Fatalf("expected CoopFocusCount=2 when P1 & P2 focus Boss, got %d", cap2.CoopFocusCount)
	}

	// 4c. P1 casts SKILL_ICE -> consumes free bag talisman (used_bag_item=true)
	rawIce, _ := codec.EncodeMessage(&fishingpb.FishingCastSkillRequest{Skill: fishingpb.FishingSkillType_SKILL_ICE})
	_, _ = tcpConn.Write(rawIce)
	fIce, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var iceBc fishingpb.FishingSkillBroadcast
	_ = proto.Unmarshal(fIce.Payload, &iceBc)
	if !iceBc.UsedBagItem {
		t.Fatalf("expected SKILL_ICE to consume free bag talisman, got UsedBagItem=false")
	}

	// 4d. P1 casts SKILL_GUARD, then Boss unleashes tidal attack -> P1 counters with bonus coins & energy!
	rawGuard, _ := codec.EncodeMessage(&fishingpb.FishingCastSkillRequest{Skill: fishingpb.FishingSkillType_SKILL_GUARD})
	_, _ = tcpConn.Write(rawGuard)
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	atk := sv.Manager().TriggerBossAttackNow(j1.RoomID)
	if atk == nil || len(atk.Outcomes) != 2 {
		t.Fatalf("expected Boss attack outcomes for 2 seats, got %+v", atk)
	}
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var p1Guarded, p2Unprotected bool
	for _, oc := range atk.Outcomes {
		if oc.PlayerId == 10001 && oc.Guarded && oc.CounterCoins > 0 && oc.NewSpiritEnergy >= 35 {
			p1Guarded = true
		}
		if oc.PlayerId == 10002 && !oc.Guarded && oc.CounterCoins == 0 {
			p2Unprotected = true
		}
	}
	if !p1Guarded || !p2Unprotected {
		t.Fatalf("unexpected Boss attack guard outcomes: %+v", atk.Outcomes)
	}

	// 4e. Spawn Special Chain Lightning fish -> P1 captures it & chains onto nearby fish!
	chainFish := sv.Manager().SpawnSpecialFishNow(j1.RoomID, fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING)
	if chainFish == nil || chainFish.SpecialTag != fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING {
		t.Fatalf("failed to spawn Chain Lightning fish")
	}
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	time.Sleep(90 * time.Millisecond) // respect MinFireIntervalMs
	rawFireChain, _ := codec.EncodeMessage(&fishingpb.FishingFireRequest{ClientShotSeq: 2, AimAngleDeg: 90, TargetFishId: chainFish.FishId})
	_, _ = tcpConn.Write(rawFireChain)
	fFireChain, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var fbChain fishingpb.FishingFireBroadcast
	_ = proto.Unmarshal(fFireChain.Payload, &fbChain)

	rawHitChain, _ := codec.EncodeMessage(&fishingpb.FishingHitRequest{BulletId: fbChain.BulletId, FishId: chainFish.FishId})
	_, _ = tcpConn.Write(rawHitChain)
	fCapChain, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var capChain fishingpb.FishingCaptureBroadcast
	_ = proto.Unmarshal(fCapChain.Payload, &capChain)
	if !capChain.Captured || capChain.TriggeredSpecial != fishingpb.FishSpecialTag_FISH_SPECIAL_CHAIN_LIGHTNING || len(capChain.ChainFishIds) == 0 {
		t.Fatalf("expected Chain Lightning capture sweeping secondary fish, got special=%v chains=%v", capChain.TriggeredSpecial, capChain.ChainFishIds)
	}

	// 4f. P1 (equipped Sun Wukong, portrait_index=8) captures Golden Lucky fish -> verify +5 shards passive!
	goldFish := sv.Manager().SpawnSpecialFishNow(j1.RoomID, fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY)
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	time.Sleep(90 * time.Millisecond)
	rawFireGold, _ := codec.EncodeMessage(&fishingpb.FishingFireRequest{ClientShotSeq: 3, AimAngleDeg: 90, TargetFishId: goldFish.FishId})
	_, _ = tcpConn.Write(rawFireGold)
	var fbGold fishingpb.FishingFireBroadcast
	for {
		fr, _ := codec.ReadStreamFrame(tcpConn)
		_ = ws.readFrame(t)
		if fr.TypeName == "fishing.FishingFireBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &fbGold)
			break
		}
	}

	rawHitGold, _ := codec.EncodeMessage(&fishingpb.FishingHitRequest{BulletId: fbGold.BulletId, FishId: goldFish.FishId})
	_, _ = tcpConn.Write(rawHitGold)
	var capGold fishingpb.FishingCaptureBroadcast
	for {
		fr, _ := codec.ReadStreamFrame(tcpConn)
		_ = ws.readFrame(t)
		if fr.TypeName == "fishing.FishingCaptureBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &capGold)
			break
		}
	}
	if !capGold.Captured || capGold.TriggeredSpecial != fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY || capGold.DropShards < 5 {
		t.Fatalf("expected Sun Wukong Golden Lucky passive (>=5 shards), got special=%v shards=%d", capGold.TriggeredSpecial, capGold.DropShards)
	}

	// 4g. Multiplayer-v3: 60s Table Fishing King Race -> start race, capture sword-crate fish, fire & burst Guanhai Xianjian, settle race!
	raceStart := sv.Manager().StartRaceNow(j1.RoomID)
	if raceStart == nil || !raceStart.Race.Active {
		t.Fatalf("failed to start 60s fishing race")
	}
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	// Spawn Sword-Bearer fish -> P1 captures it -> unlocks Guanhai Xianjian + adds Race score!
	swordFish := sv.Manager().SpawnSpecialFishNow(j1.RoomID, fishingpb.FishSpecialTag_FISH_SPECIAL_SWORD_CRATE)
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	rawFireSw, _ := codec.EncodeMessage(&fishingpb.FishingFireRequest{ClientShotSeq: 4, AimAngleDeg: 90, TargetFishId: swordFish.FishId})
	_, _ = tcpConn.Write(rawFireSw)
	var fbSw fishingpb.FishingFireBroadcast
	for {
		fr, _ := codec.ReadStreamFrame(tcpConn)
		_ = ws.readFrame(t)
		if fr.TypeName == "fishing.FishingFireBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &fbSw)
			break
		}
	}

	rawHitSw, _ := codec.EncodeMessage(&fishingpb.FishingHitRequest{BulletId: fbSw.BulletId, FishId: swordFish.FishId})
	_, _ = tcpConn.Write(rawHitSw)
	// P1 capture triggers: CaptureBroadcast (+ optional BountyNotify) + SwordReadyNotify + RaceUpdate
	readBothNonBounty := func() codec.Frame {
		for {
			fr, _ := codec.ReadStreamFrame(tcpConn)
			_ = ws.readFrame(t)
			if fr.TypeName != "fishing.FishingBountyNotify" {
				return fr
			}
		}
	}
	fCapSw := readBothNonBounty()
	fSwReady := readBothNonBounty()
	fRaceUpd := readBothNonBounty()
	var capSw fishingpb.FishingCaptureBroadcast
	_ = proto.Unmarshal(fCapSw.Payload, &capSw)
	if !capSw.Captured || capSw.TriggeredSpecial != fishingpb.FishSpecialTag_FISH_SPECIAL_SWORD_CRATE {
		t.Fatalf("expected FISH_SPECIAL_SWORD_CRATE capture, got %+v", &capSw)
	}
	if fSwReady.TypeName != "fishing.FishingSwordReadyNotify" {
		t.Fatalf("expected FishingSwordReadyNotify, got %s", fSwReady.TypeName)
	}
	if fRaceUpd.TypeName != "fishing.FishingRaceBroadcast" {
		t.Fatalf("expected FishingRaceBroadcast after capture, got %s", fRaceUpd.TypeName)
	}
	var raceUpd fishingpb.FishingRaceBroadcast
	_ = proto.Unmarshal(fRaceUpd.Payload, &raceUpd)
	if raceUpd.Race.LeaderSeatIndex != 0 || raceUpd.Race.Scores[0] == 0 {
		t.Fatalf("expected P1 leading race with >0 points, got %+v", raceUpd.Race)
	}

	// P1 fires free Guanhai Xianjian super weapon -> receives FishingFireSwordBroadcast -> sends terminal burst -> sweeps fish & updates race!
	rawSwordFire, _ := codec.EncodeMessage(&fishingpb.FishingFireSwordRequest{AimAngleDeg: 65})
	_, _ = tcpConn.Write(rawSwordFire)
	fSwFire, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	if fSwFire.TypeName != "fishing.FishingFireSwordBroadcast" {
		t.Fatalf("expected FishingFireSwordBroadcast, got %s", fSwFire.TypeName)
	}
	var swFireBc fishingpb.FishingFireSwordBroadcast
	_ = proto.Unmarshal(fSwFire.Payload, &swFireBc)
	if swFireBc.SwordId == 0 || swFireBc.DurationMs != 5000 {
		t.Fatalf("unexpected sword fire broadcast: %+v", &swFireBc)
	}

	// Spawn a guaranteed target fish for burst sweep, then trigger terminal burst
	_ = sv.Manager().SpawnSpecialFishNow(j1.RoomID, fishingpb.FishSpecialTag_FISH_SPECIAL_NONE)
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	rawBurst, _ := codec.EncodeMessage(&fishingpb.FishingSwordBurstRequest{SwordId: swFireBc.SwordId, BurstX: 120, BurstY: 40})
	_, _ = tcpConn.Write(rawBurst)
	fBurst, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	if fBurst.TypeName != "fishing.FishingSwordBurstBroadcast" {
		t.Fatalf("expected FishingSwordBurstBroadcast, got %s", fBurst.TypeName)
	}
	var burstBc fishingpb.FishingSwordBurstBroadcast
	_ = proto.Unmarshal(fBurst.Payload, &burstBc)
	if burstBc.TotalRewardCoins <= 0 || len(burstBc.Captures) == 0 {
		t.Fatalf("expected sword burst to sweep fishes and award coins, got %+v", &burstBc)
	}
	// Drain RaceUpdate triggered by burst catches
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	// Settle Fishing Race -> crowns P1 (seat 0) with bonus coins & shards!
	raceEnd := sv.Manager().FinishRaceNow(j1.RoomID)
	if raceEnd == nil || !raceEnd.Finished || raceEnd.Race.WinnerPlayerId != 10001 || raceEnd.Race.WinnerBonusCoins <= 0 {
		t.Fatalf("expected P1 to win 60s fishing race, got %+v", raceEnd)
	}
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	// 4h. Multiplayer-v3: Spring Fortune Wheel + idempotent Table Red Packet claim by teammate P2!
	wheelBc := sv.Manager().TriggerWheelNow(j1.RoomID, 0)
	if wheelBc == nil || wheelBc.WinSliceIndex != 4 || wheelBc.RewardCoins <= 0 || wheelBc.RedPacketId == 0 {
		t.Fatalf("unexpected fortune wheel broadcast: %+v", wheelBc)
	}
	_, _ = codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)

	// Teammate P2 claims red packet -> succeeds and broadcasts to both seats!
	ws.sendProto(t, &fishingpb.FishingRedPacketClaimRequest{RedPacketId: wheelBc.RedPacketId})
	_, _ = codec.ReadStreamFrame(tcpConn)
	fRp1 := ws.readFrame(t)
	var rp1 fishingpb.FishingRedPacketClaimResponse
	_ = proto.Unmarshal(fRp1.Payload, &rp1)
	if !rp1.Success || rp1.RewardCoins != wheelBc.RedPacketCoins {
		t.Fatalf("expected P2 red packet claim to succeed, got %+v", &rp1)
	}
	// P2 tries to double-claim same red packet -> rejected cleanly (idempotency)!
	ws.sendProto(t, &fishingpb.FishingRedPacketClaimRequest{RedPacketId: wheelBc.RedPacketId})
	fRpDup := ws.readFrame(t)
	var rpDup fishingpb.FishingRedPacketClaimResponse
	_ = proto.Unmarshal(fRpDup.Payload, &rpDup)
	if rpDup.Success {
		t.Fatalf("expected duplicate red packet claim to be rejected, got %+v", &rpDup)
	}

	// P1 leaves table -> receives full FishingLeaveTableResponse settlement & persists balance
	rawLeave, _ := codec.EncodeMessage(&fishingpb.FishingLeaveTableRequest{RoomId: j1.RoomID})
	_, _ = tcpConn.Write(rawLeave)
	fLeave, _ := codec.ReadStreamFrame(tcpConn)
	var leaveResp fishingpb.FishingLeaveTableResponse
	_ = proto.Unmarshal(fLeave.Payload, &leaveResp)
	if !leaveResp.Success || leaveResp.ShotsFired != 4 {
		t.Fatalf("unexpected leave settlement: %+v", &leaveResp)
	}
	persisted, _ := ledger.LoadBalance(context.Background(), 10001)
	if persisted != leaveResp.FinalCoins {
		t.Fatalf("ledger mismatch: %d vs %d", persisted, leaveResp.FinalCoins)
	}

	// Verify live friend presence & 3-tab ranking endpoint
	rankResp, err := http.Get(baseURL + "/api/ranking?tab=coins")
	if err != nil {
		t.Fatalf("ranking GET failed: %v", err)
	}
	defer rankResp.Body.Close()
	if rankResp.StatusCode != 200 {
		t.Fatalf("ranking HTTP %d", rankResp.StatusCode)
	}
}

func TestXuanmingHTTPBridgeAndTicketReissue(t *testing.T) {
	const apiKey = "test-internal-platform-key"
	var mu sync.Mutex
	balances := map[uint64]int64{20001: 88888}
	settledKeys := map[string]int64{}
	settleCalls := 0

	// Mock external xuanming-server-mmo platform ledger service
	mockPlatform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Key") != apiKey {
			http.Error(w, "forbidden", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/internal/fishing/balance":
			var pid uint64
			_, _ = fmt.Sscanf(r.URL.Query().Get("player_id"), "%d", &pid)
			mu.Lock()
			bal := balances[pid]
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"coins": bal})
		case "/internal/fishing/settle":
			var commit platform.SettlementCommit
			if err := json.NewDecoder(r.Body).Decode(&commit); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			mu.Lock()
			if prev, dup := settledKeys[commit.IdempotencyKey]; dup {
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"final_coins": prev})
				return
			}
			settleCalls++
			balances[commit.PlayerID] = commit.FinalCoins
			settledKeys[commit.IdempotencyKey] = commit.FinalCoins
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"final_coins": commit.FinalCoins})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockPlatform.Close()

	bridge := platform.NewXuanmingHTTPBridge(mockPlatform.URL, apiKey)
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:    "127.0.0.1:0",
		TCPAddr:     "127.0.0.1:0",
		WSAddr:      "127.0.0.1:0",
		PublicHost:  "127.0.0.1",
		InternalKey: apiKey,
		Platform:    bridge,
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Platform-triggered room creation requires valid X-Internal-Key
	badReq, _ := http.NewRequest(http.MethodPost, baseURL+"/internal/fishing/create-or-join", bytes.NewReader([]byte(`{"player_id":20001,"sea_zone":1}`)))
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil || badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal key, got err=%v status=%v", err, badResp)
	}
	_ = badResp.Body.Close()

	goodReq, _ := http.NewRequest(http.MethodPost, baseURL+"/internal/fishing/create-or-join", bytes.NewReader([]byte(`{"player_id":20001,"display_name":"跨服道友","sea_zone":1}`)))
	goodReq.Header.Set("Content-Type", "application/json")
	goodReq.Header.Set("X-Internal-Key", apiKey)
	goodResp, err := http.DefaultClient.Do(goodReq)
	if err != nil || goodResp.StatusCode != http.StatusOK {
		t.Fatalf("internal create-or-join failed: %v", err)
	}
	var join1 joinRespJSON
	_ = json.NewDecoder(goodResp.Body).Decode(&join1)
	_ = goodResp.Body.Close()
	if join1.Code != 0 || join1.RoomID == 0 {
		t.Fatalf("unexpected join1: %+v", join1)
	}

	// 2. Connect via WebSocket (5-platform unified transport) -> verify balance loaded from mock platform (88888)
	ws1 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", join1.BattleWSPort))
	p1, _ := base64.StdEncoding.DecodeString(join1.TicketPayload)
	s1, _ := base64.StdEncoding.DecodeString(join1.TicketSignature)
	ws1.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: join1.RoomID, PlayerId: 20001, DisplayName: "跨服道友",
		TicketPayload: p1, TicketSignature: s1,
	})
	fv1 := ws1.readFrame(t)
	var v1 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv1.Payload, &v1)
	if !v1.Success || len(v1.Snapshot.Seats) != 1 || v1.Snapshot.Seats[0].Coins != 88888 {
		t.Fatalf("expected balance 88888 from external platform bridge, got %+v", &v1)
	}

	// Fire 1 shot (-1 coin -> 88887), then drop socket abruptly to simulate network disconnect
	ws1.sendProto(t, &fishingpb.FishingFireRequest{ClientShotSeq: 1, AimAngleDeg: 90})
	_ = ws1.readFrame(t) // FishingFireBroadcast
	_ = ws1.conn.Close()

	// 3. Client requests reconnect ticket reissue -> gets same RoomID & SeatIndex with fresh ticket!
	reBody, _ := json.Marshal(map[string]any{
		"player_id":         20001,
		"display_name":      "跨服道友",
		"sea_zone":          1,
		"preferred_room_id": join1.RoomID,
	})
	reResp, err := http.Post(baseURL+"/api/fishing/reissue-ticket", "application/json", bytes.NewReader(reBody))
	if err != nil {
		t.Fatalf("reissue-ticket failed: %v", err)
	}
	var join2 joinRespJSON
	_ = json.NewDecoder(reResp.Body).Decode(&join2)
	_ = reResp.Body.Close()
	if join2.RoomID != join1.RoomID || join2.SeatIndex != join1.SeatIndex {
		t.Fatalf("expected reconnect to preserve room=%d seat=%d, got room=%d seat=%d", join1.RoomID, join1.SeatIndex, join2.RoomID, join2.SeatIndex)
	}

	ws2 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", join2.BattleWSPort))
	defer ws2.conn.Close()
	p2, _ := base64.StdEncoding.DecodeString(join2.TicketPayload)
	s2, _ := base64.StdEncoding.DecodeString(join2.TicketSignature)
	ws2.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: join2.RoomID, PlayerId: 20001, DisplayName: "跨服道友",
		TicketPayload: p2, TicketSignature: s2,
	})
	fv2 := ws2.readFrame(t)
	var v2 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv2.Payload, &v2)
	if !v2.Success || v2.Snapshot.Seats[0].Coins != 88887 {
		t.Fatalf("expected reconnected seat with coins=88887, got %+v", &v2)
	}

	// Explicit leave commits final settlement back to mock platform HTTP bridge
	ws2.sendProto(t, &fishingpb.FishingLeaveTableRequest{RoomId: join2.RoomID})
	_ = ws2.readFrame(t) // FishingLeaveTableResponse

	mu.Lock()
	finalBal := balances[20001]
	calls := settleCalls
	mu.Unlock()
	if finalBal != 88887 || calls == 0 {
		t.Fatalf("expected platform bridge settlement finalBal=88887 (calls>0), got bal=%d calls=%d", finalBal, calls)
	}

	// Verify duplicate IdempotencyKey is safely ignored by platform bridge contract
	dupBal, err := bridge.CommitSettlement(context.Background(), platform.SettlementCommit{
		IdempotencyKey: "dup-key-1", RoomID: join2.RoomID, PlayerID: 20001, DeltaCoins: -10, FinalCoins: 88877, Reason: "test",
	})
	if err != nil || dupBal != 88877 {
		t.Fatalf("first idempotent commit failed: %v %d", err, dupBal)
	}
	dupBal2, err := bridge.CommitSettlement(context.Background(), platform.SettlementCommit{
		IdempotencyKey: "dup-key-1", RoomID: join2.RoomID, PlayerID: 20001, DeltaCoins: -999, FinalCoins: 1, Reason: "test_retry",
	})
	if err != nil || dupBal2 != 88877 {
		t.Fatalf("duplicate idempotent commit should return original 88877, got %v %d", err, dupBal2)
	}
}

func TestAIBotsInstantYieldAndDailyRelief(t *testing.T) {
	ledger := platform.NewMemoryBridge(200) // Start solo human with low coins (200 < 500) to also test daily relief!
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
		Platform:   ledger,
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Solo player (equipped Guan Yu, portrait 6 -> Three Kingdoms) joins room
	postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 30001, "display_name": "独行武圣", "portrait_index": 6})
	sv.Store().SyncCoins(30001, 200)

	j1 := joinSeaHTTP(t, baseURL, 30001, "独行武圣", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), 0)
	ws1 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j1.BattleWSPort))
	defer ws1.conn.Close()
	p1, _ := base64.StdEncoding.DecodeString(j1.TicketPayload)
	s1, _ := base64.StdEncoding.DecodeString(j1.TicketSignature)
	ws1.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j1.RoomID, PlayerId: 30001, DisplayName: "独行武圣", PortraitIndex: 6,
		TicketPayload: p1, TicketSignature: s1,
	})
	_ = ws1.readFrame(t) // VerifyResp

	// 2. Cold-start AI bots auto-fill 2 seats -> first bot matches Three Kingdoms -> 三国齐心 bond activates!
	botUpdates := sv.Manager().EnsureTableBotsNow(j1.RoomID)
	if len(botUpdates) != 2 {
		t.Fatalf("expected 2 AI companions to fill solo room, got %d", len(botUpdates))
	}
	_ = ws1.readFrame(t) // Bot seat 1 SeatUpdate
	_ = ws1.readFrame(t) // Bot seat 2 SeatUpdate
	fBond := ws1.readFrame(t)
	if fBond.TypeName != "fishing.FishingFactionBondUpdate" {
		t.Fatalf("expected Three-Kingdoms bond activation with AI companion, got %s", fBond.TypeName)
	}
	var bondUpd fishingpb.FishingFactionBondUpdate
	_ = proto.Unmarshal(fBond.Payload, &bondUpd)
	if bondUpd.Bond.BondType != fishingpb.FactionBondType_FACTION_BOND_THREE_KINGDOMS || bondUpd.Bond.MemberCount < 2 {
		t.Fatalf("expected THREE_KINGDOMS bond >=2, got %+v", bondUpd.Bond)
	}

	// Verify room list still reports only 1 human occupied (never marks bot-assisted table as full!)
	roomsResp, err := http.Get(baseURL + "/api/fishing/rooms?sea_zone=1")
	if err != nil {
		t.Fatalf("list rooms failed: %v", err)
	}
	var roomsPayload struct {
		Rooms []struct {
			RoomID        uint64 `json:"room_id"`
			OccupiedSeats int    `json:"occupied_seats"`
		} `json:"rooms"`
	}
	_ = json.NewDecoder(roomsResp.Body).Decode(&roomsPayload)
	_ = roomsResp.Body.Close()
	if len(roomsPayload.Rooms) == 0 || roomsPayload.Rooms[0].OccupiedSeats != 1 {
		t.Fatalf("expected room list OccupiedSeats=1 (excluding bots), got %+v", roomsPayload.Rooms)
	}

	// 3. Bots tick -> fire at fish & broadcast Fire + Capture to human!
	fired := sv.Manager().TickBotsNow(j1.RoomID)
	if fired == 0 {
		t.Fatalf("expected AI companions to fire at fishes")
	}
	fBotFire := ws1.readFrame(t)
	if fBotFire.TypeName != "fishing.FishingFireBroadcast" {
		t.Fatalf("expected bot FishingFireBroadcast, got %s", fBotFire.TypeName)
	}
	// Drain remaining bot capture frame(s)
	fBotCap := ws1.readFrame(t)
	if fBotCap.TypeName != "fishing.FishingCaptureBroadcast" {
		t.Fatalf("expected bot FishingCaptureBroadcast, got %s", fBotCap.TypeName)
	}

	// 4. Weekly Coin Relief Pool (21x/week, zero daily chore): solo player (200 coins < 500) claims +3000 relief -> updates store AND live seat!
	rel1 := postJSON(t, baseURL+"/api/player/relief", map[string]any{"player_id": 30001})
	if rel1["code"].(float64) != 0 || rel1["granted_coins"].(float64) != 3000 || int(rel1["remaining_today"].(float64)) != player.WeeklyReliefLimit-1 {
		t.Fatalf("expected +3000 relief with %d remaining, got %+v", player.WeeklyReliefLimit-1, rel1)
	}
	fLiveCredit := ws1.readFrame(t)
	if fLiveCredit.TypeName != "fishing.FishingSeatUpdate" {
		t.Fatalf("expected live seat coin credit SeatUpdate after relief, got %s", fLiveCredit.TypeName)
	}
	var seatCredit fishingpb.FishingSeatUpdate
	_ = proto.Unmarshal(fLiveCredit.Payload, &seatCredit)
	if seatCredit.Seat.Coins != 3200 {
		t.Fatalf("expected live seat coins=3200 after +3000 relief, got %d", seatCredit.Seat.Coins)
	}
	// Attempting relief again while coins=3200 (>=500) is cleanly rejected!
	relDenied := postJSON(t, baseURL+"/api/player/relief", map[string]any{"player_id": 30001})
	if relDenied["code"].(float64) == 0 {
		t.Fatalf("expected relief rejection when coins >= 500, got %+v", relDenied)
	}
	// Verify anti-chore weekly limit (21x/week pooled): claims 2..21 succeed, 22nd rejected!
	for claimIdx := 2; claimIdx <= player.WeeklyReliefLimit; claimIdx++ {
		sv.Store().SyncCoins(30001, 0)
		rn := postJSON(t, baseURL+"/api/player/relief", map[string]any{"player_id": 30001})
		wantRem := player.WeeklyReliefLimit - claimIdx
		if rn["code"].(float64) != 0 || int(rn["remaining_this_week"].(float64)) != wantRem {
			t.Fatalf("expected relief #%d to succeed with %d left: %+v", claimIdx, wantRem, rn)
		}
		_ = ws1.readFrame(t)
	}
	sv.Store().SyncCoins(30001, 0)
	if rOver := postJSON(t, baseURL+"/api/player/relief", map[string]any{"player_id": 30001}); rOver["code"].(float64) == 0 {
		t.Fatalf("expected relief #%d over weekly pool to be rejected: %+v", player.WeeklyReliefLimit+1, rOver)
	}

	// 5. Real 2nd human joins the same room -> bots IMMEDIATELY yield seats & depart!
	j2 := joinSeaHTTP(t, baseURL, 30002, "真人道友", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), j1.RoomID)
	ws2 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j2.BattleWSPort))
	defer ws2.conn.Close()
	p2, _ := base64.StdEncoding.DecodeString(j2.TicketPayload)
	s2, _ := base64.StdEncoding.DecodeString(j2.TicketSignature)
	ws2.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j2.RoomID, PlayerId: 30002, DisplayName: "真人道友",
		TicketPayload: p2, TicketSignature: s2,
	})
	fv2 := ws2.readFrame(t)
	var v2 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv2.Payload, &v2)
	if !v2.Success || len(v2.Snapshot.Seats) != 2 {
		t.Fatalf("expected bots to yield immediately leaving exactly 2 human seats, got %d seats: %+v", len(v2.Snapshot.Seats), v2.Snapshot.Seats)
	}
	for _, s := range v2.Snapshot.Seats {
		if s.PlayerId >= 900000000 {
			t.Fatalf("found leftover bot seat %d after 2nd human joined!", s.PlayerId)
		}
	}
}

func TestEthicalMonetizationZeroP2WAndAdFreePass(t *testing.T) {
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Verify catalog policy guarantees: ZERO P2W, ZERO stat gacha, ZERO forced interstitials, ZERO stamina lock, NEVER season-wiped pass
	catResp, err := http.Get(baseURL + "/api/monetization/catalog")
	if err != nil || catResp.StatusCode != 200 {
		t.Fatalf("monetization catalog GET failed: err=%v", err)
	}
	var catBody map[string]any
	_ = json.NewDecoder(catResp.Body).Decode(&catBody)
	_ = catResp.Body.Close()
	catalog := catBody["catalog"].(map[string]any)
	policy := catalog["policy"].(map[string]any)
	if policy["pay_to_win"].(bool) || policy["gacha_for_stats"].(bool) ||
		policy["forced_interstitials"].(bool) || policy["stamina_lock"].(bool) || policy["season_wipe_pass"].(bool) {
		t.Fatalf("ethical monetization red line violated: %+v", policy)
	}

	// 2. Login player 40001 -> check initial cannon power, buy pure cosmetic frame + room theme -> verify ZERO stat change!
	login := postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 40001, "display_name": "招财道长", "portrait_index": 6})
	if login["code"].(float64) != 0 || login["monetization"] == nil {
		t.Fatalf("login failed or missing monetization catalog: %+v", login)
	}
	lvlBefore, powBefore := sv.Store().GetCannonLevelAndPower(40001, 1)

	buyFrame := postJSON(t, baseURL+"/api/monetization/buy-cosmetic", map[string]any{"player_id": 40001, "cosmetic_id": "cos_frame_fortune_gold"})
	if buyFrame["code"].(float64) != 0 {
		t.Fatalf("buy cosmetic frame failed: %+v", buyFrame)
	}
	buyTheme := postJSON(t, baseURL+"/api/monetization/buy-cosmetic", map[string]any{"player_id": 40001, "cosmetic_id": "cos_room_spring_banquet"})
	if buyTheme["code"].(float64) != 0 {
		t.Fatalf("buy room theme failed: %+v", buyTheme)
	}
	lvlAfter, powAfter := sv.Store().GetCannonLevelAndPower(40001, 1)
	if lvlBefore != lvlAfter || powBefore != powAfter {
		t.Fatalf("cosmetics must NEVER alter combat stats! before=(%d,%d) after=(%d,%d)", lvlBefore, powBefore, lvlAfter, powAfter)
	}

	// 3. Join table with P1 (owning room theme) + P2 (free player) -> verify BOTH seats receive SharedRoomThemeId!
	j1 := joinSeaHTTP(t, baseURL, 40001, "招财道长", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), 0)
	ws1 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j1.BattleWSPort))
	defer ws1.conn.Close()
	p1, _ := base64.StdEncoding.DecodeString(j1.TicketPayload)
	s1, _ := base64.StdEncoding.DecodeString(j1.TicketSignature)
	ws1.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j1.RoomID, PlayerId: 40001, DisplayName: "招财道长", PortraitIndex: 6,
		TicketPayload: p1, TicketSignature: s1,
	})
	fv1 := ws1.readFrame(t)
	var v1 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv1.Payload, &v1)
	if !v1.Success || v1.Snapshot.SharedRoomThemeId != "cos_room_spring_banquet" || v1.Snapshot.Seats[0].AvatarFrameId != "cos_frame_fortune_gold" {
		t.Fatalf("expected shared room theme + avatar frame on snapshot, got theme=%q frame=%q",
			v1.Snapshot.SharedRoomThemeId, v1.Snapshot.Seats[0].AvatarFrameId)
	}

	// Free teammate P2 joins same table -> automatically shares P1's Spring Banquet visual theme!
	j2 := joinSeaHTTP(t, baseURL, 40002, "免费道友", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), j1.RoomID)
	ws2 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j2.BattleWSPort))
	defer ws2.conn.Close()
	p2, _ := base64.StdEncoding.DecodeString(j2.TicketPayload)
	s2, _ := base64.StdEncoding.DecodeString(j2.TicketSignature)
	ws2.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j2.RoomID, PlayerId: 40002, DisplayName: "免费道友",
		TicketPayload: p2, TicketSignature: s2,
	})
	fv2 := ws2.readFrame(t)
	var v2 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv2.Payload, &v2)
	if !v2.Success || v2.Snapshot.SharedRoomThemeId != "cos_room_spring_banquet" || v2.Snapshot.SharedRoomThemeOwner != "招财道长" {
		t.Fatalf("expected free teammate P2 to share P1 room theme, got %q / %q", v2.Snapshot.SharedRoomThemeId, v2.Snapshot.SharedRoomThemeOwner)
	}

	// 4. Voluntary Rewarded Ad (Mini-Game/Web tier) + Permanent Ad-Free Card instant ad-skip
	ad1 := postJSON(t, baseURL+"/api/monetization/voluntary-ad-reward", map[string]any{"player_id": 40002, "placement": "harbor_bonus"})
	if ad1["code"].(float64) != 0 || ad1["ad_skipped"].(bool) {
		t.Fatalf("expected normal voluntary ad reward without ad-free card, got %+v", ad1)
	}
	adFree := postJSON(t, baseURL+"/api/monetization/unlock-entitlement", map[string]any{
		"player_id": 40002, "entitlement_id": "ad_free_forever", "platform_channel": "WeChatMiniGame",
	})
	if adFree["code"].(float64) != 0 {
		t.Fatalf("unlock ad_free_forever failed: %+v", adFree)
	}
	ad2 := postJSON(t, baseURL+"/api/monetization/voluntary-ad-reward", map[string]any{"player_id": 40002, "placement": "harbor_bonus"})
	if ad2["code"].(float64) != 0 || !ad2["ad_skipped"].(bool) {
		t.Fatalf("expected ad_skipped=true after permanent ad-free card, got %+v", ad2)
	}

	// 5. Never-Expiring Travel Pass organic XP + Free & Deluxe claim + PC/Console DLC entitlement
	for i := 0; i < 5; i++ {
		sv.Store().RecordCapture(40002, 1, "01-xiaojinyu", 500, false, 0, 0) // 5 * 10 = 50 XP -> Tier 1 unlocked!
	}
	passFree := postJSON(t, baseURL+"/api/monetization/claim-pass", map[string]any{"player_id": 40002, "tier": 1, "deluxe": false})
	if passFree["code"].(float64) != 0 {
		t.Fatalf("free travel pass tier 1 claim failed: %+v", passFree)
	}
	// Deluxe tier denied before entitlement, succeeds immediately after unlocking never-expiring deluxe track
	if denied := postJSON(t, baseURL+"/api/monetization/claim-pass", map[string]any{"player_id": 40002, "tier": 1, "deluxe": true}); denied["code"].(float64) == 0 {
		t.Fatalf("expected deluxe pass claim rejection before unlock")
	}
	if unl := postJSON(t, baseURL+"/api/monetization/unlock-entitlement", map[string]any{
		"player_id": 40002, "entitlement_id": "travel_pass_deluxe", "platform_channel": "Steam",
	}); unl["code"].(float64) != 0 {
		t.Fatalf("unlock travel_pass_deluxe failed: %+v", unl)
	}
	if okDeluxe := postJSON(t, baseURL+"/api/monetization/claim-pass", map[string]any{"player_id": 40002, "tier": 1, "deluxe": true}); okDeluxe["code"].(float64) != 0 {
		t.Fatalf("deluxe pass tier 1 claim failed: %+v", okDeluxe)
	}
	if dlc := postJSON(t, baseURL+"/api/monetization/unlock-entitlement", map[string]any{
		"player_id": 40002, "entitlement_id": "dlc_classics_wardrobe", "platform_channel": "Steam",
	}); dlc["code"].(float64) != 0 {
		t.Fatalf("unlock PC DLC failed: %+v", dlc)
	}

	// 6. Verify WebGL/Mini-Game CORS OPTIONS preflight, combat_bonus == 0 invariant, JsonUtility flat arrays, discounted bundles & friend gifting!
	optReq, _ := http.NewRequest(http.MethodOptions, baseURL+"/api/monetization/catalog", nil)
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil || optResp.StatusCode != http.StatusNoContent || optResp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("expected CORS 204 preflight, got err=%v status=%v headers=%v", err, optResp, optResp.Header)
	}
	_ = optResp.Body.Close()

	// Assert explicit combat_bonus == 0 on every cosmetic, bundle, and entitlement in JSON
	for _, rawCos := range catalog["cosmetics"].([]any) {
		if rawCos.(map[string]any)["combat_bonus"].(float64) != 0 {
			t.Fatalf("cosmetic combat_bonus must be 0: %+v", rawCos)
		}
	}
	bundles := catalog["bundles"].([]any)
	if len(bundles) < 2 {
		t.Fatalf("expected >=2 discounted cosmetic bundles, got %d", len(bundles))
	}
	for _, rawB := range bundles {
		if rawB.(map[string]any)["combat_bonus"].(float64) != 0 {
			t.Fatalf("bundle combat_bonus must be 0: %+v", rawB)
		}
	}
	for _, rawE := range catalog["entitlements"].([]any) {
		if rawE.(map[string]any)["combat_bonus"].(float64) != 0 {
			t.Fatalf("entitlement combat_bonus must be 0: %+v", rawE)
		}
	}

	// P40002 unlocked ad_free_forever (+60 jade), travel_pass_deluxe, dlc_classics_wardrobe (+80 jade) & already owns cos_trail_gold_jade.
	// Buying bundle_spring_fortune_set (orig 270 jade, 20% off) should auto-prorate for the 2 missing items (60+120=180 * 80% = 144 jade)!
	buyBundle := postJSON(t, baseURL+"/api/monetization/buy-bundle", map[string]any{
		"player_id": 40002, "bundle_id": "bundle_spring_fortune_set",
	})
	if buyBundle["code"].(float64) != 0 || buyBundle["paid_price"].(float64) != 144 {
		t.Fatalf("expected smart-prorated 20%% bundle purchase (144 jade), got %+v", buyBundle)
	}
	profMap := buyBundle["profile"].(map[string]any)
	if len(profMap["bag_list"].([]any)) == 0 || len(profMap["equipped_cosmetic_list"].([]any)) == 0 ||
		len(profMap["entitlement_list"].([]any)) < 3 || len(profMap["encyclopedia_list"].([]any)) == 0 {
		t.Fatalf("expected non-empty Unity JsonUtility flat arrays on profile, got bag_list=%v equipped=%v ent=%v enc=%v",
			profMap["bag_list"], profMap["equipped_cosmetic_list"], profMap["entitlement_list"], profMap["encyclopedia_list"])
	}

	// Friend Cosmetic Gifting: P40002 gifts 0-stat cos_frame_fortune_gold to new friend 40003!
	giftRes := postJSON(t, baseURL+"/api/monetization/gift-cosmetic", map[string]any{
		"sender_id": 40002, "recipient_id": 40003, "cosmetic_id": "cos_frame_fortune_gold", "greeting": "新春招财同桌爆金！",
	})
	if giftRes["code"].(float64) != 0 {
		t.Fatalf("friend cosmetic gifting failed: %+v", giftRes)
	}
	recip := sv.Store().GetOrCreate(40003, "", 0)
	if len(recip.OwnedCosmetics) != 1 || recip.OwnedCosmetics[0] != "cos_frame_fortune_gold" || len(recip.Mails) < 2 {
		t.Fatalf("expected recipient 40003 to receive gifted cosmetic + gift mail, got owned=%v mails=%d", recip.OwnedCosmetics, len(recip.Mails))
	}
}

func TestFairTournamentMultiRoundAdvancementAndTierPromotion(t *testing.T) {
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Verify Tournament Catalog exposes all 3 fair cups & 6 non-demoting career tiers
	catResp, err := http.Get(baseURL + "/api/tournament/catalog")
	if err != nil || catResp.StatusCode != 200 {
		t.Fatalf("tournament catalog GET failed: %v", err)
	}
	var catBody map[string]any
	_ = json.NewDecoder(catResp.Body).Decode(&catBody)
	_ = catResp.Body.Close()
	tCat := catBody["tournament"].(map[string]any)
	if len(tCat["cups"].([]any)) != 3 || len(tCat["tiers"].([]any)) != 6 {
		t.Fatalf("unexpected tournament catalog counts: %+v", tCat)
	}

	// 2. Enroll human player 50001 in "cup_fortune_grand" (500 coin entry, 3 rounds, fair 10,000 chips!)
	p0 := sv.Store().GetOrCreate(50001, "锦标赛冠军手", 6)
	initialWallet := p0.Coins // 20,000

	joinRaw := postJSON(t, baseURL+"/api/tournament/join", map[string]any{
		"player_id": 50001, "display_name": "锦标赛冠军手", "portrait_index": 6, "cup_id": "cup_fortune_grand",
	})
	if joinRaw["code"].(float64) != 0 || joinRaw["tournament_id"].(float64) == 0 {
		t.Fatalf("tournament join failed: %+v", joinRaw)
	}
	roomID := uint64(joinRaw["room_id"].(float64))
	wsPort := uint32(joinRaw["battle_ws_port"].(float64))
	payloadBytes, _ := base64.StdEncoding.DecodeString(joinRaw["ticket_payload"].(string))
	sigBytes, _ := base64.StdEncoding.DecodeString(joinRaw["ticket_signature"].(string))

	// Entry fee (500) deducted from main wallet; room must NOT appear in casual room list!
	if sv.Store().GetOrCreate(50001, "", 0).Coins != initialWallet-500 {
		t.Fatalf("expected entry fee 500 deducted from main wallet")
	}
	if len(sv.Manager().ListRooms(0)) != 0 {
		t.Fatalf("tournament rooms must be isolated from casual room list")
	}

	// 3. Connect WS -> snapshot has 4 fair seats (human + 3 AI rivals), 10,000 fair chips, Round 1/3
	ws := dialWS(t, fmt.Sprintf("127.0.0.1:%d", wsPort))
	defer ws.conn.Close()
	ws.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: roomID, PlayerId: 50001, DisplayName: "锦标赛冠军手", PortraitIndex: 6,
		TicketPayload: payloadBytes, TicketSignature: sigBytes,
	})
	fv := ws.readFrame(t)
	var verify fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv.Payload, &verify)
	if !verify.Success || verify.Snapshot.ActiveTournament == nil {
		t.Fatalf("expected ActiveTournament in snapshot: %+v", &verify)
	}
	if len(verify.Snapshot.Seats) != 4 || verify.Snapshot.Seats[0].Coins != 10000 {
		t.Fatalf("expected 4 seats with 10000 fair chips, got %d seats coins=%d", len(verify.Snapshot.Seats), verify.Snapshot.Seats[0].Coins)
	}
	if verify.Snapshot.ActiveTournament.RoundIndex != 1 || verify.Snapshot.ActiveTournament.TotalRounds != 3 || verify.Snapshot.ActiveTournament.AdvanceCutoff != 2 {
		t.Fatalf("unexpected Round 1 state: %+v", verify.Snapshot.ActiveTournament)
	}

	// 4. Score points in Round 1 by firing & capturing a fish -> verify TournamentScore updates!
	fish1 := verify.Snapshot.Fishes[0]
	for _, f := range verify.Snapshot.Fishes {
		if f.SpecialTag == fishingpb.FishSpecialTag_FISH_SPECIAL_NONE && !f.IsBounty {
			fish1 = f
			break
		}
	}
	ws.sendProto(t, &fishingpb.FishingFireRequest{ClientShotSeq: 1, AimAngleDeg: 90, TargetFishId: fish1.FishId})
	var fire1 fishingpb.FishingFireBroadcast
	for {
		fr := ws.readFrame(t)
		if fr.TypeName == "fishing.FishingFireBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &fire1)
			break
		}
	}
	ws.sendProto(t, &fishingpb.FishingHitRequest{BulletId: fire1.BulletId, FishId: fish1.FishId})
	var tScore1 fishingpb.FishingTournamentBroadcast
	for {
		fr := ws.readFrame(t)
		if fr.TypeName == "fishing.FishingTournamentBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &tScore1)
			break
		}
	}
	if tScore1.Tournament.Standings[0].PlayerId != 50001 || tScore1.Tournament.Standings[0].Score == 0 {
		t.Fatalf("expected P1 to lead Round 1 after capture, got %+v", tScore1.Tournament.Standings)
	}

	// 5. Settle Round 1 (4进2) -> P1 qualifies & escalates to Round 2 (半决赛 · 玄渊深海)!
	adv1 := sv.Manager().AdvanceTournamentRoundNow(roomID)
	if adv1 == nil || adv1.Tournament.Phase != fishingpb.TournamentPhase_TOURNAMENT_PHASE_ROUND_ADVANCE ||
		adv1.Tournament.RoundIndex != 2 || adv1.Tournament.SeaZone != fishingpb.FishingSeaZone_SEA_DEEP {
		t.Fatalf("expected Round 1 -> Round 2 (SEA_DEEP) advancement, got %+v", adv1)
	}

	// 6. Settle Round 2 (4进2) -> P1 leads via carryover seed & escalates to Round 3 (巅峰决赛 · 东海龙宫)!
	adv2 := sv.Manager().AdvanceTournamentRoundNow(roomID)
	if adv2 == nil || adv2.Tournament.Phase != fishingpb.TournamentPhase_TOURNAMENT_PHASE_ROUND_ADVANCE ||
		adv2.Tournament.RoundIndex != 3 || adv2.Tournament.SeaZone != fishingpb.FishingSeaZone_SEA_PALACE {
		t.Fatalf("expected Round 2 -> Round 3 (SEA_PALACE) advancement, got %+v", adv2)
	}

	// 7. Settle Round 3 Final -> P1 wins Championship, gets +20,000 coins, +250 tier points -> promoted to Tier 1 ("碧波钓客") + "灵海渔圣" title!
	fin := sv.Manager().AdvanceTournamentRoundNow(roomID)
	if fin == nil || fin.Tournament.Phase != fishingpb.TournamentPhase_TOURNAMENT_PHASE_FINISHED ||
		fin.Tournament.Standings[0].PlayerId != 50001 || fin.Tournament.Standings[0].RewardCoins != 20000 {
		t.Fatalf("expected P1 Grand Champion finish, got %+v", fin)
	}

	afterProf := sv.Store().GetOrCreate(50001, "", 0)
	if afterProf.TournamentWins != 1 || afterProf.TournamentPoints != 250 || afterProf.TournamentTier != 1 || afterProf.TournamentTierName != "碧波钓客" {
		t.Fatalf("expected permanent tier promotion to Tier 1 (250 pts, 1 win), got %+v", afterProf)
	}
	// Wallet = 20000 - 500 (entry) + 20000 (champion) + 3000 (Tier 1 promotion gift) = 42500!
	if afterProf.Coins != 42500 {
		t.Fatalf("expected main wallet=42500 (unaffected by free 10000 tournament chips), got %d", afterProf.Coins)
	}
	hasSageTitle := false
	for _, cid := range afterProf.OwnedCosmetics {
		if cid == "cos_title_fishing_sage" {
			hasSageTitle = true
		}
	}
	if !hasSageTitle {
		t.Fatalf("expected champion to unlock pure cosmetic title cos_title_fishing_sage")
	}

	// 8. Verify Tournament Ranking endpoint returns P1 at #1 with 250 points
	rankResp, err := http.Get(baseURL + "/api/ranking?tab=tournament")
	if err != nil || rankResp.StatusCode != 200 {
		t.Fatalf("tournament ranking GET failed: %v", err)
	}
	var rankBody map[string]any
	_ = json.NewDecoder(rankResp.Body).Decode(&rankBody)
	_ = rankResp.Body.Close()
	entries := rankBody["entries"].([]any)
	if len(entries) == 0 || uint64(entries[0].(map[string]any)["score"].(float64)) != 250 {
		t.Fatalf("expected P1 at #1 on tournament ranking with 250 pts, got %+v", entries)
	}
}

func TestEthicalMonetizationV2BookshelfTrialsLightCardChoiceBoxCelebrationAndCompliance(t *testing.T) {
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Login P1 (60001) & P2 (60002), grant extra test Jade via legitimate PC DLC unlocks so we test real jade flows
	postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 60001, "display_name": "财神仙师", "portrait_index": 8})
	postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 60002, "display_name": "零氪道友", "portrait_index": 6})
	// Unlock PC/Steam DLCs (grants +180 +240 +80 +60 = +560 Jade + initial 200 = 760 Jade; plus test high-value Steam one-buy-table-shares DLC!)
	for _, eid := range []string{"dlc_spring_palace_pack", "dlc_host_party_pack", "dlc_classics_wardrobe", "ad_free_forever"} {
		if r := postJSON(t, baseURL+"/api/monetization/unlock-entitlement", map[string]any{
			"player_id": 60001, "entitlement_id": eid, "platform_channel": "Steam",
		}); r["code"].(float64) != 0 {
			t.Fatalf("unlock %s failed: %+v", eid, r)
		}
	}

	// 2. Verify 5-Book Never-Expiring Travel Pass Bookshelf: 0-cost switch, single-book XP injection (M-1), auto-rollover!
	if sel := postJSON(t, baseURL+"/api/monetization/select-pass", map[string]any{
		"player_id": 60002, "book_id": "pass_three_kingdoms",
	}); sel["code"].(float64) != 0 {
		t.Fatalf("select-pass failed: %+v", sel)
	}
	for i := 0; i < 6; i++ {
		sv.Store().RecordCapture(60002, 1, "01-qingqi", 100, false, 0, 0) // 60 XP into pass_three_kingdoms ONLY
	}
	p2 := sv.Store().GetOrCreate(60002, "", 0)
	if p2.TravelPassBookXP["pass_three_kingdoms"] != 60 || p2.TravelPassBookXP["pass_spring_fortune"] != 0 {
		t.Fatalf("expected XP strictly injected into active book pass_three_kingdoms=60 (Vol1=0), got %+v", p2.TravelPassBookXP)
	}
	// Claim free tier 1 on Vol 2, unlock Vol 2 deluxe with Jade (initial 200 >= 120), claim deluxe tier 1
	if cf := postJSON(t, baseURL+"/api/monetization/claim-pass", map[string]any{
		"player_id": 60002, "book_id": "pass_three_kingdoms", "tier": 1, "deluxe": false,
	}); cf["code"].(float64) != 0 {
		t.Fatalf("vol 2 free claim failed: %+v", cf)
	}
	if unl := postJSON(t, baseURL+"/api/monetization/unlock-pass-book", map[string]any{
		"player_id": 60002, "book_id": "pass_three_kingdoms",
	}); unl["code"].(float64) != 0 {
		t.Fatalf("vol 2 deluxe unlock failed: %+v", unl)
	}
	if cd := postJSON(t, baseURL+"/api/monetization/claim-pass", map[string]any{
		"player_id": 60002, "book_id": "pass_three_kingdoms", "tier": 1, "deluxe": true,
	}); cd["code"].(float64) != 0 {
		t.Fatalf("vol 2 deluxe claim failed: %+v", cd)
	}
	// Fill Vol 2 to MaxXP (1200) -> next capture MUST auto-rollover into Vol 1 (first incomplete book)!
	for i := 0; i < 120; i++ {
		sv.Store().RecordCapture(60002, 1, "01-qingqi", 100, false, 0, 0)
	}
	p2After := sv.Store().GetOrCreate(60002, "", 0)
	if p2After.TravelPassBookXP["pass_three_kingdoms"] != 1200 || p2After.TravelPassBookXP["pass_spring_fortune"] == 0 {
		t.Fatalf("expected auto-rollover from maxed Vol2 to incomplete Vol1, got %+v", p2After.TravelPassBookXP)
	}

	// 3. Free 1h Cosmetic Trial (NEVER grants permanent ownership, YET live table shares trialed room theme!)
	trial1 := postJSON(t, baseURL+"/api/monetization/start-trial", map[string]any{
		"player_id": 60002, "cosmetic_id": "cos_room_dragon_palace_feast",
	})
	if trial1["code"].(float64) != 0 {
		t.Fatalf("first free 1h trial failed: %+v", trial1)
	}
	p2Trial := sv.Store().GetOrCreate(60002, "", 0)
	for _, cid := range p2Trial.OwnedCosmetics {
		if cid == "cos_room_dragon_palace_feast" {
			t.Fatalf("1h trial must NEVER grant permanent ownership!")
		}
	}
	// Repeat free trial without Light Card is rejected cleanly
	if trialDup := postJSON(t, baseURL+"/api/monetization/start-trial", map[string]any{
		"player_id": 60002, "cosmetic_id": "cos_room_dragon_palace_feast",
	}); trialDup["code"].(float64) == 0 {
		t.Fatalf("expected 2nd free trial without Light Card to be rejected")
	}

	// 4. Light Card 30d + 90d (0 daily check-in, max 180d stack, weekly 3x flexible re-trials!)
	if lc1 := postJSON(t, baseURL+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 60001, "plan_id": "light_card_monthly",
	}); lc1["code"].(float64) != 0 {
		t.Fatalf("buy monthly light card failed: %+v", lc1)
	}
	if lc2 := postJSON(t, baseURL+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 60001, "plan_id": "light_card_quarterly",
	}); lc2["code"].(float64) != 0 {
		t.Fatalf("buy quarterly light card stack (120d) failed: %+v", lc2)
	}
	// 3rd quarterly would exceed 180d cap (120 + 90 = 210 > 180) -> MUST be rejected!
	if lcOver := postJSON(t, baseURL+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 60001, "plan_id": "light_card_quarterly",
	}); lcOver["code"].(float64) == 0 {
		t.Fatalf("expected >180d light card stack rejection")
	}
	// Active Light Card gives weekly 3x flexible re-trials on an already-tried unowned cosmetic (cos_sword_fire_spear)
	if tFirst := postJSON(t, baseURL+"/api/monetization/start-trial", map[string]any{
		"player_id": 60001, "cosmetic_id": "cos_sword_fire_spear",
	}); tFirst["code"].(float64) != 0 {
		t.Fatalf("initial trial failed: %+v", tFirst)
	}
	for k := 1; k <= 3; k++ {
		if tk := postJSON(t, baseURL+"/api/monetization/start-trial", map[string]any{
			"player_id": 60001, "cosmetic_id": "cos_sword_fire_spear",
		}); tk["code"].(float64) != 0 {
			t.Fatalf("light card weekly re-trial #%d failed: %+v", k, tk)
		}
	}
	if t4 := postJSON(t, baseURL+"/api/monetization/start-trial", map[string]any{
		"player_id": 60001, "cosmetic_id": "cos_sword_fire_spear",
	}); t4["code"].(float64) == 0 {
		t.Fatalf("expected 4th weekly light card re-trial to be rejected")
	}

	// 5. Scheduled Unattended 4-Choose-1 Seasonal Choice Box
	// Future-scheduled box MUST be rejected before StartTimeMs!
	if futureDenied := postJSON(t, baseURL+"/api/monetization/buy-choice-box", map[string]any{
		"player_id": 60001, "box_id": "choice_future_festival_preview", "chosen_index": 0,
	}); futureDenied["code"].(float64) == 0 {
		t.Fatalf("expected future-scheduled choice box purchase rejection")
	}
	// Active box: pick index 1 (cos_sword_fire_spear) -> direct atomic unlock!
	if pickOk := postJSON(t, baseURL+"/api/monetization/buy-choice-box", map[string]any{
		"player_id": 60001, "box_id": "choice_spring_four_select", "chosen_index": 1,
	}); pickOk["code"].(float64) != 0 {
		t.Fatalf("buy active choice box failed: %+v", pickOk)
	}

	// 6. Table Celebration Fireworks in Live 2-Player Room + Clickable Red Packet + Weekly Anti-AFK Cap
	j1 := joinSeaHTTP(t, baseURL, 60001, "财神仙师", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), 0)
	ws1 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j1.BattleWSPort))
	defer ws1.conn.Close()
	p1Raw, _ := base64.StdEncoding.DecodeString(j1.TicketPayload)
	s1Raw, _ := base64.StdEncoding.DecodeString(j1.TicketSignature)
	ws1.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j1.RoomID, PlayerId: 60001, DisplayName: "财神仙师", PortraitIndex: 8,
		TicketPayload: p1Raw, TicketSignature: s1Raw,
	})
	_ = ws1.readFrame(t)

	j2 := joinSeaHTTP(t, baseURL, 60002, "零氪道友", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), j1.RoomID)
	ws2 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j2.BattleWSPort))
	defer ws2.conn.Close()
	p2Raw, _ := base64.StdEncoding.DecodeString(j2.TicketPayload)
	s2Raw, _ := base64.StdEncoding.DecodeString(j2.TicketSignature)
	ws2.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j2.RoomID, PlayerId: 60002, DisplayName: "零氪道友", PortraitIndex: 6,
		TicketPayload: p2Raw, TicketSignature: s2Raw,
	})
	fv2 := ws2.readFrame(t)
	var v2 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv2.Payload, &v2)
	// Verify P1's dlc_host_party_pack shared theme ("cos_room_dragon_palace_feast") or P2's 1h trial theme appears on snapshot!
	if v2.Snapshot.SharedRoomThemeId == "" {
		t.Fatalf("expected shared room theme from P1 DLC / P2 1h trial, got empty")
	}

	celResp := postJSON(t, baseURL+"/api/monetization/table-celebrate", map[string]any{
		"player_id": 60001, "room_id": j1.RoomID, "celebration_id": "cel_fortune_fireworks",
	})
	if celResp["code"].(float64) != 0 || celResp["red_packet_id"].(float64) == 0 {
		t.Fatalf("table-celebrate failed: %+v", celResp)
	}
	rpID := uint64(celResp["red_packet_id"].(float64))

	// P2 receives FishingEmoteBroadcast ("celebrate:cel_fortune_fireworks") & FishingFortuneWheelBroadcast (WinSliceIndex=255)
	gotEmote, gotPacket := false, false
	for tries := 0; tries < 6 && (!gotEmote || !gotPacket); tries++ {
		fr := ws2.readFrame(t)
		if fr.TypeName == "fishing.FishingEmoteBroadcast" {
			var em fishingpb.FishingEmoteBroadcast
			_ = proto.Unmarshal(fr.Payload, &em)
			if em.EmoteId == "celebrate:cel_fortune_fireworks" {
				gotEmote = true
			}
		} else if fr.TypeName == "fishing.FishingFortuneWheelBroadcast" {
			var wb fishingpb.FishingFortuneWheelBroadcast
			_ = proto.Unmarshal(fr.Payload, &wb)
			if wb.WinSliceIndex == 255 && wb.RedPacketId == rpID && wb.RedPacketCoins == 800 {
				gotPacket = true
			}
		}
	}
	if !gotEmote || !gotPacket {
		t.Fatalf("expected P2 to receive celebration emote & WinSliceIndex=255 packet, got emote=%v packet=%v", gotEmote, gotPacket)
	}
	// P2 claims the celebration packet -> receives +800 coins!
	ws2.sendProto(t, &fishingpb.FishingRedPacketClaimRequest{RedPacketId: rpID})
	fClaim := ws2.readFrame(t)
	var claimResp fishingpb.FishingRedPacketClaimResponse
	_ = proto.Unmarshal(fClaim.Payload, &claimResp)
	if !claimResp.Success || claimResp.RewardCoins != 800 {
		t.Fatalf("expected P2 to claim +800 firework red packet, got %+v", &claimResp)
	}

	// 7. Weekly 35-Cap Voluntary Ad Placements (cosmetic_trial_1h + relief_double) with Ad-Free bypass
	adTrial := postJSON(t, baseURL+"/api/monetization/voluntary-ad-reward", map[string]any{
		"player_id": 60002, "placement": "cosmetic_trial_1h", "target_id": "cos_sword_green_dragon",
	})
	if adTrial["code"].(float64) != 0 || adTrial["remaining_this_week"].(float64) != 34 {
		t.Fatalf("expected cosmetic_trial_1h voluntary ad placement with 34/35 weekly remaining, got %+v", adTrial)
	}
	adRelief := postJSON(t, baseURL+"/api/monetization/voluntary-ad-reward", map[string]any{
		"player_id": 60001, "placement": "relief_double",
	})
	if adRelief["code"].(float64) != 0 || !adRelief["ad_skipped"].(bool) || adRelief["granted_coins"].(float64) != 3000 {
		t.Fatalf("expected P1 ad_free_forever instant bypass on relief_double (+3000), got %+v", adRelief)
	}

	// 8. Gift Never-Expiring Travel Pass Book + Chargeback Revocation (xuanming M-4)
	giftPass := postJSON(t, baseURL+"/api/monetization/gift-cosmetic", map[string]any{
		"sender_id": 60001, "recipient_id": 60002, "cosmetic_id": "pass_liangshan", "greeting": "送你梁山游历手记！",
	})
	if giftPass["code"].(float64) != 0 || giftPass["gift_id"].(string) == "" {
		t.Fatalf("gift travel pass book failed: %+v", giftPass)
	}
	giftID := giftPass["gift_id"].(string)
	if !sv.Store().GetOrCreate(60002, "", 0).TravelPassBookDeluxeOwned["pass_liangshan"] {
		t.Fatalf("expected P2 to own gifted pass_liangshan deluxe")
	}
	if rev := postJSON(t, baseURL+"/api/monetization/revoke-gift", map[string]any{
		"gift_id": giftID, "reason": "测试渠道退款回收",
	}); rev["code"].(float64) != 0 {
		t.Fatalf("revoke-gift failed: %+v", rev)
	}
	if sv.Store().GetOrCreate(60002, "", 0).TravelPassBookDeluxeOwned["pass_liangshan"] {
		t.Fatalf("expected P2 pass_liangshan deluxe to be revoked after chargeback")
	}

	// 9. Channel Review Compliance Isolation: cn_no_isbn_minigame hides IAP & gifting; steam_pc hides ads!
	cnResp, err := http.Get(baseURL + "/api/monetization/catalog?channel_mode=cn_no_isbn_minigame")
	if err != nil || cnResp.StatusCode != 200 {
		t.Fatalf("cn_no_isbn_minigame catalog failed: %v", err)
	}
	var cnBody map[string]any
	_ = json.NewDecoder(cnResp.Body).Decode(&cnBody)
	_ = cnResp.Body.Close()
	cnCat := cnBody["catalog"].(map[string]any)
	cnComp := cnCat["compliance"].(map[string]any)
	if cnComp["allow_iap"].(bool) || cnComp["allow_gifting"].(bool) || !cnComp["allow_voluntary_ad"].(bool) {
		t.Fatalf("cn_no_isbn_minigame compliance mismatch: %+v", cnComp)
	}
	if cnCat["entitlements"] != nil && len(cnCat["entitlements"].([]any)) > 0 {
		t.Fatalf("cn_no_isbn_minigame must hide paid entitlements, got %+v", cnCat["entitlements"])
	}
	if cnBlocked := postJSON(t, baseURL+"/api/monetization/buy-light-card?channel_mode=cn_no_isbn_minigame", map[string]any{
		"player_id": 60001, "plan_id": "light_card_monthly",
	}); cnBlocked["code"].(float64) != 403 {
		t.Fatalf("expected 403 IAP block in cn_no_isbn_minigame mode, got %+v", cnBlocked)
	}

	steamBlocked := postJSON(t, baseURL+"/api/monetization/voluntary-ad-reward?channel_mode=steam_pc", map[string]any{
		"player_id": 60002, "placement": "harbor_bonus",
	})
	if steamBlocked["code"].(float64) != 403 {
		t.Fatalf("expected 403 ad block in steam_pc mode, got %+v", steamBlocked)
	}
}

func TestRotationV4WeeklyTideSeaSealBossExposeAndModes(t *testing.T) {
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Query Weekly Rotation Catalog & equip free Sea Seal #2 (聚气海印)
	rotResp, err := http.Get(baseURL + "/api/gameplay/rotation")
	if err != nil || rotResp.StatusCode != 200 {
		t.Fatalf("rotation catalog GET failed: %v", err)
	}
	_ = rotResp.Body.Close()

	postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 70001, "display_name": "破阵道君", "portrait_index": 7})
	if eq := postJSON(t, baseURL+"/api/player/sea-seal", map[string]any{"player_id": 70001, "seal_id": 2}); eq["code"].(float64) != 0 {
		t.Fatalf("equip sea seal 2 failed: %+v", eq)
	}

	// 2. Join Clone Frenzy rotation room (rotation_mode = 1) -> vote -> finalize -> verify all seats mirrored!
	joinClone := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 70001, "display_name": "破阵道君", "portrait_index": 7,
		"sea_zone": 1, "rotation_mode": 1,
	})
	if joinClone["code"].(float64) != 0 {
		t.Fatalf("join clone frenzy failed: %+v", joinClone)
	}
	roomID := uint64(joinClone["room_id"].(float64))
	ws := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(joinClone["battle_ws_port"].(float64))))
	defer ws.conn.Close()
	pRaw, _ := base64.StdEncoding.DecodeString(joinClone["ticket_payload"].(string))
	sRaw, _ := base64.StdEncoding.DecodeString(joinClone["ticket_signature"].(string))
	ws.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: roomID, PlayerId: 70001, DisplayName: "破阵道君", PortraitIndex: 7,
		TicketPayload: pRaw, TicketSignature: sRaw,
	})
	fv := ws.readFrame(t)
	var vResp fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv.Payload, &vResp)
	if !vResp.Success || vResp.Snapshot.ActiveRotation == nil || vResp.Snapshot.ActiveRotation.Mode != fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY {
		t.Fatalf("expected CLONE_FRENZY rotation snapshot, got %+v", vResp.Snapshot.ActiveRotation)
	}
	if vResp.Snapshot.Seats[0].EquippedSeaSeal != fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE {
		t.Fatalf("expected seat EquippedSeaSeal=SEA_SEAL_SPIRIT_SURGE, got %v", vResp.Snapshot.Seats[0].EquippedSeaSeal)
	}

	// Cast secret vote (Cannon 5 + Skill Ice) -> single online human auto-finalizes immediately!
	ws.sendProto(t, &fishingpb.FishingCloneVoteRequest{CannonId: 5, Skill: fishingpb.FishingSkillType_SKILL_ICE})
	gotFinalRot := false
	for i := 0; i < 4 && !gotFinalRot; i++ {
		fr := ws.readFrame(t)
		if fr.TypeName == "fishing.FishingRotationBroadcast" {
			var rb fishingpb.FishingRotationBroadcast
			_ = proto.Unmarshal(fr.Payload, &rb)
			if !rb.Rotation.CloneVoting && rb.Rotation.CloneCannonId == 5 && rb.Rotation.CloneSkill == fishingpb.FishingSkillType_SKILL_ICE {
				gotFinalRot = true
			}
		}
	}
	if !gotFinalRot {
		t.Fatalf("expected clone frenzy vote auto-finalize to cannon 5 + ice")
	}

	// 3. Boss Enrage Guard Parry -> triggers full-table +35% Boss Expose window & HitExposedBoss=true!
	boss := sv.Manager().SpawnBossNow(roomID)
	if boss == nil {
		t.Fatalf("spawn boss failed")
	}
	ws.sendProto(t, &fishingpb.FishingCastSkillRequest{Skill: fishingpb.FishingSkillType_SKILL_GUARD})
	gotGuardSkill := false
	for tries := 0; tries < 6 && !gotGuardSkill; tries++ {
		if fr := ws.readFrame(t); fr.TypeName == "fishing.FishingSkillBroadcast" {
			gotGuardSkill = true
		}
	}
	if !gotGuardSkill {
		t.Fatalf("expected FishingSkillBroadcast for SKILL_GUARD before triggering boss attack")
	}
	atk := sv.Manager().TriggerBossAttackNow(roomID)
	if atk == nil || atk.BossExposedPct != 35 || atk.GuardedCount != 1 {
		t.Fatalf("expected full-table parry to trigger +35%% Boss Expose, got %+v", atk)
	}
	// Fire & hit Boss during Expose window -> CaptureBroadcast MUST report HitExposedBoss == true!
	ws.sendProto(t, &fishingpb.FishingFireRequest{ClientShotSeq: 1, AimAngleDeg: 90, TargetFishId: boss.FishId})
	var bulletID uint64
	for tries := 0; tries < 6 && bulletID == 0; tries++ {
		fr := ws.readFrame(t)
		if fr.TypeName == "fishing.FishingFireBroadcast" {
			var fb fishingpb.FishingFireBroadcast
			_ = proto.Unmarshal(fr.Payload, &fb)
			bulletID = fb.BulletId
		}
	}
	ws.sendProto(t, &fishingpb.FishingHitRequest{BulletId: bulletID, FishId: boss.FishId})
	gotExposedHit := false
	for tries := 0; tries < 6 && !gotExposedHit; tries++ {
		fr := ws.readFrame(t)
		if fr.TypeName == "fishing.FishingCaptureBroadcast" {
			var cb fishingpb.FishingCaptureBroadcast
			_ = proto.Unmarshal(fr.Payload, &cb)
			if cb.FishId == boss.FishId && cb.HitExposedBoss {
				gotExposedHit = true
			}
		}
	}
	if !gotExposedHit {
		t.Fatalf("expected HitExposedBoss=true when hitting exposed Boss")
	}
}

func TestPrivateFriendRoomLiveThemeIdempotentReceiptAndCodexMilestones(t *testing.T) {
	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:       "127.0.0.1:0",
		TCPAddr:        "127.0.0.1:0",
		WSAddr:         "127.0.0.1:0",
		PublicHost:     "127.0.0.1",
		RequireReceipt: true,
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 1. Private Friend Room (allow_bots=false): hidden from public rooms list, stranger won't auto-match into it, friend with room_id joins directly!
	allowBots := false
	hostJoin := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 61001, "display_name": "开黑房主", "portrait_index": 6,
		"sea_zone": 3, "private_room": true, "allow_bots": allowBots,
	})
	if hostJoin["code"].(float64) != 0 || !hostJoin["is_private"].(bool) || !hostJoin["is_host"].(bool) || hostJoin["allow_bots"].(bool) {
		t.Fatalf("expected private room with host=true allow_bots=false, got %+v", hostJoin)
	}
	privRoomID := uint64(hostJoin["room_id"].(float64))

	// Public rooms list must NOT expose private rooms
	listResp, err := http.Get(baseURL + "/api/fishing/rooms")
	if err != nil {
		t.Fatalf("list rooms failed: %v", err)
	}
	var listBody map[string]any
	_ = json.NewDecoder(listResp.Body).Decode(&listBody)
	_ = listResp.Body.Close()
	if rooms, ok := listBody["rooms"].([]any); ok {
		for _, r := range rooms {
			if uint64(r.(map[string]any)["room_id"].(float64)) == privRoomID {
				t.Fatalf("private room #%d leaked into public room list", privRoomID)
			}
		}
	}

	// Random stranger joining sea 3 gets a separate public room, NOT the private room!
	strangerJoin := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 61099, "display_name": "路人甲", "sea_zone": 3,
	})
	if uint64(strangerJoin["room_id"].(float64)) == privRoomID {
		t.Fatalf("random stranger matched into private friend room #%d", privRoomID)
	}

	// Friend joins by deep-link preferred_room_id (even passing sea_zone=1, server resolves room's real sea_zone=3!)
	friendJoin := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 61002, "display_name": "受邀道友", "portrait_index": 7,
		"sea_zone": 1, "preferred_room_id": privRoomID,
	})
	if friendJoin["code"].(float64) != 0 || uint64(friendJoin["room_id"].(float64)) != privRoomID || uint32(friendJoin["sea_zone"].(float64)) != 3 {
		t.Fatalf("expected friend deep-join into private room #%d sea 3, got %+v", privRoomID, friendJoin)
	}

	// Connect both host & friend over WS and ensure no bots spawn when allow_bots=false
	wsHost := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(hostJoin["battle_ws_port"].(float64))))
	defer wsHost.conn.Close()
	hp, _ := base64.StdEncoding.DecodeString(hostJoin["ticket_payload"].(string))
	hs, _ := base64.StdEncoding.DecodeString(hostJoin["ticket_signature"].(string))
	wsHost.sendProto(t, &fishingpb.FishingTokenVerifyRequest{RoomId: privRoomID, PlayerId: 61001, DisplayName: "开黑房主", TicketPayload: hp, TicketSignature: hs})
	_ = wsHost.readFrame(t)
	if botUpds := sv.Manager().EnsureTableBotsNow(privRoomID); len(botUpds) != 0 {
		t.Fatalf("expected 0 AI bots in private room with allow_bots=false, got %d", len(botUpds))
	}

	wsFriend := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(friendJoin["battle_ws_port"].(float64))))
	defer wsFriend.conn.Close()
	fp, _ := base64.StdEncoding.DecodeString(friendJoin["ticket_payload"].(string))
	fs, _ := base64.StdEncoding.DecodeString(friendJoin["ticket_signature"].(string))
	wsFriend.sendProto(t, &fishingpb.FishingTokenVerifyRequest{RoomId: privRoomID, PlayerId: 61002, DisplayName: "受邀道友", TicketPayload: fp, TicketSignature: fs})
	_ = wsFriend.readFrame(t)

	// 2. Live mid-room theme switch: denied before Light Card/DLC, succeeds after Light Card with strict receipt + idempotency!
	if deniedTheme := postJSON(t, baseURL+"/api/fishing/room-theme", map[string]any{
		"player_id": 61001, "room_id": privRoomID, "theme_id": "cos_room_dragon_palace_feast",
	}); deniedTheme["code"].(float64) != 403 {
		t.Fatalf("expected 403 theme switch before ownership/light-card, got %+v", deniedTheme)
	}

	// Strict receipt enforcement: missing receipt fails with 402
	if noRcpt := postJSON(t, baseURL+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 61001, "plan_id": "light_card_monthly", "client_request_id": "req-lc-61001-1",
	}); noRcpt["code"].(float64) != 402 {
		t.Fatalf("expected 402 when RequireReceipt=true and receipt_token missing, got %+v", noRcpt)
	}

	// Valid receipt succeeds; replaying the exact same client_request_id is idempotent (no double charge!)
	lc1 := postJSON(t, baseURL+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 61001, "plan_id": "light_card_monthly",
		"client_request_id": "req-lc-61001-1", "platform_channel": "steam", "receipt_token": "STEAM_RECEIPT_VALID_99887766",
	})
	if lc1["code"].(float64) != 0 {
		t.Fatalf("light card purchase with valid receipt failed: %+v", lc1)
	}
	jadeAfter1 := int64(lc1["profile"].(map[string]any)["jade"].(float64))
	lcReplay := postJSON(t, baseURL+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 61001, "plan_id": "light_card_monthly",
		"client_request_id": "req-lc-61001-1", "platform_channel": "steam", "receipt_token": "STEAM_RECEIPT_VALID_99887766",
	})
	if lcReplay["code"].(float64) != 0 || !lcReplay["idempotent_replay"].(bool) || int64(lcReplay["profile"].(map[string]any)["jade"].(float64)) != jadeAfter1 {
		t.Fatalf("expected idempotent replay without double charge, got %+v", lcReplay)
	}

	// Now host switches live shared room theme -> friend receives live theme broadcast!
	okTheme := postJSON(t, baseURL+"/api/fishing/room-theme", map[string]any{
		"player_id": 61001, "room_id": privRoomID, "theme_id": "cos_room_dragon_palace_feast",
	})
	if okTheme["code"].(float64) != 0 {
		t.Fatalf("host live room theme switch failed: %+v", okTheme)
	}
	gotThemeBroadcast := false
	for tries := 0; tries < 8 && !gotThemeBroadcast; tries++ {
		fr := wsFriend.readFrame(t)
		if fr.TypeName == "fishing.FishingEmoteBroadcast" {
			var em fishingpb.FishingEmoteBroadcast
			_ = proto.Unmarshal(fr.Payload, &em)
			if em.EmoteId == "theme:cos_room_dragon_palace_feast" {
				gotThemeBroadcast = true
			}
		}
	}
	if !gotThemeBroadcast {
		t.Fatalf("expected seated friend to receive live theme:cos_room_dragon_palace_feast broadcast")
	}

	// Payment reversal cleanly revokes Light Card without harming player's coins
	coinsBeforeRev := sv.Store().GetOrCreate(61001, "", 0).Coins
	rev := postJSON(t, baseURL+"/api/monetization/payment-reversal", map[string]any{
		"client_request_id": "req-lc-61001-1", "reason": "Steam chargeback test",
	})
	if rev["code"].(float64) != 0 {
		t.Fatalf("payment reversal failed: %+v", rev)
	}
	afterRev := sv.Store().GetOrCreate(61001, "", 0)
	if afterRev.LightCardExpiresAtMs != 0 || afterRev.Coins != coinsBeforeRev {
		t.Fatalf("expected LightCard revoked and coins untouched (%d vs %d), got exp=%d", afterRev.Coins, coinsBeforeRev, afterRev.LightCardExpiresAtMs)
	}

	// 3. 36-Fish Encyclopedia Free 0-Stat Milestones (12 species -> free cos_title_fish_scholar; cannot be bought for jade)
	if deniedBuy := postJSON(t, baseURL+"/api/monetization/buy-cosmetic", map[string]any{
		"player_id": 61002, "cosmetic_id": "cos_title_fish_scholar",
	}); deniedBuy["code"].(float64) == 0 {
		t.Fatalf("free codex milestone cosmetic must not be directly purchasable")
	}
	for sp := uint32(1); sp <= 12; sp++ {
		sv.Store().RecordCapture(61002, sp, fmt.Sprintf("%02d-fish", sp), 200, false, 0, 0)
	}
	cm12 := postJSON(t, baseURL+"/api/encyclopedia/milestone", map[string]any{
		"player_id": 61002, "target_species": 12,
	})
	if cm12["code"].(float64) != 0 {
		t.Fatalf("expected 12-species codex milestone claim to succeed, got %+v", cm12)
	}
	p2Prof := sv.Store().GetOrCreate(61002, "", 0)
	foundScholar := false
	for _, c := range p2Prof.OwnedCosmetics {
		if c == "cos_title_fish_scholar" {
			foundScholar = true
		}
	}
	if !foundScholar {
		t.Fatalf("expected free cos_title_fish_scholar granted on 12-species milestone, got %v", p2Prof.OwnedCosmetics)
	}

	// 4. Anti-chore weekly safety relief pool (21x/week) & weekly leisure goals
	sv.Store().SyncCoins(61002, 100)
	rel := postJSON(t, baseURL+"/api/player/relief", map[string]any{"player_id": 61002})
	if rel["code"].(float64) != 0 || int(rel["remaining_today"].(float64)) != player.WeeklyReliefLimit-1 {
		t.Fatalf("expected weekly relief pool remaining=%d, got %+v", player.WeeklyReliefLimit-1, rel)
	}
}

func TestStoreRestartPersistenceForOrdersGiftsAndProfiles(t *testing.T) {
	saveFile := t.TempDir() + "/players.json"

	// Boot 1: purchase Light Card with idempotent client_request_id + send a cosmetic gift
	sv1 := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
		SavePath:   saveFile,
	})
	if err := sv1.Start(); err != nil {
		t.Fatalf("start sv1: %v", err)
	}
	base1 := "http://" + sv1.HTTPAddr()
	postJSON(t, base1+"/api/player/login", map[string]any{"player_id": 72001, "display_name": "持久化房主"})
	lc := postJSON(t, base1+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 72001, "plan_id": "light_card_monthly", "client_request_id": "persist-lc-72001",
	})
	if lc["code"].(float64) != 0 {
		t.Fatalf("boot1 buy light card failed: %+v", lc)
	}
	jadeAfterBuy := int64(lc["profile"].(map[string]any)["jade"].(float64))

	gift := postJSON(t, base1+"/api/monetization/gift-cosmetic", map[string]any{
		"sender_id": 72001, "recipient_id": 72002, "cosmetic_id": "cos_frame_fortune_gold", "greeting": "重启不丢账！",
	})
	if gift["code"].(float64) != 0 || gift["gift_id"].(string) == "" {
		t.Fatalf("boot1 gift cosmetic failed: %+v", gift)
	}
	giftID := gift["gift_id"].(string)
	sv1.Close()

	// Boot 2: reload from the exact same savePath -> verify idempotency replay, payment-reversal, and gift revocation all survive restart!
	sv2 := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
		SavePath:   saveFile,
	})
	if err := sv2.Start(); err != nil {
		t.Fatalf("start sv2: %v", err)
	}
	defer sv2.Close()
	base2 := "http://" + sv2.HTTPAddr()

	// 1. Replaying the pre-restart client_request_id MUST NOT double-charge!
	jadeBeforeReplay := sv2.Store().GetOrCreate(72001, "", 0).Jade
	if jadeBeforeReplay != jadeAfterBuy-60 { // 60 jade spent on gift
		t.Fatalf("expected persisted jade %d after restart, got %d", jadeAfterBuy-60, jadeBeforeReplay)
	}
	replay := postJSON(t, base2+"/api/monetization/buy-light-card", map[string]any{
		"player_id": 72001, "plan_id": "light_card_monthly", "client_request_id": "persist-lc-72001",
	})
	if replay["code"].(float64) != 0 || !replay["idempotent_replay"].(bool) || int64(replay["profile"].(map[string]any)["jade"].(float64)) != jadeBeforeReplay {
		t.Fatalf("expected post-restart idempotent replay without double charge, got %+v", replay)
	}

	// 2. Payment reversal & gift revocation both succeed across restart!
	if rev := postJSON(t, base2+"/api/monetization/payment-reversal", map[string]any{
		"client_request_id": "persist-lc-72001", "reason": "post-restart reversal",
	}); rev["code"].(float64) != 0 {
		t.Fatalf("post-restart payment-reversal failed: %+v", rev)
	}
	if sv2.Store().GetOrCreate(72001, "", 0).LightCardExpiresAtMs != 0 {
		t.Fatalf("expected LightCard revoked after post-restart payment-reversal")
	}
	if revGift := postJSON(t, base2+"/api/monetization/revoke-gift", map[string]any{
		"gift_id": giftID, "reason": "post-restart gift chargeback",
	}); revGift["code"].(float64) != 0 {
		t.Fatalf("post-restart revoke-gift failed: %+v", revGift)
	}
	if len(sv2.Store().GetOrCreate(72002, "", 0).OwnedCosmetics) != 0 {
		t.Fatalf("expected recipient cosmetic reclaimed after post-restart revoke-gift")
	}
}

func TestXuanmingBatch1WeeklyTideSeaSealBossExposeAndRotationModes(t *testing.T) {
	// 1. Deterministic UTC+8 Monday 05:00 calendar math (5-week tide & 4-week rotation)
	baseAnchor := player.FirstMonday05Utc8Ms
	if got := player.ResolveWeeklyTideAffix(baseAnchor); got != 1 {
		t.Fatalf("expected week 0 tide=1, got %d", got)
	}
	if got := player.ResolveWeeklyTideAffix(baseAnchor + player.WeekMs - 1); got != 1 {
		t.Fatalf("expected 1ms before switch still tide=1, got %d", got)
	}
	if got := player.ResolveWeeklyTideAffix(baseAnchor + player.WeekMs); got != 2 {
		t.Fatalf("expected week 1 tide=2, got %d", got)
	}
	if got := player.ResolveWeeklyTideAffix(baseAnchor + 5*player.WeekMs); got != 1 {
		t.Fatalf("expected week 5 wrap tide=1, got %d", got)
	}
	if got := player.ResolveWeeklyRotationMode(baseAnchor + 3*player.WeekMs); got != 4 {
		t.Fatalf("expected week 3 rotation=4, got %d", got)
	}
	if got := player.ResolveWeeklyRotationMode(baseAnchor + 4*player.WeekMs); got != 1 {
		t.Fatalf("expected week 4 wrap rotation=1, got %d", got)
	}

	sv := server.New(server.Config{
		Dev: true,
		HTTPAddr:   "127.0.0.1:0",
		TCPAddr:    "127.0.0.1:0",
		WSAddr:     "127.0.0.1:0",
		PublicHost: "127.0.0.1",
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()
	baseURL := "http://" + sv.HTTPAddr()

	// 2. GET /api/gameplay/rotation + /api/player/login includes rotation catalog + POST /api/player/sea-seal (free 4-choose-1)
	rotResp, err := http.Get(baseURL + "/api/gameplay/rotation")
	if err != nil || rotResp.StatusCode != 200 {
		t.Fatalf("GET /api/gameplay/rotation failed: err=%v", err)
	}
	var rotBody map[string]any
	_ = json.NewDecoder(rotResp.Body).Decode(&rotBody)
	_ = rotResp.Body.Close()
	rotCat := rotBody["rotation"].(map[string]any)
	if len(rotCat["weekly_tides"].([]any)) != 5 || len(rotCat["sea_seals"].([]any)) != 4 || len(rotCat["rotation_modes"].([]any)) != 4 {
		t.Fatalf("unexpected rotation catalog lengths: %+v", rotCat)
	}

	login := postJSON(t, baseURL+"/api/player/login", map[string]any{"player_id": 70001, "display_name": "破招道尊", "portrait_index": 2})
	if login["code"].(float64) != 0 || login["rotation"] == nil {
		t.Fatalf("expected rotation catalog on login: %+v", login)
	}
	// Reject invalid seal ID 0 or 5, accept valid 2 (Spirit Surge)
	if badSeal := postJSON(t, baseURL+"/api/player/sea-seal", map[string]any{"player_id": 70001, "seal_id": 5}); badSeal["code"].(float64) == 0 {
		t.Fatalf("expected seal_id=5 rejection")
	}
	okSeal := postJSON(t, baseURL+"/api/player/sea-seal", map[string]any{"player_id": 70001, "seal_id": 2})
	if okSeal["code"].(float64) != 0 || uint32(okSeal["profile"].(map[string]any)["equipped_sea_seal"].(float64)) != 2 {
		t.Fatalf("expected equipped_sea_seal=2, got %+v", okSeal)
	}

	// 3. Boss Expose (+35% full parry vs +20% partial parry) + Parry Streak Stacks + Spirit Surge Sea Seal
	j1 := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 70001, "display_name": "破招道尊", "portrait_index": 2, "sea_zone": 1, "allow_bots": false,
	})
	room1 := uint64(j1["room_id"].(float64))
	ws1 := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(j1["battle_ws_port"].(float64))))
	defer ws1.conn.Close()
	p1, _ := base64.StdEncoding.DecodeString(j1["ticket_payload"].(string))
	s1, _ := base64.StdEncoding.DecodeString(j1["ticket_signature"].(string))
	ws1.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: room1, PlayerId: 70001, DisplayName: "破招道尊", PortraitIndex: 2, TicketPayload: p1, TicketSignature: s1,
	})
	fv1 := ws1.readFrame(t)
	var v1 fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fv1.Payload, &v1)
	if !v1.Success || v1.Snapshot.WeeklyTideAffix == fishingpb.WeeklyTideAffix_TIDE_AFFIX_NONE || v1.Snapshot.Seats[0].EquippedSeaSeal != fishingpb.SeaSealId_SEA_SEAL_SPIRIT_SURGE {
		t.Fatalf("expected weekly tide affix & SEA_SEAL_SPIRIT_SURGE on snapshot, got affix=%v seal=%v",
			v1.Snapshot.WeeklyTideAffix, v1.Snapshot.Seats[0].EquippedSeaSeal)
	}

	// Force Earth Rebound affix, spawn Boss, cast Guard (Spirit Surge gives 35% discount + 18 spirit energy), trigger Boss attack -> full table parry -> +35% Boss Expose!
	sv.Manager().SetRoomWeeklyAffixForTest(room1, fishingpb.WeeklyTideAffix_TIDE_AFFIX_EARTH_REBOUND)
	boss := sv.Manager().SpawnBossNow(room1)
	if boss == nil {
		t.Fatalf("failed to spawn boss")
	}
	_ = ws1.readFrame(t) // FishSpawnBatch

	coinsBeforeGuard := v1.Snapshot.Seats[0].Coins
	ws1.sendProto(t, &fishingpb.FishingCastSkillRequest{Skill: fishingpb.FishingSkillType_SKILL_GUARD})
	var skGuard fishingpb.FishingSkillBroadcast
	for {
		fr := ws1.readFrame(t)
		if fr.TypeName == "fishing.FishingSkillBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &skGuard)
			break
		}
	}
	// Guard base cost = 25; Spirit Surge 35% discount -> 25 * 65 / 100 = 16!
	if coinsBeforeGuard-skGuard.RemainingCoins != 16 {
		t.Fatalf("expected Spirit Surge Guard cost=16, got %d", coinsBeforeGuard-skGuard.RemainingCoins)
	}
	// Consume seatSync with +18 spirit energy
	frSync := ws1.readFrame(t)
	if frSync.TypeName != "fishing.FishingSeatUpdate" {
		t.Fatalf("expected FishingSeatUpdate after Spirit Surge Guard, got %s", frSync.TypeName)
	}
	var suGuard fishingpb.FishingSeatUpdate
	_ = proto.Unmarshal(frSync.Payload, &suGuard)
	if suGuard.Seat.SpiritEnergy != 18 {
		t.Fatalf("expected SpiritEnergy=18 after Spirit Surge Guard, got %d", suGuard.Seat.SpiritEnergy)
	}

	atk1 := sv.Manager().TriggerBossAttackNow(room1)
	if atk1 == nil || atk1.BossExposedPct != 35 || atk1.GuardedCount != 1 || atk1.TotalActiveSeats != 1 {
		t.Fatalf("expected full-table parry to trigger +35%% Boss Expose, got %+v", atk1)
	}
	_ = ws1.readFrame(t) // BossAttackBroadcast

	// Fire and hit the exposed Boss -> verify HitExposedBoss=true!
	ws1.sendProto(t, &fishingpb.FishingFireRequest{ClientShotSeq: 1, AimAngleDeg: 90, TargetFishId: boss.FishId})
	var fireB fishingpb.FishingFireBroadcast
	for {
		fr := ws1.readFrame(t)
		if fr.TypeName == "fishing.FishingFireBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &fireB)
			break
		}
	}
	ws1.sendProto(t, &fishingpb.FishingHitRequest{BulletId: fireB.BulletId, FishId: boss.FishId})
	var capBoss fishingpb.FishingCaptureBroadcast
	for {
		fr := ws1.readFrame(t)
		if fr.TypeName == "fishing.FishingCaptureBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &capBoss)
			break
		}
	}
	if !capBoss.HitExposedBoss {
		t.Fatalf("expected HitExposedBoss=true when hitting exposed Boss, got %+v", &capBoss)
	}

	// 4. Rotation Mode 1: Clone Frenzy (vote cannon 5 + skill THUNDER -> immediate finalize -> mirror cannon 5 & 50% THUNDER cost!)
	jClone := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 70002, "display_name": "克隆道友", "portrait_index": 1, "sea_zone": 1,
		"rotation_mode": uint32(fishingpb.RotationMode_ROTATION_MODE_CLONE_FRENZY), "allow_bots": false,
	})
	roomClone := uint64(jClone["room_id"].(float64))
	wsClone := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(jClone["battle_ws_port"].(float64))))
	defer wsClone.conn.Close()
	pc, _ := base64.StdEncoding.DecodeString(jClone["ticket_payload"].(string))
	sc, _ := base64.StdEncoding.DecodeString(jClone["ticket_signature"].(string))
	wsClone.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: roomClone, PlayerId: 70002, DisplayName: "克隆道友", TicketPayload: pc, TicketSignature: sc,
	})
	fvc := wsClone.readFrame(t)
	var vc fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fvc.Payload, &vc)
	if vc.Snapshot.ActiveRotation == nil || !vc.Snapshot.ActiveRotation.CloneVoting {
		t.Fatalf("expected Clone Frenzy room to start in voting phase, got %+v", vc.Snapshot.ActiveRotation)
	}
	// Vote for Cannon 5 + Skill SURGE (no bag item consumes so cost discount is purely coin-based!)
	wsClone.sendProto(t, &fishingpb.FishingCloneVoteRequest{CannonId: 5, Skill: fishingpb.FishingSkillType_SKILL_SURGE})
	var rotFin fishingpb.FishingRotationBroadcast
	mirroredCannon := uint32(0)
	for tries := 0; tries < 6; tries++ {
		fr := wsClone.readFrame(t)
		if fr.TypeName == "fishing.FishingSeatUpdate" {
			var su fishingpb.FishingSeatUpdate
			_ = proto.Unmarshal(fr.Payload, &su)
			mirroredCannon = su.Seat.CannonId
		} else if fr.TypeName == "fishing.FishingRotationBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &rotFin)
			break
		}
	}
	if rotFin.Rotation == nil || rotFin.Rotation.CloneVoting || rotFin.Rotation.CloneCannonId != 5 || mirroredCannon != 5 {
		t.Fatalf("expected Clone vote auto-finalize to cannon 5, got rot=%+v mirrored=%d", rotFin.Rotation, mirroredCannon)
	}
	// Force Metal affix (no skill cost discount) so SURGE base cost 40 -> Clone Frenzy 50% off -> 20 coins!
	sv.Manager().SetRoomWeeklyAffixForTest(roomClone, fishingpb.WeeklyTideAffix_TIDE_AFFIX_METAL_SHARP)
	coinsBeforeSurge := vc.Snapshot.Seats[0].Coins
	wsClone.sendProto(t, &fishingpb.FishingCastSkillRequest{Skill: fishingpb.FishingSkillType_SKILL_SURGE})
	var skSurge fishingpb.FishingSkillBroadcast
	for {
		fr := wsClone.readFrame(t)
		if fr.TypeName == "fishing.FishingSkillBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &skSurge)
			break
		}
	}
	// Spent = 20, plus any fish captures from SURGE
	var surgeCapCoins int64
	for _, c := range skSurge.Captures {
		surgeCapCoins += c.RewardCoins
	}
	netSpent := coinsBeforeSurge + surgeCapCoins - skSurge.RemainingCoins
	if netSpent != 20 {
		t.Fatalf("expected Clone Frenzy 50%% off SURGE cost=20, got netSpent=%d", netSpent)
	}

	// 5. Rotation Mode 2: Polarity Tide (Yang small fish 2x -> FlipPolarityNow -> Yin Boss/large 2x) + Mode 3 Koi Escort HP drop + Mode 4 Faction Leyline
	jPol := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 70003, "display_name": "阴阳道友", "portrait_index": 2, "sea_zone": 1,
		"rotation_mode": uint32(fishingpb.RotationMode_ROTATION_MODE_POLARITY_TIDE), "allow_bots": false,
	})
	roomPol := uint64(jPol["room_id"].(float64))
	flip := sv.Manager().FlipPolarityNow(roomPol)
	if flip == nil || flip.Rotation.ActivePolarity != 2 {
		t.Fatalf("expected Polarity flip from Yang(1) to Yin(2), got %+v", flip)
	}

	// Mode 3: Koi Escort HP starts at 100, unguarded Boss attack drops it to 80!
	jKoi := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 70004, "display_name": "护鲤道友", "portrait_index": 3, "sea_zone": 1,
		"rotation_mode": uint32(fishingpb.RotationMode_ROTATION_MODE_KOI_ESCORT), "allow_bots": false,
	})
	roomKoi := uint64(jKoi["room_id"].(float64))
	wsKoi := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(jKoi["battle_ws_port"].(float64))))
	defer wsKoi.conn.Close()
	pk, _ := base64.StdEncoding.DecodeString(jKoi["ticket_payload"].(string))
	sk, _ := base64.StdEncoding.DecodeString(jKoi["ticket_signature"].(string))
	wsKoi.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: roomKoi, PlayerId: 70004, DisplayName: "护鲤道友", TicketPayload: pk, TicketSignature: sk,
	})
	_ = wsKoi.readFrame(t)
	_ = sv.Manager().SpawnBossNow(roomKoi)
	_ = wsKoi.readFrame(t)
	_ = sv.Manager().TriggerBossAttackNow(roomKoi)
	_ = wsKoi.readFrame(t) // BossAttackBroadcast
	frEscort := wsKoi.readFrame(t)
	if frEscort.TypeName != "fishing.FishingRotationBroadcast" {
		t.Fatalf("expected FishingRotationBroadcast after unguarded Koi Escort Boss hit, got %s", frEscort.TypeName)
	}
	var koiRot fishingpb.FishingRotationBroadcast
	_ = proto.Unmarshal(frEscort.Payload, &koiRot)
	if koiRot.Rotation.EscortHp != 80 {
		t.Fatalf("expected Koi Escort HP=80 after unguarded Boss wave, got %d", koiRot.Rotation.EscortHp)
	}

	// Mode 4: Faction Leyline (Guan Yu portrait=6 -> Three Kingdoms faction score increments on capture!)
	jLey := postJSON(t, baseURL+"/api/fishing/join-sea", map[string]any{
		"player_id": 70005, "display_name": "灵脉先锋", "portrait_index": 6, "sea_zone": 1,
		"rotation_mode": uint32(fishingpb.RotationMode_ROTATION_MODE_FACTION_LEYLINE), "allow_bots": false,
	})
	roomLey := uint64(jLey["room_id"].(float64))
	wsLey := dialWS(t, fmt.Sprintf("127.0.0.1:%d", uint32(jLey["battle_ws_port"].(float64))))
	defer wsLey.conn.Close()
	pl, _ := base64.StdEncoding.DecodeString(jLey["ticket_payload"].(string))
	sl, _ := base64.StdEncoding.DecodeString(jLey["ticket_signature"].(string))
	wsLey.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: roomLey, PlayerId: 70005, DisplayName: "灵脉先锋", PortraitIndex: 6, TicketPayload: pl, TicketSignature: sl,
	})
	fvl := wsLey.readFrame(t)
	var vl fishingpb.FishingTokenVerifyResponse
	_ = proto.Unmarshal(fvl.Payload, &vl)
	fishLey := vl.Snapshot.Fishes[0]
	wsLey.sendProto(t, &fishingpb.FishingFireRequest{ClientShotSeq: 1, AimAngleDeg: 90, TargetFishId: fishLey.FishId})
	var fireL fishingpb.FishingFireBroadcast
	for {
		fr := wsLey.readFrame(t)
		if fr.TypeName == "fishing.FishingFireBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &fireL)
			break
		}
	}
	wsLey.sendProto(t, &fishingpb.FishingHitRequest{BulletId: fireL.BulletId, FishId: fishLey.FishId})
	var leyRot fishingpb.FishingRotationBroadcast
	for {
		fr := wsLey.readFrame(t)
		if fr.TypeName == "fishing.FishingRotationBroadcast" {
			_ = proto.Unmarshal(fr.Payload, &leyRot)
			break
		}
	}
	if len(leyRot.Rotation.FactionLeylineScores) != 3 || leyRot.Rotation.FactionLeylineScores[0] == 0 {
		t.Fatalf("expected Three Kingdoms faction leyline score > 0, got %+v", leyRot.Rotation.FactionLeylineScores)
	}
}
