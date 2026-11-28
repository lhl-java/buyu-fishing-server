package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Bridge decouples the standalone fishing battle server from any upstream
// platform/hall repo (such as xuanming-server-mmo). The battle server NEVER
// imports or compiles upstream battle/scene code — it only speaks this small
// contract for balance loading and idempotent settlement commits.
type Bridge interface {
	LoadBalance(ctx context.Context, playerID uint64) (int64, error)
	CommitSettlement(ctx context.Context, req SettlementCommit) (int64, error)
}

type SettlementCommit struct {
	IdempotencyKey string `json:"idempotency_key"`
	RoomID         uint64 `json:"room_id"`
	PlayerID       uint64 `json:"player_id"`
	DeltaCoins     int64  `json:"delta_coins"`
	FinalCoins     int64  `json:"final_coins"`
	Reason         string `json:"reason"`
}

// MemoryBridge is the zero-dependency default for standalone local multiplayer
// testing and unit tests.
type MemoryBridge struct {
	mu          sync.Mutex
	defaultInit int64
	balances    map[uint64]int64
	committed   map[string]int64
}

func NewMemoryBridge(defaultStartCoins int64) *MemoryBridge {
	return &MemoryBridge{
		defaultInit: defaultStartCoins,
		balances:    make(map[uint64]int64),
		committed:   make(map[string]int64),
	}
}

func (b *MemoryBridge) LoadBalance(_ context.Context, playerID uint64) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.balances[playerID]; ok {
		return v, nil
	}
	b.balances[playerID] = b.defaultInit
	return b.defaultInit, nil
}

func (b *MemoryBridge) CommitSettlement(_ context.Context, req SettlementCommit) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if prev, dup := b.committed[req.IdempotencyKey]; dup {
		return prev, nil
	}
	b.balances[req.PlayerID] = req.FinalCoins
	b.committed[req.IdempotencyKey] = req.FinalCoins
	return req.FinalCoins, nil
}

// XuanmingHTTPBridge connects this standalone fishing battle server to an
// external xuanming-server-mmo gateway/ledger HTTP service over the network,
// keeping the two repositories 100% decoupled at code and build time.
type XuanmingHTTPBridge struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

func NewXuanmingHTTPBridge(baseURL, apiKey string) *XuanmingHTTPBridge {
	return &XuanmingHTTPBridge{
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

func (b *XuanmingHTTPBridge) LoadBalance(ctx context.Context, playerID uint64) (int64, error) {
	url := fmt.Sprintf("%s/internal/fishing/balance?player_id=%d", b.baseURL, playerID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if b.apiKey != "" {
		req.Header.Set("X-Internal-Key", b.apiKey)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("platform balance HTTP %d", resp.StatusCode)
	}
	var out struct {
		Coins int64 `json:"coins"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.Coins, nil
}

func (b *XuanmingHTTPBridge) CommitSettlement(ctx context.Context, commit SettlementCommit) (int64, error) {
	raw, _ := json.Marshal(commit)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/internal/fishing/settle", bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if b.apiKey != "" {
		req.Header.Set("X-Internal-Key", b.apiKey)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("platform settle HTTP %d", resp.StatusCode)
	}
	var out struct {
		FinalCoins int64 `json:"final_coins"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.FinalCoins, nil
}
