package room

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	fishingpb "buyu_fishing/pb"
)

const (
	DefaultSlowBrainCadenceMs = uint64(16000) // 15-18s macro directive horizon
	DefaultDirectiveTTLMs     = uint64(17000)
	DefaultMaxFlightMs        = uint64(6500)
)

// FreeLLMProviderSpec defines one entry in config/free_llm_providers.json (zero plaintext API keys).
type FreeLLMProviderSpec struct {
	ID                string   `json:"id"`
	Enabled           bool     `json:"enabled"`
	KeylessLocal      bool     `json:"keyless_local,omitempty"`
	BaseURL           string   `json:"base_url"`
	APIKeyEnv         string   `json:"api_key_env"`
	Model             string   `json:"model"` // "auto" or explicit free model ID
	FallbackModel     string   `json:"fallback_model"`
	RequireFreeSuffix string   `json:"require_free_suffix"`
	FreeAllowPrefixes []string `json:"free_allow_prefixes"`
	TimeoutMs         int      `json:"timeout_ms"`
}

// FreeLLMRegistryConfig mirrors config/free_llm_providers.json.
type FreeLLMRegistryConfig struct {
	Version                    int                   `json:"version"`
	AutoRefreshModelsSec       int                   `json:"auto_refresh_models_sec"`
	DirectiveTTLMs             uint64                `json:"directive_ttl_ms"`
	MaxFlightLatencyMs         uint64                `json:"max_flight_latency_ms"`
	CooldownOn429Sec           int                   `json:"cooldown_on_429_sec"`
	CooldownOnErrorSec         int                   `json:"cooldown_on_error_sec"`
	StripThinkBlocks           bool                  `json:"strip_think_blocks"`
	StripMarkdownFences        bool                  `json:"strip_markdown_fences"`
	RemoteConfigURL            string                `json:"remote_config_url"`
	CapabilityKeywordsPriority []string              `json:"capability_keywords_priority"`
	Providers                  []FreeLLMProviderSpec `json:"providers"`
}

// MacroDirective is the 15-18s high-level strategic order produced by the async Slow Brain.
type MacroDirective struct {
	Stance        string `json:"stance"`         // "all_in_boss" | "guard_counter" | "sweep_swarm" | "coop_resonance" | "sprint_finish" | "conserve"
	BetTierBias   int    `json:"bet_tier_bias"`  // -2 .. +2
	CoopEagerness bool   `json:"coop_eagerness"` // prioritize human-focused targets & Dragon Soul Resonance
	TauntLine     string `json:"taunt_line"`     // situational classical hero dialogue
	SourceID      string `json:"source_id"`      // provider ID or "local_heuristic"
	ModelUsed     string `json:"model_used"`
	IssuedAtMs    uint64 `json:"issued_at_ms"`
	ExpiresAtMs   uint64 `json:"expires_at_ms"`
}

// BattleSnapshot captures critical table state at Slow Brain dispatch vs arrival for stale/mutation interception.
type BattleSnapshot struct {
	RoomID            uint64 `json:"room_id"`
	TimestampMs       uint64 `json:"timestamp_ms"`
	BossAlive         bool   `json:"boss_alive"`
	BossFishID        uint64 `json:"boss_fish_id"`
	BossExposed       bool   `json:"boss_exposed"`
	BossWarningActive bool   `json:"boss_warning_active"`
	FrozenActive      bool   `json:"frozen_active"`
	UrgentSprint      bool   `json:"urgent_sprint"`
	CoopResonancePct  uint32 `json:"coop_resonance_pct"`
	MinBotCoins       int64  `json:"min_bot_coins"`
	MinBet            uint32 `json:"min_bet"`
	VisibleFishCount  int    `json:"visible_fish_count"`
	HeroName          string `json:"hero_name"`
}

// InterceptOutcome classifies what the Stale & State-Mutation Interceptor did to an async Slow Brain reply.
type InterceptOutcome string

const (
	InterceptAccepted  InterceptOutcome = "ACCEPTED"
	InterceptExpired   InterceptOutcome = "DISCARDED_EXPIRED"
	InterceptMutated   InterceptOutcome = "RECTIFIED_ON_MUTATION"
)

type providerRuntimeState struct {
	resolvedModel   string
	modelsFetchedAt time.Time
	cooldownUntil   time.Time
	lastError       string
}

// ProviderStatusView is a Unity JsonUtility-friendly flat summary of each configured free LLM provider.
type ProviderStatusView struct {
	ID            string `json:"id"`
	Enabled       bool   `json:"enabled"`
	HasKeyOrLocal bool   `json:"has_key_or_local"`
	ResolvedModel string `json:"resolved_model"`
	CoolingDown   bool   `json:"cooling_down"`
	LastError     string `json:"last_error,omitempty"`
}

// FreeLLMAdvisor manages hot-reloadable multi-provider free LLM cascading + 0ms heuristic fallback.
type FreeLLMAdvisor struct {
	mu              sync.Mutex
	configPath      string
	lastModTime     time.Time
	cfg             FreeLLMRegistryConfig
	states          map[string]*providerRuntimeState
	httpClient      *http.Client
	totalDispatches uint64
	totalIntercepts uint64
	totalExpired    uint64
}

var thinkBlockRegex = regexp.MustCompile(`(?is)<think>.*?</think>`)

func NewFreeLLMAdvisor(configPath string) *FreeLLMAdvisor {
	if configPath == "" {
		candidates := []string{
			"config/free_llm_providers.json",
			filepath.Join("buyu-fishing-server", "config", "free_llm_providers.json"),
		}
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				configPath = c
				break
			}
		}
	}
	a := &FreeLLMAdvisor{
		configPath: configPath,
		cfg:        defaultFreeLLMConfig(),
		states:     make(map[string]*providerRuntimeState),
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
	a.maybeHotReloadLocked()
	return a
}

func defaultFreeLLMConfig() FreeLLMRegistryConfig {
	return FreeLLMRegistryConfig{
		Version:              1,
		AutoRefreshModelsSec: 900,
		DirectiveTTLMs:       DefaultDirectiveTTLMs,
		MaxFlightLatencyMs:   DefaultMaxFlightMs,
		CooldownOn429Sec:     90,
		CooldownOnErrorSec:   30,
		StripThinkBlocks:     true,
		StripMarkdownFences:  true,
		CapabilityKeywordsPriority: []string{
			"deepseek-r1", "qwen3", "qwen-3", "llama-3.3-70b", "gemini-2.5-flash", "gemini-2.0-flash", "70b", "32b", "glm-4-flash",
		},
		Providers: []FreeLLMProviderSpec{
			{ID: "groq", Enabled: true, BaseURL: "https://api.groq.com/openai/v1", APIKeyEnv: "GROQ_API_KEY", Model: "auto", FallbackModel: "llama-3.3-70b-versatile", FreeAllowPrefixes: []string{"llama-3.3-70b", "qwen", "deepseek"}, TimeoutMs: 2600},
			{ID: "openrouter_free", Enabled: true, BaseURL: "https://openrouter.ai/api/v1", APIKeyEnv: "OPENROUTER_API_KEY", Model: "auto", FallbackModel: "deepseek/deepseek-r1:free", RequireFreeSuffix: ":free", TimeoutMs: 4200},
			{ID: "zhipu_glm_flash", Enabled: true, BaseURL: "https://open.bigmodel.cn/api/paas/v4", APIKeyEnv: "ZHIPU_API_KEY", Model: "auto", FallbackModel: "glm-4-flash", RequireFreeSuffix: "-flash", TimeoutMs: 3200},
		},
	}
}

// maybeHotReloadLocked checks file mtime on config/free_llm_providers.json for 0-restart model upgrades.
func (a *FreeLLMAdvisor) maybeHotReloadLocked() bool {
	if a.configPath == "" {
		return false
	}
	st, err := os.Stat(a.configPath)
	if err != nil {
		return false
	}
	if !st.ModTime().After(a.lastModTime) {
		return false
	}
	raw, err := os.ReadFile(a.configPath)
	if err != nil {
		return false
	}
	var parsed FreeLLMRegistryConfig
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Providers) == 0 {
		return false
	}
	if parsed.DirectiveTTLMs == 0 {
		parsed.DirectiveTTLMs = DefaultDirectiveTTLMs
	}
	if parsed.MaxFlightLatencyMs == 0 {
		parsed.MaxFlightLatencyMs = DefaultMaxFlightMs
	}
	if parsed.CooldownOn429Sec <= 0 {
		parsed.CooldownOn429Sec = 90
	}
	if parsed.CooldownOnErrorSec <= 0 {
		parsed.CooldownOnErrorSec = 30
	}
	a.cfg = parsed
	a.lastModTime = st.ModTime()
	// Reset cached model selection on hot-reload so updated model lines take effect immediately!
	for _, ps := range a.states {
		ps.resolvedModel = ""
		ps.modelsFetchedAt = time.Time{}
	}
	return true
}

// IsEligibleFreeModel strictly prevents accidentally selecting a paid model during /v1/models auto-discovery.
func IsEligibleFreeModel(modelID string, spec FreeLLMProviderSpec) bool {
	m := strings.TrimSpace(modelID)
	if m == "" {
		return false
	}
	lower := strings.ToLower(m)
	if spec.RequireFreeSuffix != "" && !strings.HasSuffix(lower, strings.ToLower(spec.RequireFreeSuffix)) {
		return false
	}
	if len(spec.FreeAllowPrefixes) > 0 {
		matched := false
		for _, pref := range spec.FreeAllowPrefixes {
			if strings.HasPrefix(lower, strings.ToLower(pref)) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	// Block known paid-only markers unless explicitly tagged `:free`
	if spec.RequireFreeSuffix == "" && (strings.Contains(lower, "-pro-exp-paid") || strings.Contains(lower, "gpt-4o") || strings.Contains(lower, "claude-3")) {
		return false
	}
	return true
}

// SelectBestFreeModel picks the strongest eligible free model from a /v1/models list using capability priority keywords.
func SelectBestFreeModel(modelIDs []string, spec FreeLLMProviderSpec, priorityKeywords []string) string {
	best := ""
	bestRank := 999999
	for _, id := range modelIDs {
		if !IsEligibleFreeModel(id, spec) {
			continue
		}
		lower := strings.ToLower(id)
		rank := len(priorityKeywords) + 10
		for idx, kw := range priorityKeywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				rank = idx
				break
			}
		}
		if best == "" || rank < bestRank || (rank == bestRank && len(id) > len(best)) {
			best = id
			bestRank = rank
		}
	}
	if best != "" {
		return best
	}
	if IsEligibleFreeModel(spec.FallbackModel, spec) {
		return spec.FallbackModel
	}
	return ""
}

// CleanLLMJSONResponse strips <think>...</think> reasoning blocks and Markdown ```json fences.
func CleanLLMJSONResponse(raw string, stripThink, stripFences bool) string {
	s := strings.TrimSpace(raw)
	if stripThink {
		s = thinkBlockRegex.ReplaceAllString(s, "")
		// Also strip unclosed leading <think> if truncated
		if idx := strings.Index(strings.ToLower(s), "</think>"); idx >= 0 {
			s = s[idx+len("</think>"):]
		}
	}
	s = strings.TrimSpace(s)
	if stripFences {
		if strings.HasPrefix(s, "```") {
			if nl := strings.IndexByte(s, '\n'); nl >= 0 {
				s = s[nl+1:]
			} else {
				s = strings.TrimPrefix(s, "```json")
				s = strings.TrimPrefix(s, "```")
			}
			if end := strings.LastIndex(s, "```"); end >= 0 {
				s = s[:end]
			}
		}
	}
	s = strings.TrimSpace(s)
	// Extract outermost JSON object if surrounded by prose
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		s = s[start : end+1]
	}
	return strings.TrimSpace(s)
}

func (a *FreeLLMAdvisor) StatusViews() []ProviderStatusView {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.maybeHotReloadLocked()
	now := time.Now()
	out := make([]ProviderStatusView, 0, len(a.cfg.Providers))
	for _, p := range a.cfg.Providers {
		st := a.stateLocked(p.ID)
		hasKey := p.KeylessLocal || (p.APIKeyEnv != "" && strings.TrimSpace(os.Getenv(p.APIKeyEnv)) != "")
		model := st.resolvedModel
		if model == "" {
			model = p.FallbackModel
		}
		out = append(out, ProviderStatusView{
			ID:            p.ID,
			Enabled:       p.Enabled,
			HasKeyOrLocal: hasKey,
			ResolvedModel: model,
			CoolingDown:   now.Before(st.cooldownUntil),
			LastError:     st.lastError,
		})
	}
	return out
}

func (a *FreeLLMAdvisor) stateLocked(id string) *providerRuntimeState {
	st, ok := a.states[id]
	if !ok {
		st = &providerRuntimeState{}
		a.states[id] = st
	}
	return st
}

func (a *FreeLLMAdvisor) resolveProviderModel(ctx context.Context, spec FreeLLMProviderSpec, apiKey string) string {
	a.mu.Lock()
	st := a.stateLocked(spec.ID)
	refreshSec := a.cfg.AutoRefreshModelsSec
	if refreshSec <= 0 {
		refreshSec = 900
	}
	keywords := append([]string(nil), a.cfg.CapabilityKeywordsPriority...)
	if spec.Model != "" && !strings.EqualFold(spec.Model, "auto") {
		if IsEligibleFreeModel(spec.Model, spec) {
			st.resolvedModel = spec.Model
			a.mu.Unlock()
			return spec.Model
		}
		a.mu.Unlock()
		return spec.FallbackModel
	}
	if st.resolvedModel != "" && time.Since(st.modelsFetchedAt) < time.Duration(refreshSec)*time.Second {
		m := st.resolvedModel
		a.mu.Unlock()
		return m
	}
	a.mu.Unlock()

	// Query /v1/models with tight timeout to auto-upgrade to newest free model
	mCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, strings.TrimRight(spec.BaseURL, "/")+"/models", nil)
	if err == nil {
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		if resp, rErr := a.httpClient.Do(req); rErr == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
				var parsed struct {
					Data []struct {
						ID string `json:"id"`
					} `json:"data"`
				}
				if json.Unmarshal(raw, &parsed) == nil && len(parsed.Data) > 0 {
					ids := make([]string, 0, len(parsed.Data))
					for _, d := range parsed.Data {
						ids = append(ids, d.ID)
					}
					chosen := SelectBestFreeModel(ids, spec, keywords)
					if chosen != "" {
						a.mu.Lock()
						st2 := a.stateLocked(spec.ID)
						st2.resolvedModel = chosen
						st2.modelsFetchedAt = time.Now()
						a.mu.Unlock()
						return chosen
					}
				}
			}
		}
	}

	fallback := spec.FallbackModel
	if !IsEligibleFreeModel(fallback, spec) {
		return ""
	}
	a.mu.Lock()
	st3 := a.stateLocked(spec.ID)
	st3.resolvedModel = fallback
	st3.modelsFetchedAt = time.Now()
	a.mu.Unlock()
	return fallback
}

// QueryMacroDirective cascades across configured free LLM providers without blocking room locks,
// falling back in 0ms to LocalHeuristicDirective when no API keys are present or all providers cool down.
func (a *FreeLLMAdvisor) QueryMacroDirective(ctx context.Context, snap BattleSnapshot) MacroDirective {
	a.mu.Lock()
	a.maybeHotReloadLocked()
	a.totalDispatches++
	providers := append([]FreeLLMProviderSpec(nil), a.cfg.Providers...)
	ttlMs := a.cfg.DirectiveTTLMs
	cd429 := time.Duration(a.cfg.CooldownOn429Sec) * time.Second
	cdErr := time.Duration(a.cfg.CooldownOnErrorSec) * time.Second
	stripThink := a.cfg.StripThinkBlocks
	stripFences := a.cfg.StripMarkdownFences
	now := time.Now()
	var activeSpecs []FreeLLMProviderSpec
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		st := a.stateLocked(p.ID)
		if now.Before(st.cooldownUntil) {
			continue
		}
		if p.KeylessLocal {
			// Only probe local Ollama if BUYU_ENABLE_LOCAL_OLLAMA=1 to avoid unnecessary localhost socket wait
			if os.Getenv("BUYU_ENABLE_LOCAL_OLLAMA") != "1" {
				continue
			}
		} else if p.APIKeyEnv == "" || strings.TrimSpace(os.Getenv(p.APIKeyEnv)) == "" {
			continue
		}
		activeSpecs = append(activeSpecs, p)
	}
	a.mu.Unlock()

	for _, spec := range activeSpecs {
		apiKey := ""
		if spec.APIKeyEnv != "" {
			apiKey = strings.TrimSpace(os.Getenv(spec.APIKeyEnv))
		}
		modelID := a.resolveProviderModel(ctx, spec, apiKey)
		if modelID == "" {
			continue
		}
		dir, statusCode, err := a.callChatCompletion(ctx, spec, apiKey, modelID, snap, stripThink, stripFences, ttlMs)
		if err == nil {
			return dir
		}
		a.mu.Lock()
		st := a.stateLocked(spec.ID)
		st.lastError = err.Error()
		if statusCode == http.StatusTooManyRequests {
			st.cooldownUntil = time.Now().Add(cd429)
		} else {
			st.cooldownUntil = time.Now().Add(cdErr)
		}
		a.mu.Unlock()
	}

	return LocalHeuristicDirective(snap, ttlMs)
}

func (a *FreeLLMAdvisor) callChatCompletion(
	ctx context.Context,
	spec FreeLLMProviderSpec,
	apiKey, modelID string,
	snap BattleSnapshot,
	stripThink, stripFences bool,
	ttlMs uint64,
) (MacroDirective, int, error) {
	timeoutMs := spec.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = 3000
	}
	rCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	sysPrompt := `你是《灵海仙渔》多人渔桌上的古典名将军师慢脑。根据战场快照输出未来16秒的宏观战术JSON（严禁输出JSON以外内容）：
{"stance":"all_in_boss|guard_counter|sweep_swarm|coop_resonance|sprint_finish|conserve","bet_tier_bias":0,"coop_eagerness":true,"taunt_line":"不超过18字的贴合名将口吻台词"}`
	userBytes, _ := json.Marshal(snap)

	reqBody, _ := json.Marshal(map[string]any{
		"model":       modelID,
		"temperature": 0.4,
		"max_tokens":  160,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": string(userBytes)},
		},
	})

	req, err := http.NewRequestWithContext(rCtx, http.MethodPost, strings.TrimRight(spec.BaseURL, "/")+"/chat/completions", bytes.NewReader(reqBody))
	if err != nil {
		return MacroDirective{}, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return MacroDirective{}, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if resp.StatusCode != http.StatusOK {
		return MacroDirective{}, resp.StatusCode, fmt.Errorf("http %d", resp.StatusCode)
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &chatResp); err != nil || len(chatResp.Choices) == 0 {
		return MacroDirective{}, resp.StatusCode, errors.New("invalid choices payload")
	}

	cleaned := CleanLLMJSONResponse(chatResp.Choices[0].Message.Content, stripThink, stripFences)
	var dir MacroDirective
	if err := json.Unmarshal([]byte(cleaned), &dir); err != nil {
		return MacroDirective{}, resp.StatusCode, fmt.Errorf("parse directive json: %w", err)
	}
	normalizeMacroDirective(&dir, spec.ID, modelID, snap.TimestampMs, ttlMs)
	return dir, http.StatusOK, nil
}

func normalizeMacroDirective(dir *MacroDirective, sourceID, modelUsed string, nowMs, ttlMs uint64) {
	switch dir.Stance {
	case "all_in_boss", "guard_counter", "sweep_swarm", "coop_resonance", "sprint_finish", "conserve":
	default:
		dir.Stance = "sweep_swarm"
	}
	if dir.BetTierBias < -2 {
		dir.BetTierBias = -2
	}
	if dir.BetTierBias > 2 {
		dir.BetTierBias = 2
	}
	if len([]rune(dir.TauntLine)) > 26 {
		r := []rune(dir.TauntLine)
		dir.TauntLine = string(r[:26])
	}
	dir.SourceID = sourceID
	dir.ModelUsed = modelUsed
	if nowMs == 0 {
		nowMs = uint64(time.Now().UnixMilli())
	}
	if ttlMs == 0 {
		ttlMs = DefaultDirectiveTTLMs
	}
	dir.IssuedAtMs = nowMs
	dir.ExpiresAtMs = nowMs + ttlMs
}

// LocalHeuristicDirective is the 0ms deterministic tactician fallback when no LLM keys are configured.
func LocalHeuristicDirective(snap BattleSnapshot, ttlMs uint64) MacroDirective {
	hero := snap.HeroName
	if hero == "" {
		hero = "护法道友"
	}
	dir := MacroDirective{
		Stance:        "sweep_swarm",
		BetTierBias:   0,
		CoopEagerness: true,
		TauntLine:     fmt.Sprintf("%s：稳控炮倍，随我合击清潮！", hero),
	}
	switch {
	case snap.BossWarningActive:
		dir.Stance = "guard_counter"
		dir.BetTierBias = 1
		dir.TauntLine = fmt.Sprintf("%s：妖王震波将至，速开灵盾反震！", hero)
	case snap.BossAlive && snap.BossExposed:
		dir.Stance = "all_in_boss"
		dir.BetTierBias = 2
		dir.TauntLine = fmt.Sprintf("%s：破绽大开！全火力集火斩龙！", hero)
	case snap.CoopResonancePct >= 70:
		dir.Stance = "coop_resonance"
		dir.BetTierBias = 1
		dir.TauntLine = fmt.Sprintf("%s：共鸣将满，准备四海龙魂合击！", hero)
	case snap.UrgentSprint:
		dir.Stance = "sprint_finish"
		dir.BetTierBias = 2
		dir.TauntLine = fmt.Sprintf("%s：最后冲刺，全力抢分莫留手！", hero)
	case snap.BossAlive:
		dir.Stance = "all_in_boss"
		dir.BetTierBias = 1
		dir.TauntLine = fmt.Sprintf("%s：首领现身，同桌合力破甲！", hero)
	case snap.MinBotCoins > 0 && snap.MinBotCoins < int64(maxU32(1, snap.MinBet))*16:
		dir.Stance = "conserve"
		dir.BetTierBias = -1
		dir.TauntLine = fmt.Sprintf("%s：先收近处灵鱼蓄势，再图大鱼！", hero)
	}
	normalizeMacroDirective(&dir, "local_heuristic", "heuristic_tactician_v6", snap.TimestampMs, ttlMs)
	return dir
}

// ValidateAndInterceptDirective is the MANDATORY Stale & Battlefield-Mutation Interceptor.
// Re-verifies an async Slow Brain response at the exact instant it returns against the live room snapshot:
//  1. Discards if flight latency exceeded maxFlightMs or directive TTL already expired.
//  2. Rectifies immediately if the battlefield reversed during flight (Boss died, Boss started shockwave warning,
//     bankroll dropped below safe floor, or match entered urgent final sprint).
func ValidateAndInterceptDirective(
	dir MacroDirective,
	dispatchSnap BattleSnapshot,
	liveSnap BattleSnapshot,
	nowMs uint64,
	maxFlightMs uint64,
) (MacroDirective, InterceptOutcome) {
	if maxFlightMs == 0 {
		maxFlightMs = DefaultMaxFlightMs
	}
	if (nowMs > dispatchSnap.TimestampMs && nowMs-dispatchSnap.TimestampMs > maxFlightMs) ||
		(dir.ExpiresAtMs > 0 && nowMs >= dir.ExpiresAtMs) {
		return MacroDirective{}, InterceptExpired
	}

	mutated := false
	// Mutation 1: Boss died or despawned while async LLM was thinking -> cancel obsolete Boss all-in!
	if dir.Stance == "all_in_boss" && !liveSnap.BossAlive {
		dir.Stance = "sweep_swarm"
		if dir.BetTierBias > 0 {
			dir.BetTierBias = 0
		}
		dir.TauntLine = "首领已除！转火横扫残余鱼潮！"
		mutated = true
	}
	// Mutation 2: Boss entered 2.5s shockwave counter-warning while LLM was in flight -> prioritize Guard!
	if liveSnap.BossWarningActive && !dispatchSnap.BossWarningActive && dir.Stance != "guard_counter" {
		dir.Stance = "guard_counter"
		dir.TauntLine = "局势突变，海王蓄力震波，先开护持！"
		mutated = true
	}
	// Mutation 3: Fresh Boss spawned and exposed while LLM ordered low-bet swarm farming -> pivot to Boss!
	if !dispatchSnap.BossAlive && liveSnap.BossAlive && liveSnap.BossExposed && dir.Stance == "sweep_swarm" {
		dir.Stance = "all_in_boss"
		dir.BetTierBias = 2
		dir.CoopEagerness = true
		dir.TauntLine = "首领破绽突现，立刻集火！"
		mutated = true
	}
	// Mutation 4: Bankroll dropped below safe threshold during flight -> clamp bet bias down!
	safeFloor := int64(maxU32(1, liveSnap.MinBet)) * 15
	if liveSnap.MinBotCoins > 0 && liveSnap.MinBotCoins < safeFloor && dir.BetTierBias > -1 {
		dir.Stance = "conserve"
		dir.BetTierBias = -1
		mutated = true
	}

	remTTL := DefaultDirectiveTTLMs
	if dir.ExpiresAtMs > dir.IssuedAtMs {
		remTTL = dir.ExpiresAtMs - dir.IssuedAtMs
	}
	dir.IssuedAtMs = nowMs
	dir.ExpiresAtMs = nowMs + remTTL
	if mutated {
		return dir, InterceptMutated
	}
	return dir, InterceptAccepted
}

func (r *Room) captureBattleSnapshotLocked(nowMs uint64) BattleSnapshot {
	visTotal, _, boss := r.countVisibleFishesLocked(nowMs)
	var minCoins int64
	heroName := ""
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		sr := &r.seats[i]
		if sr.occupied && sr.isBot {
			if minCoins == 0 || sr.coins < minCoins {
				minCoins = sr.coins
			}
			if heroName == "" {
				heroName = sr.displayName
			}
		}
	}
	snap := BattleSnapshot{
		RoomID:           r.id,
		TimestampMs:      nowMs,
		UrgentSprint:     r.isUrgentSprintLocked(nowMs),
		CoopResonancePct: r.coopResonancePct,
		MinBotCoins:      minCoins,
		MinBet:           r.seaCfg.MinBet,
		VisibleFishCount: visTotal,
		HeroName:         heroName,
	}
	if nowMs < r.frozenUntilMs {
		snap.FrozenActive = true
	}
	if boss != nil && boss.info != nil && boss.info.CurHp > 0 {
		snap.BossAlive = true
		snap.BossFishID = boss.info.FishId
		snap.BossExposed = boss.exposedUntilMs > nowMs && boss.exposedPct > 0
		snap.BossWarningActive = boss.attackWarnSent && boss.nextAttackMs > nowMs
	}
	return snap
}

func (r *Room) applyMacroDirectiveLocked(dir MacroDirective, nowMs uint64) *fishingpb.FishingEmoteBroadcast {
	r.activeMacro = &dir
	var speakerSeat int = -1
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		sr := &r.seats[i]
		if !sr.occupied || !sr.isBot || sr.bot == nil {
			continue
		}
		if speakerSeat == -1 {
			speakerSeat = int(i)
		}
		switch dir.Stance {
		case "all_in_boss":
			sr.bot.commandFocusBossUntilMs = dir.ExpiresAtMs
			sr.bot.phase = botPhaseFrenzy
			sr.bot.phaseUntilMs = minU64(dir.ExpiresAtMs, nowMs+5500)
		case "guard_counter":
			if sr.guardUntilMs <= nowMs+1500 && sr.bot.pendingGuardAtMs == 0 {
				sr.bot.pendingGuardAtMs = nowMs + uint64(380+r.rng.Intn(620))
			}
		case "sprint_finish", "coop_resonance":
			sr.bot.phase = botPhaseFrenzy
			sr.bot.phaseUntilMs = minU64(dir.ExpiresAtMs, nowMs+6000)
		}
	}
	if speakerSeat >= 0 && dir.TauntLine != "" {
		idx := uint32(speakerSeat)
		sr := &r.seats[idx]
		return &fishingpb.FishingEmoteBroadcast{
			RoomId:       r.id,
			SeatIndex:    idx,
			PlayerId:     sr.playerID,
			DisplayName:  sr.displayName,
			EmoteId:      "tactic:slow_brain",
			Text:         dir.TauntLine,
			ServerTimeMs: nowMs,
		}
	}
	return nil
}

func minU64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

// maybeDispatchSlowBrainAsync fires a non-blocking goroutine ("co_await" style) every ~16s for rooms with live bots.
// Never holds r.mu across QueryMacroDirective, and always runs ValidateAndInterceptDirective upon return.
func (m *Manager) maybeDispatchSlowBrainAsync(r *Room, nowMs uint64) {
	if m.advisor == nil || m.Deterministic {
		return
	}
	r.mu.Lock()
	humans, bots := r.countSeatsLocked()
	if humans == 0 || bots == 0 || r.slowBrainInFlight || nowMs < r.nextSlowBrainAtMs {
		r.mu.Unlock()
		return
	}
	if r.workshopTemplate != nil && !r.workshopTemplate.EnableFreeLLMAdvisor {
		r.mu.Unlock()
		return
	}
	r.slowBrainInFlight = true
	r.nextSlowBrainAtMs = nowMs + DefaultSlowBrainCadenceMs + uint64(r.rng.Intn(2000))
	dispatchSnap := r.captureBattleSnapshotLocked(nowMs)
	r.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		rawDir := m.advisor.QueryMacroDirective(ctx, dispatchSnap)
		arriveMs := m.nowMs()

		r.mu.Lock()
		r.slowBrainInFlight = false
		liveSnap := r.captureBattleSnapshotLocked(arriveMs)
		maxFlight := m.advisor.cfg.MaxFlightLatencyMs
		finalDir, outcome := ValidateAndInterceptDirective(rawDir, dispatchSnap, liveSnap, arriveMs, maxFlight)
		var emote *fishingpb.FishingEmoteBroadcast
		var targets []Sender
		if outcome != InterceptExpired {
			emote = r.applyMacroDirectiveLocked(finalDir, arriveMs)
			targets = r.allSendersLocked()
		}
		r.mu.Unlock()

		m.advisor.mu.Lock()
		if outcome == InterceptExpired {
			m.advisor.totalExpired++
		} else if outcome == InterceptMutated {
			m.advisor.totalIntercepts++
		}
		m.advisor.mu.Unlock()

		if emote != nil && len(targets) > 0 {
			broadcast(targets, emote)
		}
	}()
}
