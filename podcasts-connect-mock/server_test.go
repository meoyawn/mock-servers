package podcastsconnectmock

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A staged asset becomes the video of the episode Apple crawls for its GUID,
// and only a token the account's own key signed reaches the account.
func TestStagedAssetLinksOnCrawl(t *testing.T) {
	t.Parallel()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := New()
	account := server.Account("issuer-1", "KEY1", &key.PublicKey)
	showID := account.AddShow("https://show.example/feed.xml", true)
	body, err := json.Marshal(map[string]any{"data": map[string]any{
		"type": "stagedAlternateAssets",
		"attributes": map[string]any{
			"guid": "guid-1", "alternateAssetContentUrl": "https://media.example/master.m3u8",
			"alternateAssetContentKind": VideoKind, "alternateAssetMimeType": HLSMimeType,
		},
		"relationships": map[string]any{"show": map[string]any{"data": map[string]any{"type": "shows", "id": showID}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	stage := func(token string) int {
		request := httptest.NewRequestWithContext(
			t.Context(), http.MethodPost, "/v1/stagedAlternateAssets", bytes.NewReader(body),
		)
		request.Header.Set("Authorization", "Bearer "+token)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if code := stage(signedToken(t, key, "KEY1", "other-issuer")); code != http.StatusUnauthorized {
		t.Fatalf("a token from another issuer got %d", code)
	}
	if code := stage(signedToken(t, key, "KEY1", "issuer-1")); code != http.StatusCreated {
		t.Fatalf("staging got %d", code)
	}
	episodeID, ok := account.Crawl(showID, "guid-1")
	if !ok {
		t.Fatal("crawl made no episode")
	}
	episode, _ := account.Episode(episodeID)
	if episode.VideoURL != "https://media.example/master.m3u8" || len(account.Staged(showID)) != 0 {
		t.Fatalf("crawl linked %+v and left %d staged", episode, len(account.Staged(showID)))
	}
}

func signedToken(t *testing.T, key *ecdsa.PrivateKey, keyID, issuer string) string {
	t.Helper()
	encode := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	now := time.Now()
	input := encode(map[string]string{"alg": "ES256", "kid": keyID, "typ": "JWT"}) + "." +
		encode(map[string]any{"iss": issuer, "aud": Audience, "iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix()})
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 2*p256CoordinateBytes)
	r.FillBytes(signature[:p256CoordinateBytes])
	s.FillBytes(signature[p256CoordinateBytes:])
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}
