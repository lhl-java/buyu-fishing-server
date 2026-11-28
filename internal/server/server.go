package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"buyu_fishing/internal/codec"
	"buyu_fishing/internal/platform"
	"buyu_fishing/internal/room"
	fishingpb "buyu_fishing/pb"
	"google.golang.org/protobuf/proto"
)

type Config struct {
	HTTPAddr     string
	TCPAddr      string
	WSAddr       string
	PublicHost   string
	PublicWSTLS  bool
	TicketSecret string
	Platform     platform.Bridge
}

type Server struct {
	cfg     Config
	manager *room.Manager

	httpLn net.Listener
	tcpLn  net.Listener
	wsLn   net.Listener
	httpSv *http.Server
	wsSv   *http.Server
}

func New(cfg Config) *Server {
	if cfg.PublicHost == "" {
		cfg.PublicHost = "127.0.0.1"
	}
	return &Server{
		cfg:     cfg,
		manager: room.NewManager(cfg.TicketSecret, cfg.Platform),
	}
}

func (s *Server) Manager() *room.Manager { return s.manager }

func (s *Server) Start() error {
	var err error
	if s.httpLn, err = net.Listen("tcp", s.cfg.HTTPAddr); err != nil {
		return fmt.Errorf("listen http %s: %w", s.cfg.HTTPAddr, err)
	}
	if s.tcpLn, err = net.Listen("tcp", s.cfg.TCPAddr); err != nil {
		_ = s.httpLn.Close()
		return fmt.Errorf("listen tcp %s: %w", s.cfg.TCPAddr, err)
	}
	if s.wsLn, err = net.Listen("tcp", s.cfg.WSAddr); err != nil {
		_ = s.httpLn.Close()
		_ = s.tcpLn.Close()
		return fmt.Errorf("listen ws %s: %w", s.cfg.WSAddr, err)
	}

	httpMux := http.NewServeMux()
	httpMux.HandleFunc("/api/server-list", s.handleServerList)
	httpMux.HandleFunc("/api/fishing/rooms", s.handleListRoomsHTTP)
	httpMux.HandleFunc("/api/fishing/join-sea", s.handleJoinSeaHTTP)
	httpMux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	s.httpSv = &http.Server{Handler: withCORS(httpMux)}

	wsMux := http.NewServeMux()
	wsMux.HandleFunc("/ws", s.handleWSConnection)
	s.wsSv = &http.Server{Handler: wsMux}

	go func() {
		if err := s.httpSv.Serve(s.httpLn); err != nil && err != http.ErrServerClosed {
			log.Printf("http server stopped: %v", err)
		}
	}()
	go s.acceptTCPLoop()
	go func() {
		if err := s.wsSv.Serve(s.wsLn); err != nil && err != http.ErrServerClosed {
			log.Printf("ws server stopped: %v", err)
		}
	}()
	return nil
}

func (s *Server) HTTPAddr() string { return s.httpLn.Addr().String() }
func (s *Server) TCPPort() uint32  { return uint32(s.tcpLn.Addr().(*net.TCPAddr).Port) }
func (s *Server) WSPort() uint32   { return uint32(s.wsLn.Addr().(*net.TCPAddr).Port) }

func (s *Server) Close() {
	s.manager.Stop()
	if s.httpSv != nil {
		_ = s.httpSv.Close()
	}
	if s.wsSv != nil {
		_ = s.wsSv.Close()
	}
	if s.tcpLn != nil {
		_ = s.tcpLn.Close()
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleServerList(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{
		"zones": []map[string]any{
			{"zone_id": 1, "name": "灵海一区 · 蓬莱仙港", "status": "OPEN", "load_level": "SMOOTH", "recommended": true},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleListRoomsHTTP(w http.ResponseWriter, r *http.Request) {
	var seaFilter uint32
	if raw := r.URL.Query().Get("sea_zone"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			seaFilter = uint32(v)
		}
	}
	rooms := s.manager.ListRooms(seaFilter)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"rooms": rooms})
}

type joinSeaHTTPReq struct {
	PlayerID        uint64 `json:"player_id"`
	DisplayName     string `json:"display_name"`
	PortraitIndex   uint32 `json:"portrait_index"`
	SeaZone         uint32 `json:"sea_zone"`
	PreferredRoomID uint64 `json:"preferred_room_id"`
}

type joinSeaHTTPResp struct {
	Code              int    `json:"code"`
	Error             string `json:"error,omitempty"`
	RoomID            uint64 `json:"room_id"`
	SeaZone           uint32 `json:"sea_zone"`
	SeatIndex         uint32 `json:"seat_index"`
	BattleHost        string `json:"battle_host"`
	BattleTCPPort     uint32 `json:"battle_tcp_port"`
	BattleWSPort      uint32 `json:"battle_ws_port"`
	BattleWSTLS       bool   `json:"battle_ws_tls"`
	TicketPayloadB64  string `json:"ticket_payload"`
	TicketSigB64      string `json:"ticket_signature"`
	TicketDeadlineSec int64  `json:"ticket_deadline_sec"`
}

func (s *Server) handleJoinSeaHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var body joinSeaHTTPReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.PlayerID == 0 {
		body.PlayerID = uint64(time.Now().UnixNano() & 0x7FFFFFFF)
	}
	res, err := s.manager.AllocateSeat(r.Context(), &fishingpb.JoinSeaRequest{
		PlayerId:        body.PlayerID,
		DisplayName:     body.DisplayName,
		PortraitIndex:   body.PortraitIndex,
		SeaZone:         fishingpb.FishingSeaZone(body.SeaZone),
		PreferredRoomId: body.PreferredRoomID,
	}, s.cfg.PublicHost, s.TCPPort(), s.WSPort())
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(joinSeaHTTPResp{Code: 500, Error: err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(joinSeaHTTPResp{
		Code:              0,
		RoomID:            res.RoomId,
		SeaZone:           uint32(res.SeaZone),
		SeatIndex:         res.SeatIndex,
		BattleHost:        res.BattleHost,
		BattleTCPPort:     res.BattleTcpPort,
		BattleWSPort:      res.BattleWsPort,
		BattleWSTLS:       s.cfg.PublicWSTLS,
		TicketPayloadB64:  base64.StdEncoding.EncodeToString(res.TicketPayload),
		TicketSigB64:      base64.StdEncoding.EncodeToString(res.TicketSignature),
		TicketDeadlineSec: res.TicketDeadlineSec,
	})
}

func (s *Server) acceptTCPLoop() {
	for {
		conn, err := s.tcpLn.Accept()
		if err != nil {
			return
		}
		go s.serveTCPConn(conn)
	}
}

type tcpSender struct {
	mu   sync.Mutex
	conn net.Conn
}

func (t *tcpSender) SendProto(msg proto.Message) error {
	raw, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, err = t.conn.Write(raw)
	return err
}

func (t *tcpSender) Close() error { return t.conn.Close() }

type wsSender struct {
	ws *codec.WSConn
}

func (w *wsSender) SendProto(msg proto.Message) error {
	raw, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	return w.ws.WriteBinaryMessage(raw)
}

func (w *wsSender) Close() error { return w.ws.Close() }

func (s *Server) serveTCPConn(conn net.Conn) {
	defer conn.Close()
	sender := &tcpSender{conn: conn}
	s.runSessionLoop(sender, func() (codec.Frame, error) {
		return codec.ReadStreamFrame(conn)
	})
}

func (s *Server) handleWSConnection(w http.ResponseWriter, r *http.Request) {
	ws, err := codec.UpgradeWebSocket(w, r)
	if err != nil {
		return
	}
	defer ws.Close()
	sender := &wsSender{ws: ws}
	s.runSessionLoop(sender, func() (codec.Frame, error) {
		msg, err := ws.ReadBinaryMessage()
		if err != nil {
			return codec.Frame{}, err
		}
		frame, _, err := codec.DecodeFrameBytes(msg)
		return frame, err
	})
}

func (s *Server) runSessionLoop(sender room.Sender, nextFrame func() (codec.Frame, error)) {
	var activeRoom *room.Room
	var seatIdx uint32
	verified := false
	explicitLeave := false
	defer func() {
		if verified {
			s.manager.Detach(activeRoom, seatIdx, sender, explicitLeave)
		}
	}()

	for {
		frame, err := nextFrame()
		if err != nil {
			return
		}

		if !verified {
			if frame.TypeName != "fishing.FishingTokenVerifyRequest" && frame.TypeName != "FishingTokenVerifyRequest" {
				_ = sender.SendProto(&fishingpb.FishingErrorNotify{Code: 401, Message: "expected FishingTokenVerifyRequest first"})
				return
			}
			var req fishingpb.FishingTokenVerifyRequest
			if err := proto.Unmarshal(frame.Payload, &req); err != nil {
				return
			}
			r, idx, resp := s.manager.VerifyAndAttach(&req, sender)
			_ = sender.SendProto(resp)
			if !resp.Success {
				return
			}
			activeRoom = r
			seatIdx = idx
			verified = true
			continue
		}

		switch frame.TypeName {
		case "fishing.FishingHeartbeatRequest", "FishingHeartbeatRequest":
			var req fishingpb.FishingHeartbeatRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				_ = sender.SendProto(&fishingpb.FishingHeartbeatResponse{
					Seq:          req.Seq,
					ServerTimeMs: uint64(time.Now().UnixMilli()),
				})
			}
		case "fishing.FishingFireRequest", "FishingFireRequest":
			var req fishingpb.FishingFireRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				if errMsg, ok := s.manager.HandleFire(activeRoom, seatIdx, &req); !ok && errMsg != nil {
					_ = sender.SendProto(errMsg)
				}
			}
		case "fishing.FishingHitRequest", "FishingHitRequest":
			var req fishingpb.FishingHitRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				s.manager.HandleHit(activeRoom, seatIdx, &req)
			}
		case "fishing.FishingSwitchCannonRequest", "FishingSwitchCannonRequest":
			var req fishingpb.FishingSwitchCannonRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				s.manager.HandleSwitchCannon(activeRoom, seatIdx, &req)
			}
		case "fishing.FishingCastSkillRequest", "FishingCastSkillRequest":
			var req fishingpb.FishingCastSkillRequest
			if proto.Unmarshal(frame.Payload, &req) == nil {
				if errMsg := s.manager.HandleCastSkill(activeRoom, seatIdx, &req); errMsg != nil {
					_ = sender.SendProto(errMsg)
				}
			}
		case "fishing.FishingLeaveTableRequest", "FishingLeaveTableRequest":
			explicitLeave = true
			finalCoins := s.manager.Detach(activeRoom, seatIdx, sender, true)
			verified = false
			_ = sender.SendProto(&fishingpb.FishingLeaveTableResponse{Success: true, FinalCoins: finalCoins})
			return
		}
	}
}
