package server

import (
	"net/http"
	"strconv"
)

func (s *Server) handleTableExtras(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	rid, _ := strconv.ParseUint(r.URL.Query().Get("room_id"), 10, 64)
	if pid == 0 {
		writeJSON(w, map[string]any{"code": 400, "error": "player_id is required"})
		return
	}
	snap, err := s.manager.GetTableExtras(rid, pid)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "extras": snap})
}

func (s *Server) handleFireSuperWeapon(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RoomID      uint64  `json:"room_id"`
		PlayerID    uint64  `json:"player_id"`
		AimAngleDeg float32 `json:"aim_angle_deg"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, err := s.manager.FireDragonLaser(req.RoomID, req.PlayerID, req.AimAngleDeg)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "result": res})
}

func (s *Server) handleRoguePick(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RoomID   uint64 `json:"room_id"`
		PlayerID uint64 `json:"player_id"`
		PerkID   string `json:"perk_id"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	spec, active, err := s.manager.PickRoguePerk(req.RoomID, req.PlayerID, req.PerkID)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{
		"code":         0,
		"picked":       spec,
		"active_perks": active,
		"message":      "已激活局内免费词条「" + spec.Title + "」（离桌自动清零）",
	})
}

func (s *Server) handleBonusGameAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RoomID   uint64 `json:"room_id"`
		PlayerID uint64 `json:"player_id"`
		Action   string `json:"action"` // "pick_egg" or "cash_out"
		EggIndex int    `json:"egg_index"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	res, err := s.manager.ActBonusEggGame(req.RoomID, req.PlayerID, req.Action, req.EggIndex)
	if err != nil {
		writeJSON(w, map[string]any{"code": 400, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"code": 0, "result": res})
}
