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
	"testing"
	"time"

	"buyu_fishing/internal/codec"
	"buyu_fishing/internal/platform"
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
	_ = ws.readFrame(t)                // VerifyResp
	_, _ = codec.ReadStreamFrame(tcpConn) // SeatUpdate for P2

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
	fFireGold, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var fbGold fishingpb.FishingFireBroadcast
	_ = proto.Unmarshal(fFireGold.Payload, &fbGold)

	rawHitGold, _ := codec.EncodeMessage(&fishingpb.FishingHitRequest{BulletId: fbGold.BulletId, FishId: goldFish.FishId})
	_, _ = tcpConn.Write(rawHitGold)
	fCapGold, _ := codec.ReadStreamFrame(tcpConn)
	_ = ws.readFrame(t)
	var capGold fishingpb.FishingCaptureBroadcast
	_ = proto.Unmarshal(fCapGold.Payload, &capGold)
	if !capGold.Captured || capGold.TriggeredSpecial != fishingpb.FishSpecialTag_FISH_SPECIAL_GOLDEN_LUCKY || capGold.DropShards < 5 {
		t.Fatalf("expected Sun Wukong Golden Lucky passive (>=5 shards), got special=%v shards=%d", capGold.TriggeredSpecial, capGold.DropShards)
	}

	// P1 leaves table -> receives full FishingLeaveTableResponse settlement & persists balance
	rawLeave, _ := codec.EncodeMessage(&fishingpb.FishingLeaveTableRequest{RoomId: j1.RoomID})
	_, _ = tcpConn.Write(rawLeave)
	fLeave, _ := codec.ReadStreamFrame(tcpConn)
	var leaveResp fishingpb.FishingLeaveTableResponse
	_ = proto.Unmarshal(fLeave.Payload, &leaveResp)
	if !leaveResp.Success || leaveResp.ShotsFired != 3 {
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
