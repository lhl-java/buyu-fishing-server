package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"buyu_fishing/internal/room"
	"buyu_fishing/internal/storage"
	fishingpb "buyu_fishing/pb"
)

func TestFreeLLMSlowBrainHotReloadCascadeAndMutationInterceptor(t *testing.T) {
	// 1. Verify paid models are strictly rejected when require_free_suffix=":free", and <think>/fences are stripped.
	spec := room.FreeLLMProviderSpec{
		ID:                "openrouter_free",
		Model:             "auto",
		FallbackModel:     "deepseek/deepseek-r1:free",
		RequireFreeSuffix: ":free",
	}
	chosen := room.SelectBestFreeModel(
		[]string{"openai/gpt-4o", "anthropic/claude-3.7-sonnet", "qwen/qwen2.5-72b:free", "deepseek/deepseek-r1:free"},
		spec,
		[]string{"deepseek-r1", "qwen2.5", "72b"},
	)
	if chosen != "deepseek/deepseek-r1:free" {
		t.Fatalf("expected strongest :free model deepseek/deepseek-r1:free, got %q", chosen)
	}
	rawThink := "<think>\nAnalyzing Boss expose window...\n</think>\n```json\n{\"stance\":\"all_in_boss\",\"bet_tier_bias\":2,\"coop_eagerness\":true,\"taunt_line\":\"破绽已开，斩龙！\"}\n```"
	cleaned := room.CleanLLMJSONResponse(rawThink, true, true)
	if strings.Contains(cleaned, "think") || strings.Contains(cleaned, "```") {
		t.Fatalf("expected think & fences stripped, got %q", cleaned)
	}

	// 2. Verify HTTP 429 cooldown cascade + mtime zero-restart hot-reload against mock OpenAI-compatible servers.
	var p1Hits atomic.Int32
	mock429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p1Hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer mock429.Close()

	mockFree2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{
					{"id": "paid/ultra-expensive"},
					{"id": "qwen3-32b:free"},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": "<think>plan</think>```json\n{\"stance\":\"all_in_boss\",\"bet_tier_bias\":2,\"coop_eagerness\":true,\"taunt_line\":\"青龙偃月，随我斩王！\"}\n```"}},
			},
		})
	}))
	defer mockFree2.Close()

	t.Setenv("TEST_FREE_LLM_KEY_1", "dummy-test-token-1")
	t.Setenv("TEST_FREE_LLM_KEY_2", "dummy-test-token-2")

	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "free_llm_providers.json")
	initialCfg := `{
  "version": 1,
  "directive_ttl_ms": 16000,
  "max_flight_latency_ms": 5000,
  "cooldown_on_429_sec": 60,
  "strip_think_blocks": true,
  "strip_markdown_fences": true,
  "capability_keywords_priority": ["qwen3", "llama-3.3"],
  "providers": [
    {"id":"p1_429","enabled":true,"base_url":"` + mock429.URL + `","api_key_env":"TEST_FREE_LLM_KEY_1","model":"llama-3.3-70b","fallback_model":"llama-3.3-70b","free_allow_prefixes":["llama-3.3"],"timeout_ms":1500},
    {"id":"p2_auto","enabled":true,"base_url":"` + mockFree2.URL + `","api_key_env":"TEST_FREE_LLM_KEY_2","model":"auto","fallback_model":"qwen2.5:free","require_free_suffix":":free","timeout_ms":1500}
  ]
}`
	if err := os.WriteFile(cfgFile, []byte(initialCfg), 0o644); err != nil {
		t.Fatal(err)
	}

	adv := room.NewFreeLLMAdvisor(cfgFile)
	snap := room.BattleSnapshot{RoomID: 1001, TimestampMs: 10000, BossAlive: true, BossExposed: true, MinBotCoins: 15000, MinBet: 10}
	dir := adv.QueryMacroDirective(t.Context(), snap)
	if dir.SourceID != "p2_auto" || dir.ModelUsed != "qwen3-32b:free" || dir.Stance != "all_in_boss" {
		t.Fatalf("expected cascade to p2_auto qwen3-32b:free all_in_boss, got %+v", dir)
	}
	if p1Hits.Load() != 1 {
		t.Fatalf("expected p1_429 hit once before cooling down, got %d", p1Hits.Load())
	}
	// Second query must skip cooling-down p1_429 completely!
	_ = adv.QueryMacroDirective(t.Context(), snap)
	if p1Hits.Load() != 1 {
		t.Fatalf("expected cooling-down p1_429 to be skipped, got %d hits", p1Hits.Load())
	}

	// File mtime hot-reload: edit model line in JSON -> zero-restart hot swap!
	updatedCfg := strings.ReplaceAll(initialCfg, `"model":"auto"`, `"model":"deepseek-r1-0528:free"`)
	if err := os.WriteFile(cfgFile, []byte(updatedCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(3 * time.Second)
	_ = os.Chtimes(cfgFile, future, future)

	dirHot := adv.QueryMacroDirective(t.Context(), snap)
	if dirHot.ModelUsed != "deepseek-r1-0528:free" {
		t.Fatalf("expected zero-restart mtime hot-reload to deepseek-r1-0528:free, got %q", dirHot.ModelUsed)
	}

	// 3. Verify Stale & Battlefield-Mutation Interceptor!
	// Case A: Flight exceeded max latency -> DISCARDED_EXPIRED
	_, outExp := room.ValidateAndInterceptDirective(dirHot, snap, snap, 10000+7000, 5000)
	if outExp != room.InterceptExpired {
		t.Fatalf("expected InterceptExpired, got %s", outExp)
	}
	// Case B: Boss died while async LLM was thinking -> RECTIFIED_ON_MUTATION from all_in_boss to sweep_swarm!
	liveBossDead := snap
	liveBossDead.BossAlive = false
	rectDir, outMut := room.ValidateAndInterceptDirective(dirHot, snap, liveBossDead, 10000+900, 5000)
	if outMut != room.InterceptMutated || rectDir.Stance != "sweep_swarm" {
		t.Fatalf("expected InterceptMutated -> sweep_swarm when Boss died in flight, got %s / %+v", outMut, rectDir)
	}
	// Case C: Boss started 2.5s shockwave counter-warning in flight -> RECTIFIED_ON_MUTATION to guard_counter!
	liveWarning := snap
	liveWarning.BossWarningActive = true
	guardDir, outWarn := room.ValidateAndInterceptDirective(dirHot, snap, liveWarning, 10000+600, 5000)
	if outWarn != room.InterceptMutated || guardDir.Stance != "guard_counter" {
		t.Fatalf("expected InterceptMutated -> guard_counter on sudden Boss warning, got %s / %+v", outWarn, guardDir)
	}
}

func TestV6SignatureModesMonetizationAxesAndProdWebhooks(t *testing.T) {
	tmpDir := t.TempDir()
	sv := New(Config{
		PublicWSPort: 443,
		PublicWSTLS:  true,
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		PublicHost:   "127.0.0.1",
		TicketSecret: "prod-grade-unit-test-secret-2026!!",
		InternalKey:  "internal-ops-secret-2026",
		SavePath:     filepath.Join(tmpDir, "players.json"),
		Dev:          true,
	})
	sv.Manager().Deterministic = true
	if err := sv.Start(); err != nil {
		t.Fatalf("server start failed: %v", err)
	}
	defer sv.Close()

	base := "http://" + sv.HTTPAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	postJSON := func(path string, body any, headers map[string]string) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// 1. Channel Login + Anti-Replay Nonce Verification + Free Default Companion Pet Check
	nonceHeaders := map[string]string{
		"X-Client-Nonce":     "nonce-login-0001",
		"X-Client-Timestamp": time.Now().Format("20060102"), // invalid epoch -> test valid unix timestamp below
	}
	_ = nonceHeaders
	validNonce := map[string]string{
		"X-Client-Nonce":     "nonce-login-unique-01",
		"X-Client-Timestamp": "1893040000", // within current 2026-12-29 clock? Let's use live Unix()
	}
	validNonce["X-Client-Timestamp"] = jsonNumberString(time.Now().Unix())

	stCode, loginOut := postJSON("/api/auth/channel-login", map[string]any{
		"channel":      "wechat",
		"auth_code":    "wx_code_alice_01",
		"display_name": "仙海小师妹",
	}, validNonce)
	if stCode != 200 || int(loginOut["code"].(float64)) != 0 {
		t.Fatalf("channel login failed: %d %+v", stCode, loginOut)
	}
	// Replaying exact same X-Client-Nonce must be blocked with 409!
	stReplay, _ := postJSON("/api/player/login", map[string]any{"display_name": "replay"}, validNonce)
	if stReplay != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate X-Client-Nonce replay, got %d", stReplay)
	}

	tok := loginOut["session_token"].(string)
	authHdr := map[string]string{"Authorization": "Bearer " + tok}
	profMap := loginOut["profile"].(map[string]any)
	pid := uint64(profMap["player_id"].(float64))

	// Verify 100% of players automatically receive free default 0-stat companion pet `cos_pet_default_xuangui`
	if sv.Store().GetEquippedCompanionPet(pid) != "cos_pet_default_xuangui" {
		t.Fatalf("expected default free companion pet cos_pet_default_xuangui, got %s", sv.Store().GetEquippedCompanionPet(pid))
	}

	// 2. 45s Interactive Tutorial + 3-Theme / Dual-Orientation Preference Persistence
	_, tutOut := postJSON("/api/player/tutorial", map[string]any{
		"action":      "skip",
		"theme":       "coc_cartoon",
		"orientation": "portrait",
	}, authHdr)
	if int(tutOut["code"].(float64)) != 0 {
		t.Fatalf("tutorial update failed: %+v", tutOut)
	}
	tProf := tutOut["profile"].(map[string]any)
	if tProf["tutorial_completed"] != true || tProf["preferred_theme"] != "coc_cartoon" || tProf["preferred_orientation"] != "portrait" {
		t.Fatalf("tutorial/theme/orientation not persisted: %+v", tProf)
	}

	// 3. Axe #1 (1-Match Companion Pet Trial -> Auto-Reclaimed on Settlement) + Signature #3 (90s Blitz & 6-Char Seed Duel)
	_, trialOut := postJSON("/api/monetization/start-match-trial", map[string]any{
		"cosmetic_id": "cos_pet_fortune_koi",
	}, authHdr)
	if int(trialOut["code"].(float64)) != 0 || sv.Store().GetEquippedCompanionPet(pid) != "cos_pet_fortune_koi" {
		t.Fatalf("expected 1-match pet trial cos_pet_fortune_koi active, got %+v", trialOut)
	}

	_, blitzStart := postJSON("/api/fishing/blitz/start", map[string]any{
		"sea_zone": 2,
	}, authHdr)
	if int(blitzStart["code"].(float64)) != 0 {
		t.Fatalf("blitz start failed: %+v", blitzStart)
	}
	blitzRoomID := uint64(blitzStart["room_id"].(float64))

	// Charge Four-Seas Dragon Soul Resonance to 100% and trigger Signature #1 Co-op Ultimate (solo Companion Pet parity!)
	for k := 0; k < 10; k++ {
		_, _ = sv.Manager().HandleFire(sv.Manager().FindRoomForTest(blitzRoomID), 0, nilAimReq())
	}
	_, ultOut := postJSON("/api/fishing/coop-ultimate", map[string]any{
		"room_id": blitzRoomID,
	}, authHdr)
	if int(ultOut["code"].(float64)) != 0 {
		t.Fatalf("expected Dragon Soul Co-op Ultimate to succeed, got %+v", ultOut)
	}

	// Settle 90s Blitz -> mints 6-char Seed Duel provocation code AND auto-reclaims 1-match trial!
	_, settleOut := postJSON("/api/fishing/blitz/settle", map[string]any{
		"room_id": blitzRoomID,
	}, authHdr)
	if int(settleOut["code"].(float64)) != 0 {
		t.Fatalf("blitz settle failed: %+v", settleOut)
	}
	duelCode := settleOut["duel_code"].(string)
	if len(duelCode) != 6 || !strings.HasPrefix(duelCode, "PK") {
		t.Fatalf("expected 6-char PKxxxx duel code, got %q", duelCode)
	}
	if sv.Store().GetEquippedCompanionPet(pid) != "cos_pet_default_xuangui" {
		t.Fatalf("expected 1-match trial pet auto-reclaimed back to default free pet after match settle!")
	}

	// Friend joins via 6-char Seed Duel code -> gets identical target score challenge!
	_, preview := postJSON("/api/fishing/preview-code", map[string]any{"share_code": strings.ToLower(duelCode)}, authHdr)
	if preview["code"] != float64(0) || preview["share_kind"] != "seed_duel" || preview["sea_zone"] != blitzStart["sea_zone"] ||
		preview["room_id"] != nil || preview["ticket_payload"] != nil || preview["seed"] != nil {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	_, duelJoin := postJSON("/api/fishing/join-code", map[string]any{
		"share_code": duelCode,
	}, authHdr)
	if int(duelJoin["code"].(float64)) != 0 || duelJoin["share_kind"] != "seed_duel" || duelJoin["duration_sec"] != float64(90) {
		t.Fatalf("6-char duel code join failed: %+v", duelJoin)
	}

	// 4. Signature #2: Custom PVE Tactical Template Workshop (Slider Clamping + 6-Char WKxxxx Code)
	_, wkSave := postJSON("/api/workshop/save", map[string]any{
		"title":                   "主播整活超限测试",
		"sea_zone":                3,
		"bot_personality":         "trickster_feint",
		"tide_pace_mult":          9.99, // must clamp to 1.60!
		"boss_rage_mult":          0.10, // must clamp to 0.75!
		"super_weapon_mult":       5.00, // must clamp to 1.80!
		"enable_free_llm_advisor": true,
		"fun_mutator":             "giant_golden_koi",
	}, authHdr)
	if int(wkSave["code"].(float64)) != 0 {
		t.Fatalf("workshop save failed: %+v", wkSave)
	}
	wkCode := wkSave["template_code"].(string)
	tplMap := wkSave["template"].(map[string]any)
	if len(wkCode) != 6 || tplMap["tide_pace_mult"].(float64) != 1.60 || tplMap["boss_rage_mult"].(float64) != 0.75 || tplMap["super_weapon_mult"].(float64) != 1.80 {
		t.Fatalf("workshop template clamping failed: code=%s tpl=%+v", wkCode, tplMap)
	}
	_, wkPreview := postJSON("/api/fishing/preview-code", map[string]any{"share_code": wkCode}, authHdr)
	if wkPreview["share_kind"] != "workshop" || wkPreview["sea_zone"] != float64(3) {
		t.Fatalf("wrong workshop preview: %+v", wkPreview)
	}
	_, wkJoin := postJSON("/api/fishing/join-code", map[string]any{"share_code": wkCode}, authHdr)
	if int(wkJoin["code"].(float64)) != 0 || wkJoin["share_kind"] != "workshop" || wkJoin["duration_sec"] != float64(0) {
		t.Fatalf("6-char workshop join failed: %+v", wkJoin)
	}
	_, standard := postJSON("/api/fishing/join-sea", map[string]any{"sea_zone": 1}, authHdr)
	for _, ticket := range []map[string]any{standard, blitzStart, duelJoin, wkJoin} {
		if ticket["battle_ws_port"] != float64(443) || ticket["battle_ws_tls"] != true {
			t.Fatalf("wrong public WebSocket endpoint: code=%v port=%v tls=%v", ticket["code"], ticket["battle_ws_port"], ticket["battle_ws_tls"])
		}
	}
	_, rmPreview := postJSON("/api/fishing/preview-code", map[string]any{"share_code": wkJoin["room_code"]}, authHdr)
	if rmPreview["share_kind"] != "room" || rmPreview["sea_zone"] != wkJoin["sea_zone"] {
		t.Fatalf("wrong room preview: %+v", rmPreview)
	}
	_, unknown := postJSON("/api/fishing/preview-code", map[string]any{"share_code": "PK0000"}, authHdr)
	if unknown["code"] != float64(404) {
		t.Fatalf("unknown share accepted: %+v", unknown)
	}

	// 5. Axe #2 (Steam-style 8.5-fold Bundle Quote + Concurrent Race Mismatch 409) & Axe #3 (Gift Chargeback Bitmap Hard-Gate)
	// Top up Jade for testing purchases & gifts
	sv.Store().UnlockEntitlement(pid, "dlc_host_party_pack", "steam")
	quote, err := sv.Store().QuoteCosmeticBundle(pid, "bundle_companion_pets_85")
	if err != nil || quote.QuotedPrice != 387 {
		t.Fatalf("expected 8.5-fold bundle quote 387, got %+v err=%v", quote, err)
	}
	// Player buys 1 pet first -> old quote signature/price must be rejected with 409 Conflict!
	_, _, _ = sv.Store().BuyCosmetic(pid, "cos_pet_fortune_koi")
	stRace, raceOut := postJSON("/api/monetization/buy-bundle", map[string]any{
		"bundle_id":       "bundle_companion_pets_85",
		"expected_price":  quote.QuotedPrice,
		"quote_signature": quote.QuoteSignature,
	}, authHdr)
	if stRace != http.StatusConflict || int(raceOut["code"].(float64)) != 409 {
		t.Fatalf("expected 409 QUOTE_MISMATCH after single item purchase, got %d %+v", stRace, raceOut)
	}

	// Gift chargeback bitmap hard-gate: gift to recipient -> revoke -> recipient bitmap > 0 and coins unharmed
	recipID := uint64(22233344)
	recipBefore := sv.Store().GetOrCreate(recipID, "受赠道友", 1)
	_, giftID, _, gErr := sv.Store().GiftCosmeticWithID(pid, recipID, "cos_frame_fortune_gold", "新春好礼")
	if gErr != nil {
		t.Fatalf("gift failed: %v", gErr)
	}
	recipAfterRevoke, _, revErr := sv.Store().RevokeGiftedCosmetic(giftID, "黑卡拒付撤单")
	if revErr != nil {
		t.Fatalf("revoke gift failed: %v", revErr)
	}
	if recipAfterRevoke.RevokedGiftBitmap == 0 || recipAfterRevoke.Coins != recipBefore.Coins {
		t.Fatalf("expected RevokedGiftBitmap > 0 and normal coins untouched (%d vs %d)", recipAfterRevoke.Coins, recipBefore.Coins)
	}

	// 6. Signed Payment Webhook + Order Reconcile + Storage Backup Bundle Verification
	orderID := "ORD-WEBHOOK-2026-01"
	signPayload := orderID + ":" + jsonNumberString(int64(pid)) + ":wechat_midas:entitlement:ad_free_forever"
	sig := sv.channelGW.ComputeWebhookSignature(signPayload)
	stWh, whOut := postJSON("/api/pay/callback", map[string]any{
		"order_id":     orderID,
		"player_id":    pid,
		"channel":      "wechat_midas",
		"product_kind": "entitlement",
		"product_id":   "ad_free_forever",
	}, map[string]string{"X-Channel-Signature": sig})
	if stWh != 200 || int(whOut["code"].(float64)) != 0 {
		t.Fatalf("signed payment webhook failed: %d %+v", stWh, whOut)
	}

	sv.Store().Flush()
	wal := storage.NewFromEnv(tmpDir)
	backupPath, bErr := wal.ExportBackupBundle(filepath.Join(tmpDir, "backups"))
	if bErr != nil || backupPath == "" {
		t.Fatalf("expected verified backup bundle exported, got err=%v", bErr)
	}
}

func jsonNumberString(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func nilAimReq() *fishingpb.FishingFireRequest {
	return &fishingpb.FishingFireRequest{AimAngleDeg: 45}
}
