package server

import (
	"encoding/json"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	MaxBattleFrameBytes      = 64 << 10 // 64 KiB max binary protobuf packet cap
	DefaultMaxConnsPerIP     = 48
	DefaultIPRatePerSec      = 45.0
	DefaultIPBurst           = 90.0
	DefaultAccountRatePerSec = 30.0
	DefaultAccountBurst      = 60.0
	NonceReplayTTL           = 10 * time.Minute
)

type tokenBucket struct {
	tokens   float64
	lastTime time.Time
}

func (b *tokenBucket) allow(now time.Time, rate, burst float64) bool {
	if b.lastTime.IsZero() {
		b.tokens = burst - 1
		b.lastTime = now
		return true
	}
	elapsed := now.Sub(b.lastTime).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(burst, b.tokens+elapsed*rate)
		b.lastTime = now
	}
	if b.tokens < 1.0 {
		return false
	}
	b.tokens -= 1.0
	return true
}

// SecurityGuard enforces IP + Account token-bucket rate limits, per-IP concurrent TCP/WS caps,
// nonce+timestamp anti-replay on sensitive endpoints, and structured JSON audit logging.
type SecurityGuard struct {
	mu          sync.Mutex
	ipBuckets   map[string]*tokenBucket
	acctBuckets map[uint64]*tokenBucket
	liveIPConns map[string]int
	seenNonces  map[string]time.Time
	maxConnsIP  int
	auditFile   *os.File
}

type AuditEvent struct {
	TimeUTC   string `json:"ts_utc"`
	Action    string `json:"action"`
	PlayerID  uint64 `json:"player_id,omitempty"`
	ClientIP  string `json:"client_ip"`
	TargetID  string `json:"target_id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Outcome   string `json:"outcome"`
	Detail    string `json:"detail,omitempty"`
}

func NewSecurityGuard(auditLogPath string) *SecurityGuard {
	g := &SecurityGuard{
		ipBuckets:   make(map[string]*tokenBucket),
		acctBuckets: make(map[uint64]*tokenBucket),
		liveIPConns: make(map[string]int),
		seenNonces:  make(map[string]time.Time),
		maxConnsIP:  DefaultMaxConnsPerIP,
	}
	if auditLogPath != "" {
		if f, err := os.OpenFile(auditLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			g.auditFile = f
		}
	}
	return g
}

func (g *SecurityGuard) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.auditFile != nil {
		_ = g.auditFile.Close()
		g.auditFile = nil
	}
}

func extractClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func extractAddrIP(addr net.Addr) string {
	if addr == nil {
		return "unknown"
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err == nil && host != "" {
		return host
	}
	return addr.String()
}

func (g *SecurityGuard) AllowHTTP(ip string, playerID uint64) bool {
	if g == nil {
		return true
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	ib, ok := g.ipBuckets[ip]
	if !ok {
		ib = &tokenBucket{}
		g.ipBuckets[ip] = ib
	}
	if !ib.allow(now, DefaultIPRatePerSec, DefaultIPBurst) {
		return false
	}
	if playerID != 0 {
		ab, ok := g.acctBuckets[playerID]
		if !ok {
			ab = &tokenBucket{}
			g.acctBuckets[playerID] = ab
		}
		if !ab.allow(now, DefaultAccountRatePerSec, DefaultAccountBurst) {
			return false
		}
	}
	return true
}

// CheckAntiReplay verifies X-Client-Nonce + X-Client-Timestamp whenever supplied (and requires them in strict prod when BUYU_REQUIRE_NONCE=1).
func (g *SecurityGuard) CheckAntiReplay(r *http.Request, requireNonce bool) (bool, string) {
	if g == nil {
		return true, ""
	}
	nonce := strings.TrimSpace(r.Header.Get("X-Client-Nonce"))
	tsStr := strings.TrimSpace(r.Header.Get("X-Client-Timestamp"))
	if nonce == "" && tsStr == "" {
		if requireNonce {
			return false, "missing X-Client-Nonce / X-Client-Timestamp"
		}
		return true, ""
	}
	if len(nonce) < 6 {
		return false, "X-Client-Nonce too short"
	}
	if tsStr != "" {
		tsSec, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			return false, "invalid X-Client-Timestamp"
		}
		// Support both seconds and milliseconds timestamps cleanly
		if tsSec > 1e12 {
			tsSec /= 1000
		}
		skew := time.Now().Unix() - tsSec
		if skew < -300 || skew > 300 {
			return false, "request timestamp outside 5-minute replay window"
		}
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.seenNonces) > 4096 {
		for k, exp := range g.seenNonces {
			if now.After(exp) {
				delete(g.seenNonces, k)
			}
		}
	}
	if exp, exists := g.seenNonces[nonce]; exists && now.Before(exp) {
		return false, "duplicate X-Client-Nonce replay rejected"
	}
	g.seenNonces[nonce] = now.Add(NonceReplayTTL)
	return true, ""
}

func (g *SecurityGuard) AcquireConn(ip string) bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.liveIPConns[ip] >= g.maxConnsIP {
		return false
	}
	g.liveIPConns[ip]++
	return true
}

func (g *SecurityGuard) ReleaseConn(ip string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.liveIPConns[ip] <= 1 {
		delete(g.liveIPConns, ip)
	} else {
		g.liveIPConns[ip]--
	}
}

func (g *SecurityGuard) Audit(action string, playerID uint64, clientIP, targetID, reqID, outcome, detail string) {
	ev := AuditEvent{
		TimeUTC:   time.Now().UTC().Format(time.RFC3339),
		Action:    action,
		PlayerID:  playerID,
		ClientIP:  clientIP,
		TargetID:  targetID,
		RequestID: reqID,
		Outcome:   outcome,
		Detail:    detail,
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	if g != nil {
		g.mu.Lock()
		if g.auditFile != nil {
			_, _ = g.auditFile.Write(append(raw, '\n'))
		}
		g.mu.Unlock()
	}
	if outcome != "OK" {
		log.Printf("[AUDIT] %s", string(raw))
	}
}

var replaySensitivePaths = map[string]bool{
	"/api/player/login":                    true,
	"/api/auth/channel-login":              true,
	"/api/pay/create-order":                true,
	"/api/pay/callback":                    true,
	"/api/ad/callback":                     true,
	"/api/monetization/unlock-entitlement": true,
	"/api/monetization/buy-cosmetic":       true,
	"/api/monetization/buy-bundle":         true,
	"/api/monetization/claim-pass":         true,
}

func (s *Server) withRateLimitAndReplayGuard(next http.Handler) http.Handler {
	requireNonce := os.Getenv("BUYU_REQUIRE_NONCE") == "1"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := extractClientIP(r)
		pid, _, _ := s.sessionPlayer(r)
		if !s.guard.AllowHTTP(ip, pid) {
			s.guard.Audit("http_rate_limit", pid, ip, r.URL.Path, "", "RATE_LIMITED", "token bucket exhausted")
			w.WriteHeader(http.StatusTooManyRequests)
			writeJSON(w, map[string]any{"code": 429, "error": "请求过于频繁，请稍后再试"})
			return
		}
		if r.Method == http.MethodPost && replaySensitivePaths[r.URL.Path] {
			if ok, reason := s.guard.CheckAntiReplay(r, requireNonce && !s.cfg.Dev); !ok {
				s.guard.Audit("anti_replay", pid, ip, r.URL.Path, r.Header.Get("X-Client-Nonce"), "REPLAY_BLOCKED", reason)
				w.WriteHeader(http.StatusConflict)
				writeJSON(w, map[string]any{"code": 409, "error": reason})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
