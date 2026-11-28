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

type joinRespJSON struct {
	Code            int    `json:"code"`
	RoomID          uint64 `json:"room_id"`
	SeatIndex       uint32 `json:"seat_index"`
	BattleTCPPort   uint32 `json:"battle_tcp_port"`
	BattleWSPort    uint32 `json:"battle_ws_port"`
	BattleWSTLS     bool   `json:"battle_ws_tls"`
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
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode join-sea json: %v", err)
	}
	if out.Code != 0 {
		t.Fatalf("join-sea returned error code %d", out.Code)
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
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("ws handshake write: %v", err)
	}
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
	payload, err := codec.EncodeMessage(msg)
	if err != nil {
		t.Fatalf("encode proto: %v", err)
	}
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
	if _, err := c.conn.Write(append(hdr, masked...)); err != nil {
		t.Fatalf("ws write: %v", err)
	}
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
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			t.Fatalf("ws read ext16: %v", err)
		}
		length = int(binary.BigEndian.Uint16(ext[:]))
	}
	raw := make([]byte, length)
	if _, err := io.ReadFull(c.br, raw); err != nil {
		t.Fatalf("ws read payload: %v", err)
	}
	frame, _, err := codec.DecodeFrameBytes(raw)
	if err != nil {
		t.Fatalf("decode muduo in ws: %v", err)
	}
	return frame
}

func TestFourPlayerCrossPlatformTableAndSettlement(t *testing.T) {
	ledger := platform.NewMemoryBridge(20000)
	sv := server.New(server.Config{
		HTTPAddr:    "127.0.0.1:0",
		TCPAddr:     "127.0.0.1:0",
		WSAddr:      "127.0.0.1:0",
		PublicHost:  "127.0.0.1",
		PublicWSTLS: false,
		Platform:    ledger,
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()

	baseURL := "http://" + sv.HTTPAddr()

	// 4 players across PC(TCP), Android/iOS(TCP), WebGL(WS), WeChat(WS) join the SAME 4-seat table
	j1 := joinSeaHTTP(t, baseURL, 10001, "PC道长", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), 0)
	j2 := joinSeaHTTP(t, baseURL, 10002, "微信渔仙", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), 0)
	j3 := joinSeaHTTP(t, baseURL, 10003, "iOS灵童", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), j1.RoomID)
	j4 := joinSeaHTTP(t, baseURL, 10004, "WebGL散仙", uint32(fishingpb.FishingSeaZone_SEA_SHALLOW), j1.RoomID)

	if j1.RoomID != j2.RoomID || j1.RoomID != j3.RoomID || j1.RoomID != j4.RoomID {
		t.Fatalf("expected all 4 players packed in same table, got %d/%d/%d/%d", j1.RoomID, j2.RoomID, j3.RoomID, j4.RoomID)
	}

	// Verify /api/fishing/rooms reports 4/4 occupied
	resp, err := http.Get(baseURL + "/api/fishing/rooms?sea_zone=1")
	if err != nil {
		t.Fatalf("list rooms: %v", err)
	}
	var listOut struct {
		Rooms []struct {
			RoomID        uint64 `json:"room_id"`
			OccupiedSeats int    `json:"occupied_seats"`
		} `json:"rooms"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listOut)
	resp.Body.Close()
	if len(listOut.Rooms) != 1 || listOut.Rooms[0].OccupiedSeats != 4 {
		t.Fatalf("expected 1 room with 4 seats occupied, got %+v", listOut.Rooms)
	}

	// Player 1 connects over native TCP
	tcpConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", j1.BattleTCPPort), 3*time.Second)
	if err != nil {
		t.Fatalf("tcp dial: %v", err)
	}
	defer tcpConn.Close()

	p1Payload, _ := base64.StdEncoding.DecodeString(j1.TicketPayload)
	p1Sig, _ := base64.StdEncoding.DecodeString(j1.TicketSignature)
	rawVerify1, _ := codec.EncodeMessage(&fishingpb.FishingTokenVerifyRequest{
		RoomId: j1.RoomID, PlayerId: 10001, DisplayName: "PC道长",
		TicketPayload: p1Payload, TicketSignature: p1Sig,
	})
	_, _ = tcpConn.Write(rawVerify1)
	f1, err := codec.ReadStreamFrame(tcpConn)
	if err != nil {
		t.Fatalf("tcp read verify resp: %v", err)
	}
	var v1 fishingpb.FishingTokenVerifyResponse
	if err := proto.Unmarshal(f1.Payload, &v1); err != nil || !v1.Success || len(v1.Snapshot.Fishes) == 0 {
		t.Fatalf("player1 verify failed: %v %+v", err, &v1)
	}
	targetFish := v1.Snapshot.Fishes[0]

	// Player 2 connects over Binary WebSocket (WeChat Mini-Game / WebGL path)
	ws := dialWS(t, fmt.Sprintf("127.0.0.1:%d", j2.BattleWSPort))
	defer ws.conn.Close()

	p2Payload, _ := base64.StdEncoding.DecodeString(j2.TicketPayload)
	p2Sig, _ := base64.StdEncoding.DecodeString(j2.TicketSignature)
	ws.sendProto(t, &fishingpb.FishingTokenVerifyRequest{
		RoomId: j2.RoomID, PlayerId: 10002, DisplayName: "微信渔仙",
		TicketPayload: p2Payload, TicketSignature: p2Sig,
	})
	wsVerifyFrame := ws.readFrame(t)
	var v2 fishingpb.FishingTokenVerifyResponse
	if err := proto.Unmarshal(wsVerifyFrame.Payload, &v2); err != nil || !v2.Success {
		t.Fatalf("player2 ws verify failed: %v %+v", err, &v2)
	}

	// Player 1 receives SeatUpdate for Player 2
	_ = tcpConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	seatUpdFrame, err := codec.ReadStreamFrame(tcpConn)
	if err != nil || seatUpdFrame.TypeName != "fishing.FishingSeatUpdate" {
		t.Fatalf("expected SeatUpdate on TCP, got %q err=%v", seatUpdFrame.TypeName, err)
	}

	// Player 1 fires -> Player 2 receives FireBroadcast -> Player 1 hits -> both receive CaptureBroadcast
	rawFire, _ := codec.EncodeMessage(&fishingpb.FishingFireRequest{
		ClientShotSeq: 1, AimAngleDeg: 62.5, TargetFishId: targetFish.FishId,
	})
	_, _ = tcpConn.Write(rawFire)
	p1Fire, _ := codec.ReadStreamFrame(tcpConn)
	p2Fire := ws.readFrame(t)
	if p1Fire.TypeName != "fishing.FishingFireBroadcast" || p2Fire.TypeName != "fishing.FishingFireBroadcast" {
		t.Fatalf("expected FireBroadcast on both peers, got %s & %s", p1Fire.TypeName, p2Fire.TypeName)
	}
	var fireBcast fishingpb.FishingFireBroadcast
	_ = proto.Unmarshal(p1Fire.Payload, &fireBcast)

	rawHit, _ := codec.EncodeMessage(&fishingpb.FishingHitRequest{
		BulletId: fireBcast.BulletId, FishId: targetFish.FishId,
	})
	_, _ = tcpConn.Write(rawHit)
	_, _ = codec.ReadStreamFrame(tcpConn)
	p2Cap := ws.readFrame(t)
	var capBcast fishingpb.FishingCaptureBroadcast
	_ = proto.Unmarshal(p2Cap.Payload, &capBcast)
	if !capBcast.Captured || capBcast.RewardCoins <= 0 {
		t.Fatalf("expected authoritative capture payout, got %+v", &capBcast)
	}

	// Player 1 leaves table -> settlement committed back to decoupled PlatformBridge!
	rawLeave, _ := codec.EncodeMessage(&fishingpb.FishingLeaveTableRequest{RoomId: j1.RoomID})
	_, _ = tcpConn.Write(rawLeave)
	leaveFrame, _ := codec.ReadStreamFrame(tcpConn)
	if leaveFrame.TypeName != "fishing.FishingLeaveTableResponse" {
		t.Fatalf("expected FishingLeaveTableResponse, got %s", leaveFrame.TypeName)
	}
	persisted, _ := ledger.LoadBalance(context.Background(), 10001)
	if persisted != capBcast.PlayerCoins {
		t.Fatalf("expected settled balance %d in platform bridge, got %d", capBcast.PlayerCoins, persisted)
	}
}
