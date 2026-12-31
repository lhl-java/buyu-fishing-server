package platform

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

func TestOIDCLoginBindsProviderAndAudience(t *testing.T) {
	t.Setenv("GAME_AUTH_MODE", "prod")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub := jose.JSONWebKey{Key: &key.PublicKey, KeyID: "test", Use: "sig", Algorithm: string(jose.RS256)}
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pub}})
	}))
	defer keys.Close()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	token := func(iss, aud, sub string, duration time.Duration) string {
		data, _ := json.Marshal(map[string]any{
			"iss": iss, "aud": aud, "sub": sub, "exp": time.Now().Add(duration).Unix(),
		})
		signed, err := signer.Sign(data)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := signed.CompactSerialize()
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for channel, issuer := range map[string]string{
		"google": "https://accounts.google.com", "apple": "https://appleid.apple.com",
	} {
		t.Run(channel, func(t *testing.T) {
			t.Setenv("APPLE_CLIENT_ID", "")
			t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "")
			gw := NewChannelGatewayFromEnv(false, "")
			good := token(issuer, "buyu", "local-subject", time.Hour)
			if _, err := gw.VerifyChannelLogin(channel, good, ""); err == nil {
				t.Fatal("accepted login without configured audience")
			}
			t.Setenv("TEST_CLIENT_ID", "buyu")
			gw.configureVerifier(channel, "TEST_CLIENT_ID", issuer, keys.URL)
			identity, err := gw.VerifyChannelLogin(channel, good, "")
			if err != nil || identity.OpenID != "local-subject" || identity.PlayerID == 0 {
				t.Fatalf("invalid verified identity: %+v, %v", identity, err)
			}
			for _, bad := range []string{
				token(issuer, "other-app", "subject", time.Hour),
				token(issuer, "buyu", "", time.Hour),
				token(issuer, "buyu", "subject", -time.Minute),
				token("https://example.org", "buyu", "subject", time.Hour),
				"malformed",
			} {
				if _, err := gw.VerifyChannelLogin(channel, bad, ""); err == nil {
					t.Fatal("accepted an invalid ID token")
				}
			}
		})
	}
}
