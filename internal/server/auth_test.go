package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"buyu_fishing/internal/server"
)

func authedPost(t *testing.T, url, token, internalKey string, payload any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if internalKey != "" {
		req.Header.Set("X-Internal-Key", internalKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestProductionModeRefusesDevDefaults(t *testing.T) {
	sv := server.New(server.Config{HTTPAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0", WSAddr: "127.0.0.1:0", TicketSecret: server.DevTicketSecret, InternalKey: "k"})
	if err := sv.Start(); err == nil {
		sv.Close()
		t.Fatal("production start must fail with the dev ticket secret")
	}
	sv2 := server.New(server.Config{HTTPAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0", WSAddr: "127.0.0.1:0", TicketSecret: "prod-secret-0123456789"})
	if err := sv2.Start(); err == nil {
		sv2.Close()
		t.Fatal("production start must fail without an internal key")
	}
}

func TestSessionTokenBindsPlayerIdentity(t *testing.T) {
	const key = "ops-key-123"
	sv := server.New(server.Config{
		HTTPAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0", WSAddr: "127.0.0.1:0",
		TicketSecret: "prod-secret-0123456789", InternalKey: key,
	})
	if err := sv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sv.Close()
	base := "http://" + sv.HTTPAddr()

	// Login ignores a claimed player_id without a token and allocates a fresh guest.
	_, victim := authedPost(t, base+"/api/player/login", "", "", map[string]any{"display_name": "victim"})
	victimID := uint64(victim["player_id"].(float64))
	_, attacker := authedPost(t, base+"/api/player/login", "", "", map[string]any{"player_id": victimID})
	attackerID := uint64(attacker["player_id"].(float64))
	attackerTok := attacker["session_token"].(string)
	if attackerID == victimID || attackerTok == "" {
		t.Fatalf("login must not hand out an existing account: victim=%d attacker=%d", victimID, attackerID)
	}

	if code, _ := authedPost(t, base+"/api/shop/buy", "", "", map[string]any{"player_id": victimID, "shop_id": "shop_ice"}); code != http.StatusUnauthorized {
		t.Fatalf("tokenless meta call must be 401, got %d", code)
	}
	if code, _ := authedPost(t, base+"/api/shop/buy", attackerTok, "", map[string]any{"player_id": victimID, "shop_id": "shop_ice"}); code != http.StatusForbidden {
		t.Fatalf("acting as another player must be 403, got %d", code)
	}
	if code, _ := authedPost(t, base+"/api/fishing/join-sea", attackerTok, "", map[string]any{"player_id": victimID, "sea_zone": 1}); code != http.StatusForbidden {
		t.Fatalf("ticket for another player must be 403, got %d", code)
	}
	// Body without player_id is filled from the token.
	if code, out := authedPost(t, base+"/api/shop/buy", attackerTok, "", map[string]any{"shop_id": "shop_ice"}); code != http.StatusOK || out["code"].(float64) != 0 {
		t.Fatalf("own purchase should succeed, got %d %+v", code, out)
	}
	// Re-login with the token keeps the same account.
	if _, again := authedPost(t, base+"/api/player/login", attackerTok, "", map[string]any{}); uint64(again["player_id"].(float64)) != attackerID {
		t.Fatalf("token login must resume the same player")
	}

	if code, _ := authedPost(t, base+"/api/monetization/payment-reversal", "", "", map[string]any{"client_request_id": "x"}); code != http.StatusUnauthorized {
		t.Fatalf("internal endpoint without key must be 401, got %d", code)
	}
	if code, _ := authedPost(t, base+"/api/monetization/payment-reversal", "", key, map[string]any{"client_request_id": "x"}); code != http.StatusOK {
		t.Fatalf("internal endpoint with key must pass auth, got %d", code)
	}

	// Production forces receipts: an entitlement without a store receipt is refused.
	if _, out := authedPost(t, base+"/api/monetization/unlock-entitlement", attackerTok, "", map[string]any{"entitlement_id": "dlc_host_party_pack"}); out["code"].(float64) != 402 {
		t.Fatalf("paid entitlement without receipt must be 402, got %+v", out)
	}
	// A receipt can be redeemed once only, even under a new client_request_id.
	buy := func(reqID string) map[string]any {
		_, out := authedPost(t, base+"/api/monetization/unlock-entitlement", attackerTok, "", map[string]any{
			"entitlement_id": "dlc_host_party_pack", "platform_channel": "steam", "receipt_token": "steam-receipt-abcdef", "client_request_id": reqID,
		})
		return out
	}
	if out := buy("r1"); out["code"].(float64) != 0 {
		t.Fatalf("first redemption should succeed: %+v", out)
	}
	if out := buy("r1"); out["idempotent_replay"] != true {
		t.Fatalf("same request id must replay: %+v", out)
	}
	if out := buy("r2"); out["code"].(float64) != 409 {
		t.Fatalf("reused receipt must be rejected: %+v", out)
	}
}
