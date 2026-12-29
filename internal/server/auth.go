package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DevTicketSecret is the well-known secret only accepted when Config.Dev is true.
const DevTicketSecret = "buyu-dev-fishing-ticket-secret"

const sessionTokenTTL = 30 * 24 * time.Hour

// Guest ids stay below room.BotPlayerIDBase (9e8) so humans are never mistaken for bots.
const (
	guestIDMin = 1_000_000
	guestIDMax = 899_999_999
)

// Endpoints that never act on a player's account.
var publicPaths = map[string]bool{
	"/healthz":                  true,
	"/api/server-list":          true,
	"/api/fishing/rooms":        true,
	"/api/player/login":         true, // authenticates itself (issues / refreshes the session token)
	"/api/auth/channel-login":   true, // authenticates channel code/ticket & issues session token
	"/api/pay/callback":         true, // verified via X-Channel-Signature HMAC webhook
	"/api/ad/callback":          true, // verified via X-Channel-Signature HMAC S2S callback
	"/api/shop/catalog":         true,
	"/api/ranking":              true,
	"/api/monetization/catalog": true,
	"/api/tournament/catalog":   true,
	"/api/gameplay/rotation":    true,
	"/api/workshop/templates":   true,
	"/api/llm/status":           true,
}

// Platform / ops endpoints guarded by X-Internal-Key instead of a player session.
var internalPaths = map[string]bool{
	"/internal/fishing/create-or-join":   true,
	"/api/monetization/revoke-gift":      true,
	"/api/monetization/payment-reversal": true,
}

// validateConfig refuses unsafe production defaults (fail closed unless Dev).
func (c Config) validate() error {
	if c.Dev {
		return nil
	}
	if c.TicketSecret == "" || c.TicketSecret == DevTicketSecret || len(c.TicketSecret) < 16 {
		return errors.New("production mode requires a private -secret (>=16 chars, not the dev default); pass -dev for local runs")
	}
	if c.InternalKey == "" {
		return errors.New("production mode requires -internal-key for platform/ops endpoints; pass -dev for local runs")
	}
	return nil
}

func (s *Server) issueSessionToken(playerID uint64) string {
	exp := time.Now().Add(sessionTokenTTL).Unix()
	body := fmt.Sprintf("%d.%d", playerID, exp)
	return body + "." + s.signSession(body)
}

func (s *Server) signSession(body string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.TicketSecret))
	mac.Write([]byte("buyu-session:" + body))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) verifySessionToken(tok string) (uint64, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return 0, false
	}
	body := parts[0] + "." + parts[1]
	if subtle.ConstantTimeCompare([]byte(s.signSession(body)), []byte(parts[2])) != 1 {
		return 0, false
	}
	pid, err1 := strconv.ParseUint(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || pid == 0 || time.Now().Unix() > exp {
		return 0, false
	}
	return pid, true
}

// sessionPlayer returns the authenticated player id; present=false when no token was sent.
func (s *Server) sessionPlayer(r *http.Request) (pid uint64, present bool, ok bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return 0, false, false
	}
	tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	pid, ok = s.verifySessionToken(tok)
	return pid, true, ok
}

func (s *Server) internalKeyOK(r *http.Request) bool {
	if s.cfg.InternalKey == "" {
		return s.cfg.Dev
	}
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Key")), []byte(s.cfg.InternalKey)) == 1
}

// withAuth binds every player-facing request to the session token's player id:
// body "player_id"/"sender_id" and query "player_id" must match it (or are filled in from it).
func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if publicPaths[path] {
			next.ServeHTTP(w, r)
			return
		}
		if internalPaths[path] {
			if !s.internalKeyOK(r) {
				http.Error(w, "unauthorized internal key", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		pid, present, ok := s.sessionPlayer(r)
		if !present {
			if s.cfg.Dev {
				next.ServeHTTP(w, r) // shortcut: dev builds still trust body player_id, drop once all dev tools send tokens
				return
			}
			http.Error(w, "missing session token", http.StatusUnauthorized)
			return
		}
		if !ok {
			http.Error(w, "invalid or expired session token", http.StatusUnauthorized)
			return
		}
		if err := bindRequestPlayer(r, pid); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bindRequestPlayer(r *http.Request, pid uint64) error {
	pidStr := strconv.FormatUint(pid, 10)
	q := r.URL.Query()
	if v := q.Get("player_id"); v != "" && v != pidStr {
		return errors.New("player_id does not match session")
	}
	if q.Has("player_id") {
		q.Set("player_id", pidStr)
		r.URL.RawQuery = q.Encode()
	}
	if r.Method == http.MethodGet || r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return errors.New("request body too large or unreadable")
	}
	fields := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &fields); err != nil {
			r.Body = io.NopCloser(bytes.NewReader(raw)) // let the handler report invalid json
			return nil
		}
	}
	for _, k := range []string{"player_id", "sender_id"} {
		if v, has := fields[k]; has {
			var got uint64
			if json.Unmarshal(v, &got) != nil || (got != 0 && got != pid) {
				return fmt.Errorf("%s does not match session", k)
			}
		}
		fields[k] = json.RawMessage(pidStr)
	}
	rebuilt, _ := json.Marshal(fields)
	r.Body = io.NopCloser(bytes.NewReader(rebuilt))
	r.ContentLength = int64(len(rebuilt))
	return nil
}

func randomGuestID() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return guestIDMin + binary.BigEndian.Uint64(b[:])%(guestIDMax-guestIDMin+1)
}
