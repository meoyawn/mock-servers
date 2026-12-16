// Package appleidmock provides a deterministic Sign in with Apple boundary
// (appleid.apple.com) for tests: the web authorization page, the identity
// tokens' keys, the token exchange, and revocation.
package appleidmock

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// Issuer is the iss of every identity token, and the aud a client secret
	// is for.
	Issuer = "https://appleid.apple.com"
	// TestKeyID names the synthetic client key whose public half DefaultConfig
	// trusts. Its private half, for a consumer's tests to sign client secrets
	// with, is in this module's README.
	TestKeyID = "MOCKKEY001"
	// TestTeamID is the developer team DefaultConfig's client secrets come
	// from.
	TestTeamID = "MOCKTEAM01"

	testKeyX = "w0qlXrDqjMr6g-awTMcoI2gRM0QrKV0zP0Ex7_Fm21w"
	testKeyY = "nKvdk4RiIl8GJ9iNsk3FEimnQMpKPlmtRYsnLqvltTE"

	uncompressedPoint   = 0x04
	realUserLikely      = 2
	trueString          = "true"
	rsaBits             = 2048
	identityTokenTTL    = 10 * time.Minute
	accessTokenSeconds  = 3600
	clientSecretMaxLife = 15777000 * time.Second
	clockSkew           = time.Minute
	p256CoordinateBytes = 32
	privateRelayDomain  = "privaterelay.appleid.com"
)

// Config says which clients may sign in and how their client secrets are
// checked.
type Config struct {
	// ClientIDs are the App IDs and Services IDs that may sign in.
	ClientIDs []string
	TeamID    string
	KeyID     string
	// ClientKey checks each client secret's ES256 signature.
	ClientKey *ecdsa.PublicKey
}

// DefaultConfig trusts the synthetic test client key for any client ID a
// test uses, from TestTeamID.
func DefaultConfig() Config {
	return Config{ClientIDs: nil, TeamID: TestTeamID, KeyID: TestKeyID, ClientKey: TestClientKey()}
}

// TestClientKey is the public half of the synthetic client key.
func TestClientKey() *ecdsa.PublicKey {
	x, errX := base64.RawURLEncoding.DecodeString(testKeyX)
	y, errY := base64.RawURLEncoding.DecodeString(testKeyY)
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{uncompressedPoint}, x...), y...))
	if err = errors.Join(errX, errY, err); err != nil {
		panic(fmt.Errorf("decode the test client key: %w", err))
	}
	return key
}

// Person is an Apple Account as a client sees it.
type Person struct {
	Sub          string `json:"sub"`
	Email        string `json:"email"`
	PrivateEmail bool   `json:"privateEmail"`
	GivenName    string `json:"givenName,omitempty"`
	FamilyName   string `json:"familyName,omitempty"`
}

type grant struct {
	person      Person
	clientID    string
	redirectURI string
	nonce       string
}

// Revocation is a refresh token a client revoked.
type Revocation struct {
	ClientID     string `json:"clientId"`
	Sub          string `json:"sub"`
	RefreshToken string `json:"refreshToken"`
}

// State is what tests read back.
type State struct {
	AuthorizationCount int64        `json:"authorizationCount"`
	ExchangeCount      int64        `json:"exchangeCount"`
	Revocations        []Revocation `json:"revocations"`
}

// Server is one isolated appleid.apple.com.
type Server struct {
	mu        sync.Mutex
	config    Config
	signer    *rsa.PrivateKey
	keyID     string
	codes     map[string]grant
	refreshes map[string]grant
	// Who has signed in to which client: Apple sends the name and email to
	// a client only the first time.
	known map[string]bool
	// Each Apple Account by sub: it keeps its email and name.
	people map[string]Person
	// Each Apple Account's authorizations and exchanges, by sub.
	counts map[string]State
	state  State
	// storeKit signs the App Store's data (storekit.go).
	storeKit *storeKitChain
	mux      *http.ServeMux
}

// New starts an instance with an identity token key of its own.
func New(config Config) (*Server, error) {
	if config.TeamID == "" || config.KeyID == "" || config.ClientKey == nil {
		return nil, fmt.Errorf("create Apple ID mock: team %q, key %q and the client key must be set",
			config.TeamID, config.KeyID)
	}
	signer, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		return nil, fmt.Errorf("create Apple ID mock: identity token key: %w", err)
	}
	storeKit, err := newStoreKitChain()
	if err != nil {
		return nil, fmt.Errorf("create Apple ID mock: %w", err)
	}
	server := &Server{
		mu:        sync.Mutex{},
		config:    config,
		signer:    signer,
		keyID:     "mock-" + strings.ToLower(rand.Text()[:10]),
		codes:     make(map[string]grant),
		refreshes: make(map[string]grant),
		known:     make(map[string]bool),
		people:    make(map[string]Person),
		counts:    make(map[string]State),
		state:     State{AuthorizationCount: 0, ExchangeCount: 0, Revocations: nil},
		storeKit:  storeKit,
		mux:       http.NewServeMux(),
	}
	server.mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})
	server.mux.HandleFunc("GET /auth/keys", server.keys)
	server.mux.HandleFunc("GET /auth/authorize", server.authorize)
	server.mux.HandleFunc("POST /auth/token", server.token)
	server.mux.HandleFunc("POST /auth/revoke", server.revoke)
	server.mux.HandleFunc("POST /__mock__/authorize", server.nativeAuthorize)
	server.mux.HandleFunc("GET /__mock__/state", server.mockState)
	server.mux.HandleFunc("POST /__mock__/reset", server.reset)
	server.mux.HandleFunc("GET /__mock__/storekit/root", server.storeKitRoot)
	server.mux.HandleFunc("POST /__mock__/storekit/sign", server.storeKitSign)
	server.mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, fmt.Sprintf("Apple ID mock does not model %s %s", request.Method, request.URL.Path),
			http.StatusNotImplemented)
	})
	return server, nil
}

func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	server.mux.ServeHTTP(writer, request)
}

func (server *Server) keys(writer http.ResponseWriter, _ *http.Request) {
	public := server.signer.PublicKey
	writeJSON(writer, map[string]any{"keys": []map[string]string{{
		"kty": "RSA",
		"kid": server.keyID,
		"use": "sig",
		"alg": "RS256",
		"n":   base64.RawURLEncoding.EncodeToString(public.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(public.E)).Bytes()),
	}}})
}

func (server *Server) allows(clientID string) bool {
	return clientID != "" && (len(server.config.ClientIDs) == 0 || slices.Contains(server.config.ClientIDs, clientID))
}

// randomPerson is a new Apple Account, or the one the request's
// apple_id_mock_* cookies describe.
func randomPerson(request *http.Request) Person {
	cookie := func(name string) string {
		if value, err := request.Cookie("apple_id_mock_" + name); err == nil {
			return value.Value
		}
		return ""
	}
	id := strings.ToLower(rand.Text())
	person := Person{
		Sub:          "001234." + id + ".1234",
		Email:        "person-" + id + "@example.com",
		PrivateEmail: cookie("private") == trueString,
		GivenName:    "Person",
		FamilyName:   id[:6],
	}
	if person.PrivateEmail {
		person.Email = id + "@" + privateRelayDomain
	}
	if sub := cookie("sub"); sub != "" {
		person.Sub = sub
	}
	if email := cookie("email"); email != "" {
		person.Email = email
	}
	return person
}

// remember gives back who an Apple Account already is, as Apple keeps its
// email and name, unless the test chose its email this time.
func (server *Server) remember(person Person, chosenEmail bool) Person {
	server.mu.Lock()
	defer server.mu.Unlock()
	if known, ok := server.people[person.Sub]; ok && !chosenEmail {
		return known
	}
	server.people[person.Sub] = person
	return person
}

func hasCookie(request *http.Request, name string) bool {
	cookie, err := request.Cookie("apple_id_mock_" + name)
	return err == nil && cookie.Value != ""
}

// authorize is the web page: it posts the person's answer to the client's
// redirect_uri as a form (response_mode=form_post), the only mode Apple
// allows with the name and email scopes.
func (server *Server) authorize(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	clientID, redirectURI := query.Get("client_id"), query.Get("redirect_uri")
	scopes := strings.Fields(query.Get("scope"))
	responseTypes := strings.Fields(query.Get("response_type"))
	if err := server.checkAuthorization(query, scopes, responseTypes); err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	fields := [][2]string{{"state", query.Get("state")}}
	if cancel, err := request.Cookie("apple_id_mock_cancel"); err == nil && cancel.Value == trueString {
		fields = append(fields, [2]string{"error", "user_cancelled_authorize"})
		writeFormPost(writer, redirectURI, fields)
		return
	}
	person := server.remember(randomPerson(request), hasCookie(request, "email") || hasCookie(request, "private"))
	code, firstTime := server.grant(grant{
		person: person, clientID: clientID, redirectURI: redirectURI,
		nonce: query.Get("nonce"),
	})
	fields = append(fields, [2]string{"code", code})
	if slices.Contains(responseTypes, "id_token") {
		fields = append(fields, [2]string{"id_token", server.identityToken(person, clientID, query.Get("nonce"))})
	}
	if firstTime && len(scopes) > 0 {
		fields = append(fields, [2]string{"user", webUser(person, scopes)})
	}
	writeFormPost(writer, redirectURI, fields)
}

// checkAuthorization refuses what Apple's page would, and what this mock
// does not model.
func (server *Server) checkAuthorization(query url.Values, scopes []string, responseTypes []string) error {
	redirectURI := query.Get("redirect_uri")
	switch {
	case !server.allows(query.Get("client_id")):
		return fmt.Errorf("invalid_client: %q", query.Get("client_id"))
	case !strings.HasPrefix(redirectURI, "https://") && !strings.HasPrefix(redirectURI, "http://"):
		return fmt.Errorf("invalid_request: redirect_uri %q", redirectURI)
	case query.Get("response_mode") != "form_post":
		return fmt.Errorf("invalid_request: response_mode %q is not modeled", query.Get("response_mode"))
	case slices.ContainsFunc(scopes, func(scope string) bool { return scope != "name" && scope != "email" }):
		return fmt.Errorf("invalid_scope: %q", query.Get("scope"))
	case !slices.Contains(responseTypes, "code"):
		return fmt.Errorf("unsupported_response_type: %q", query.Get("response_type"))
	}
	return nil
}

func webUser(person Person, scopes []string) string {
	user := map[string]any{}
	if slices.Contains(scopes, "email") {
		user["email"] = person.Email
	}
	if slices.Contains(scopes, "name") {
		user["name"] = map[string]string{"firstName": person.GivenName, "lastName": person.FamilyName}
	}
	encoded, err := json.Marshal(user)
	if err != nil {
		panic(fmt.Errorf("encode the user field: %w", err))
	}
	return string(encoded)
}

// grant keeps a one-time code for person, and whether this is their first
// time signing in to the client.
func (server *Server) grant(value grant) (string, bool) {
	code := "c" + strings.ToLower(rand.Text()) + ".0.mock"
	server.mu.Lock()
	defer server.mu.Unlock()
	server.state.AuthorizationCount++
	counts := server.counts[value.person.Sub]
	counts.AuthorizationCount++
	server.counts[value.person.Sub] = counts
	server.codes[code] = value
	key := value.clientID + "\x00" + value.person.Sub
	firstTime := !server.known[key]
	server.known[key] = true
	return code, firstTime
}

// nativeAuthorize stands in for the platform's own Sign in with Apple sheet
// (ASAuthorizationAppleIDProvider): what the app hands its server.
func (server *Server) nativeAuthorize(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		ClientID     string `json:"clientId"`
		Nonce        string `json:"nonce"`
		Sub          string `json:"sub"`
		Email        string `json:"email"`
		PrivateEmail bool   `json:"privateEmail"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil || !server.allows(input.ClientID) {
		http.Error(writer, fmt.Sprintf("invalid native authorization for client %q", input.ClientID),
			http.StatusBadRequest)
		return
	}
	person := randomPerson(request)
	person.PrivateEmail = input.PrivateEmail || person.PrivateEmail
	if input.PrivateEmail {
		person.Email = strings.ToLower(rand.Text()) + "@" + privateRelayDomain
	}
	if input.Sub != "" {
		person.Sub = input.Sub
	}
	if input.Email != "" {
		person.Email = input.Email
	}
	person = server.remember(person, input.Email != "" || input.PrivateEmail || hasCookie(request, "email"))
	code, firstTime := server.grant(grant{
		person: person, clientID: input.ClientID, redirectURI: "",
		nonce: input.Nonce,
	})
	answer := map[string]any{
		"user":              person.Sub,
		"identityToken":     server.identityToken(person, input.ClientID, input.Nonce),
		"authorizationCode": code,
	}
	// The sheet gives the name and email the first time only.
	if firstTime {
		answer["email"] = person.Email
		answer["givenName"] = person.GivenName
		answer["familyName"] = person.FamilyName
	}
	writeJSON(writer, answer)
}

func (server *Server) identityToken(person Person, clientID string, nonce string) string {
	now := time.Now()
	claims := map[string]any{
		"iss":              Issuer,
		"aud":              clientID,
		"exp":              now.Add(identityTokenTTL).Unix(),
		"iat":              now.Unix(),
		"sub":              person.Sub,
		"email":            person.Email,
		"email_verified":   trueString,
		"auth_time":        now.Unix(),
		"nonce_supported":  true,
		"real_user_status": realUserLikely,
	}
	if person.PrivateEmail {
		claims["is_private_email"] = trueString
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	return server.sign(claims)
}

func (server *Server) sign(claims map[string]any) string {
	header, errHeader := json.Marshal(map[string]string{"alg": "RS256", "kid": server.keyID})
	payload, errPayload := json.Marshal(claims)
	if errHeader != nil || errPayload != nil {
		panic(fmt.Errorf("encode an identity token: %w", errors.Join(errHeader, errPayload)))
	}
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	signature, err := signRS256(server.signer, input)
	if err != nil {
		panic(fmt.Errorf("sign an identity token: %w", err))
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func (server *Server) token(writer http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		writeOAuthError(writer, "invalid_request")
		return
	}
	form := request.PostForm
	clientID := form.Get("client_id")
	if !server.allows(clientID) || server.checkClientSecret(form.Get("client_secret"), clientID) != nil {
		writeOAuthError(writer, "invalid_client")
		return
	}
	if form.Get("grant_type") != "authorization_code" {
		writeOAuthError(writer, "unsupported_grant_type")
		return
	}
	server.mu.Lock()
	code := form.Get("code")
	value, ok := server.codes[code]
	delete(server.codes, code)
	if !ok || value.clientID != clientID || value.redirectURI != form.Get("redirect_uri") {
		server.mu.Unlock()
		writeOAuthError(writer, "invalid_grant")
		return
	}
	refreshToken := "r" + strings.ToLower(rand.Text()) + ".0.mock"
	server.refreshes[refreshToken] = value
	server.state.ExchangeCount++
	counts := server.counts[value.person.Sub]
	counts.ExchangeCount++
	server.counts[value.person.Sub] = counts
	server.mu.Unlock()
	writeJSON(writer, map[string]any{
		"access_token":  "a" + strings.ToLower(rand.Text()) + ".0.mock",
		"token_type":    "Bearer",
		"expires_in":    accessTokenSeconds,
		"refresh_token": refreshToken,
		"id_token":      server.identityToken(value.person, clientID, value.nonce),
	})
}

// revoke answers 200 for any token of a client whose secret checks out, as
// Apple does, and remembers the refresh tokens it knew.
func (server *Server) revoke(writer http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		writeOAuthError(writer, "invalid_request")
		return
	}
	form := request.PostForm
	clientID := form.Get("client_id")
	if !server.allows(clientID) || server.checkClientSecret(form.Get("client_secret"), clientID) != nil {
		writeOAuthError(writer, "invalid_client")
		return
	}
	token := form.Get("token")
	server.mu.Lock()
	if value, ok := server.refreshes[token]; ok && value.clientID == clientID {
		delete(server.refreshes, token)
		// Revoked, the next sign-in is a first one again.
		delete(server.known, clientID+"\x00"+value.person.Sub)
		server.state.Revocations = append(server.state.Revocations,
			Revocation{ClientID: clientID, Sub: value.person.Sub, RefreshToken: token})
	}
	server.mu.Unlock()
	writer.WriteHeader(http.StatusOK)
}

func (server *Server) mockState(writer http.ResponseWriter, request *http.Request) {
	sub := request.URL.Query().Get("sub")
	server.mu.Lock()
	state := server.state
	state.Revocations = slices.Clone(state.Revocations)
	if sub != "" {
		state.AuthorizationCount = server.counts[sub].AuthorizationCount
		state.ExchangeCount = server.counts[sub].ExchangeCount
	}
	server.mu.Unlock()
	if sub != "" {
		state.Revocations = slices.DeleteFunc(state.Revocations, func(revoked Revocation) bool {
			return revoked.Sub != sub
		})
	}
	if state.Revocations == nil {
		state.Revocations = []Revocation{}
	}
	writeJSON(writer, state)
}

func (server *Server) reset(writer http.ResponseWriter, _ *http.Request) {
	server.mu.Lock()
	server.codes = make(map[string]grant)
	server.refreshes = make(map[string]grant)
	server.known = make(map[string]bool)
	server.people = make(map[string]Person)
	server.counts = make(map[string]State)
	server.state = State{AuthorizationCount: 0, ExchangeCount: 0, Revocations: nil}
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

func writeJSON(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(value); err != nil {
		slog.Error("write Apple ID mock response", "error", err)
	}
}

func writeOAuthError(writer http.ResponseWriter, code string) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusBadRequest)
	writeJSON(writer, map[string]string{"error": code})
}
