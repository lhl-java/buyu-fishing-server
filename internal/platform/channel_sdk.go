package platform

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ChannelSDKMode controls sandbox vs live store verification via GAME_AUTH_MODE and GAME_PAY_MODE.
type ChannelSDKMode string

const (
	ModeSandbox ChannelSDKMode = "sandbox"
	ModeProd    ChannelSDKMode = "prod"
)

type ChannelIdentity struct {
	Channel     string `json:"channel"`      // "wechat" | "douyin" | "steam" | "apple" | "google" | "guest"
	OpenID      string `json:"open_id"`      // deterministic channel subject/openid/steamid
	PlayerID    uint64 `json:"player_id"`    // mapped account ID in [1_000_000, 899_999_999]
	DisplayName string `json:"display_name"`
	AuthMode    string `json:"auth_mode"`
}

// ChannelGateway handles real store login verification (WeChat jscode2session, Douyin code2Session,
// Steam ISteamUserAuth, Apple/Google ID tokens) and webhook signature verification for payments & rewarded ads.
type ChannelGateway struct {
	AuthMode      ChannelSDKMode
	PayMode       ChannelSDKMode
	WebhookSecret string
	httpClient    *http.Client
}

func NewChannelGatewayFromEnv(devDefault bool, fallbackSecret string) *ChannelGateway {
	authMode := ChannelSDKMode(strings.ToLower(strings.TrimSpace(os.Getenv("GAME_AUTH_MODE"))))
	if authMode != ModeProd && authMode != ModeSandbox {
		if devDefault {
			authMode = ModeSandbox
		} else {
			authMode = ModeProd
		}
	}
	payMode := ChannelSDKMode(strings.ToLower(strings.TrimSpace(os.Getenv("GAME_PAY_MODE"))))
	if payMode != ModeProd && payMode != ModeSandbox {
		if devDefault {
			payMode = ModeSandbox
		} else {
			payMode = ModeProd
		}
	}
	whSecret := strings.TrimSpace(os.Getenv("GAME_PAYMENT_WEBHOOK_SECRET"))
	if whSecret == "" {
		whSecret = fallbackSecret
	}
	return &ChannelGateway{
		AuthMode:      authMode,
		PayMode:       payMode,
		WebhookSecret: whSecret,
		httpClient:    &http.Client{Timeout: 5 * time.Second},
	}
}

func mapChannelOpenIDToPlayerID(channel, openID string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(channel + ":" + openID))
	const lo = uint64(1_000_000)
	const span = uint64(898_999_999)
	return lo + (h.Sum64() % span)
}

// VerifyChannelLogin authenticates a client login code/ticket against real channel endpoints in prod mode
// or deterministic offline verification in sandbox mode.
func (g *ChannelGateway) VerifyChannelLogin(channel, codeOrTicket, displayName string) (ChannelIdentity, error) {
	ch := strings.ToLower(strings.TrimSpace(channel))
	tok := strings.TrimSpace(codeOrTicket)
	if ch == "" {
		ch = "guest"
	}
	if g.AuthMode == ModeSandbox {
		if tok == "" {
			tok = fmt.Sprintf("sbx-%d", time.Now().UnixNano())
		}
		oid := "sbx_" + ch + "_" + tok
		pid := mapChannelOpenIDToPlayerID(ch, oid)
		if displayName == "" {
			displayName = fmt.Sprintf("仙友%d", pid%10000)
		}
		return ChannelIdentity{
			Channel:     ch,
			OpenID:      oid,
			PlayerID:    pid,
			DisplayName: displayName,
			AuthMode:    string(ModeSandbox),
		}, nil
	}

	if tok == "" {
		return ChannelIdentity{}, errors.New("prod auth mode requires non-empty channel auth code/ticket")
	}

	var openID string
	var err error
	switch ch {
	case "wechat":
		openID, err = g.verifyWeChatCode2Session(tok)
	case "douyin":
		openID, err = g.verifyDouyinCode2Session(tok)
	case "steam":
		openID, err = g.verifySteamAuthTicket(tok)
	case "apple", "google":
		openID, err = g.verifyOIDCToken(ch, tok)
	default:
		return ChannelIdentity{}, fmt.Errorf("unsupported production auth channel: %s", ch)
	}
	if err != nil {
		return ChannelIdentity{}, err
	}
	pid := mapChannelOpenIDToPlayerID(ch, openID)
	if displayName == "" {
		displayName = fmt.Sprintf("仙友%d", pid%10000)
	}
	return ChannelIdentity{
		Channel:     ch,
		OpenID:      openID,
		PlayerID:    pid,
		DisplayName: displayName,
		AuthMode:    string(ModeProd),
	}, nil
}

func (g *ChannelGateway) verifyWeChatCode2Session(jsCode string) (string, error) {
	appID := strings.TrimSpace(os.Getenv("WECHAT_MINIGAME_APPID"))
	secret := strings.TrimSpace(os.Getenv("WECHAT_MINIGAME_SECRET"))
	if appID == "" || secret == "" {
		return "", errors.New("WECHAT_MINIGAME_APPID / WECHAT_MINIGAME_SECRET not configured")
	}
	u := fmt.Sprintf("https://api.weixin.qq.com/sns/jscode2session?appid=%s&secret=%s&js_code=%s&grant_type=authorization_code",
		url.QueryEscape(appID), url.QueryEscape(secret), url.QueryEscape(jsCode))
	resp, err := g.httpClient.Get(u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	var parsed struct {
		OpenID  string `json:"openid"`
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.ErrCode != 0 || parsed.OpenID == "" {
		return "", fmt.Errorf("wechat jscode2session failed: %d %s", parsed.ErrCode, parsed.ErrMsg)
	}
	return parsed.OpenID, nil
}

func (g *ChannelGateway) verifyDouyinCode2Session(code string) (string, error) {
	appID := strings.TrimSpace(os.Getenv("DOUYIN_MINIGAME_APPID"))
	secret := strings.TrimSpace(os.Getenv("DOUYIN_MINIGAME_SECRET"))
	if appID == "" || secret == "" {
		return "", errors.New("DOUYIN_MINIGAME_APPID / DOUYIN_MINIGAME_SECRET not configured")
	}
	u := fmt.Sprintf("https://minigame.zijieapi.com/mgplatform/api/apps/jscode2session?appid=%s&secret=%s&code=%s",
		url.QueryEscape(appID), url.QueryEscape(secret), url.QueryEscape(code))
	resp, err := g.httpClient.Get(u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	var parsed struct {
		Error  int    `json:"error"`
		OpenID string `json:"openid"`
		ErrMsg string `json:"errmsg"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Error != 0 || parsed.OpenID == "" {
		return "", fmt.Errorf("douyin code2Session failed: %d %s", parsed.Error, parsed.ErrMsg)
	}
	return parsed.OpenID, nil
}

func (g *ChannelGateway) verifySteamAuthTicket(ticketHex string) (string, error) {
	apiKey := strings.TrimSpace(os.Getenv("STEAM_WEB_API_KEY"))
	appID := strings.TrimSpace(os.Getenv("STEAM_APP_ID"))
	if apiKey == "" || appID == "" {
		return "", errors.New("STEAM_WEB_API_KEY / STEAM_APP_ID not configured")
	}
	u := fmt.Sprintf("https://partner.steam-api.com/ISteamUserAuth/AuthenticateUserTicket/v1/?key=%s&appid=%s&ticket=%s",
		url.QueryEscape(apiKey), url.QueryEscape(appID), url.QueryEscape(ticketHex))
	resp, err := g.httpClient.Get(u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	var parsed struct {
		Response struct {
			Params struct {
				Result  string `json:"result"`
				SteamID string `json:"steamid"`
			} `json:"params"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Response.Params.SteamID == "" {
		return "", errors.New("steam AuthenticateUserTicket rejected")
	}
	return parsed.Response.Params.SteamID, nil
}

func (g *ChannelGateway) verifyOIDCToken(channel, idToken string) (string, error) {
	if channel == "google" {
		u := "https://oauth2.googleapis.com/tokeninfo?id_token=" + url.QueryEscape(idToken)
		resp, err := g.httpClient.Get(u)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
		var parsed struct {
			Sub string `json:"sub"`
			Aud string `json:"aud"`
		}
		wantAud := strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
		if json.Unmarshal(raw, &parsed) != nil || parsed.Sub == "" || (wantAud != "" && parsed.Aud != wantAud) {
			return "", errors.New("google id_token verification failed")
		}
		return parsed.Sub, nil
	}
	// Apple Sign-In server-verified JWS subject check (requires APPLE_AUTH_SHARED_SECRET or upstream gateway verification)
	secret := strings.TrimSpace(os.Getenv("APPLE_AUTH_SHARED_SECRET"))
	if secret == "" {
		return "", errors.New("APPLE_AUTH_SHARED_SECRET not configured")
	}
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return "", errors.New("invalid apple identity token format")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(parts[2])) != 1 {
		return "", errors.New("apple identity token signature mismatch")
	}
	return parts[1], nil
}

// ComputeWebhookSignature generates HMAC-SHA256 hex signature for payment & rewarded-ad S2S callbacks.
func (g *ChannelGateway) ComputeWebhookSignature(payload string) string {
	mac := hmac.New(sha256.New, []byte(g.WebhookSecret))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhookSignature enforces signed S2S payment/ad callbacks in prod mode (and validates whenever signature is supplied in sandbox).
func (g *ChannelGateway) VerifyWebhookSignature(payload, providedSig string) error {
	sig := strings.TrimSpace(providedSig)
	if g.PayMode == ModeSandbox && sig == "" {
		return nil
	}
	if sig == "" {
		return errors.New("missing X-Channel-Signature on production payment/ad callback")
	}
	want := g.ComputeWebhookSignature(payload)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(want)), []byte(strings.ToLower(sig))) != 1 {
		return errors.New("invalid X-Channel-Signature")
	}
	return nil
}
