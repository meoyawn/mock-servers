// Package podcastsconnectmock serves the part of the Podcasts Connect API
// (api.podcastsconnect.apple.com) that delivers HLS video for RSS episodes:
// listing a podcaster's shows, staging an alternate asset for an episode's
// GUID before Apple crawls it, and setting or clearing the asset of an episode
// Apple already has. Every request carries an ES256 JWT from a podcaster's
// own API key; each key reaches only its own account's shows. It never
// contacts Apple.
package podcastsconnectmock

import (
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Audience is the aud claim Podcasts Connect accepts.
	Audience = "podcastsconnect-v1"
	// HLSMimeType and VideoKind are the only alternate asset type and kind
	// Apple accepts today.
	HLSMimeType = "application/vnd.apple.mpegurl"
	VideoKind   = "VIDEO"

	tokenMaxLife    = 20 * time.Minute
	clockSkew       = time.Minute
	stagedAssetLife = 30 * 24 * time.Hour
	maxRequestBytes = 64 << 10
	firstResourceID = 1_000_000_000
	defaultLimit    = 50
	maxLimit        = 200

	fieldType       = "type"
	fieldData       = "data"
	fieldAttributes = "attributes"
	typeShows       = "shows"
	typeStaged      = "stagedAlternateAssets"
	codeInvalid     = "ENTITY_UNPROCESSABLE"
	codeParameter   = "PARAMETER_ERROR.INVALID"
)

// Server holds every account's shows, episodes and staged assets.
type Server struct {
	mux *http.ServeMux

	mu       sync.Mutex
	accounts map[string]*Account
	nextID   int
}

// Account is one Podcasts Connect account, reached by one API key.
type Account struct {
	server    *Server
	issuerID  string
	keyID     string
	publicKey *ecdsa.PublicKey
	revoked   bool
	shows     map[string]*show
	holds     []stagingHold
	requests  []string
	pageSize  int
}

type show struct {
	id           string
	rssURL       string
	videoEnabled bool
	episodes     map[string]*episode
	staged       map[string]*stagedAsset
}

type episode struct {
	id    string
	guid  string
	asset alternateAsset
}

type stagedAsset struct {
	id      string
	guid    string
	asset   alternateAsset
	expires time.Time
}

// alternateAsset is empty, or names an HLS video by all three of its fields.
type alternateAsset struct {
	URL      string
	Kind     string
	MimeType string
}

type stagingHold struct {
	arrived chan struct{}
	release chan struct{}
}

// EpisodeState is an episode as Apple holds it.
type EpisodeState struct {
	ID       string
	GUID     string
	VideoURL string
}

// StagedState is an asset staged for an episode Apple has not crawled yet.
type StagedState struct {
	ID       string
	GUID     string
	VideoURL string
}

func New() *Server {
	server := &Server{accounts: map[string]*Account{}, nextID: firstResourceID}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/shows", server.authorized(server.listShows))
	mux.HandleFunc("GET /v1/shows/{id}", server.authorized(server.getShow))
	mux.HandleFunc("GET /v1/shows/{id}/episodes", server.authorized(server.listEpisodes))
	mux.HandleFunc("GET /v1/shows/{id}/stagedAlternateAssets", server.authorized(server.listStaged))
	mux.HandleFunc("POST /v1/stagedAlternateAssets", server.authorized(server.createStaged))
	mux.HandleFunc("GET /v1/stagedAlternateAssets/{id}", server.authorized(server.getStaged))
	mux.HandleFunc("PATCH /v1/stagedAlternateAssets/{id}", server.authorized(server.updateStaged))
	mux.HandleFunc("DELETE /v1/stagedAlternateAssets/{id}", server.authorized(server.deleteStaged))
	mux.HandleFunc("GET /v1/episodes/{id}", server.authorized(server.getEpisode))
	mux.HandleFunc("PATCH /v1/episodes/{id}", server.authorized(server.updateEpisode))
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		writeError(writer, http.StatusNotFound, "NOT_FOUND",
			"The mock does not model "+request.Method+" "+request.URL.Path+".")
	})
	server.mux = mux
	return server
}

func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	server.mux.ServeHTTP(writer, request)
}

// Account makes the account an API key reaches: its Issuer ID, its Key ID and
// the public half of the key the podcaster downloaded.
func (server *Server) Account(issuerID, keyID string, publicKey *ecdsa.PublicKey) *Account {
	server.mu.Lock()
	defer server.mu.Unlock()
	account := &Account{
		server: server, issuerID: issuerID, keyID: keyID, publicKey: publicKey,
		shows: map[string]*show{}, pageSize: maxLimit,
	}
	server.accounts[keyID] = account
	return account
}

func (server *Server) newID() string {
	server.nextID++
	return strconv.Itoa(server.nextID)
}

// PageSize makes the account's lists return at most size items a page, as
// if Apple's page limit were smaller, so callers have to follow the cursor.
func (account *Account) PageSize(size int) {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	account.pageSize = size
}

// AddShow adds a show Apple lists at rssURL, with video delivery on or off.
func (account *Account) AddShow(rssURL string, videoEnabled bool) string {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	id := account.server.newID()
	account.shows[id] = &show{
		id: id, rssURL: rssURL, videoEnabled: videoEnabled,
		episodes: map[string]*episode{}, staged: map[string]*stagedAsset{},
	}
	return id
}

// Crawl is Apple meeting the episode with guid in the show's feed for the
// first time: it creates the episode and links the asset staged for its GUID.
func (account *Account) Crawl(showID, guid string) (string, bool) {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	show, ok := account.shows[showID]
	if !ok || show.episodeByGUID(guid) != nil {
		return "", false
	}
	created := &episode{id: account.server.newID(), guid: guid}
	for id, staged := range show.staged {
		if staged.guid == guid {
			created.asset = staged.asset
			delete(show.staged, id)
		}
	}
	show.episodes[created.id] = created
	return created.id, true
}

// Episode reads an episode by its Apple ID.
func (account *Account) Episode(id string) (EpisodeState, bool) {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	for _, show := range account.shows {
		if found, ok := show.episodes[id]; ok {
			return EpisodeState{ID: found.id, GUID: found.guid, VideoURL: found.asset.URL}, true
		}
	}
	return EpisodeState{}, false
}

// Staged lists the assets staged for a show's uncrawled episodes.
func (account *Account) Staged(showID string) []StagedState {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	states := []StagedState{}
	if show, ok := account.shows[showID]; ok {
		for _, staged := range show.staged {
			states = append(states, StagedState{ID: staged.id, GUID: staged.guid, VideoURL: staged.asset.URL})
		}
	}
	slices.SortFunc(states, func(a, b StagedState) int { return strings.Compare(a.ID, b.ID) })
	return states
}

// Revoke is the podcaster revoking the key in Podcasts Connect.
func (account *Account) Revoke() {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	account.revoked = true
}

// Requests lists every authorized request the account received, as
// "METHOD /path".
func (account *Account) Requests() []string {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	return slices.Clone(account.requests)
}

// HoldStaging holds the account's next staging request until release is
// called. arrived closes when that request reaches the mock.
func (account *Account) HoldStaging() (<-chan struct{}, func()) {
	account.server.mu.Lock()
	defer account.server.mu.Unlock()
	hold := stagingHold{arrived: make(chan struct{}), release: make(chan struct{})}
	account.holds = append(account.holds, hold)
	var once sync.Once
	return hold.arrived, func() { once.Do(func() { close(hold.release) }) }
}

func (show *show) episodeByGUID(guid string) *episode {
	for _, found := range show.episodes {
		if found.guid == guid {
			return found
		}
	}
	return nil
}

func (show *show) stagedByGUID(guid string) *stagedAsset {
	for _, staged := range show.staged {
		if staged.guid == guid {
			return staged
		}
	}
	return nil
}

type handler func(http.ResponseWriter, *http.Request, *Account)

// authorized admits a request whose bearer JWT a live key of an account
// signed, and holds the server lock while the handler runs.
func (server *Server) authorized(next handler) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		token, found := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
		server.mu.Lock()
		defer server.mu.Unlock()
		account, err := server.checkToken(token, found, time.Now())
		if err != nil {
			writeError(writer, http.StatusUnauthorized, "NOT_AUTHORIZED", err.Error())
			return
		}
		account.requests = append(account.requests, request.Method+" "+request.URL.Path)
		next(writer, request, account)
	}
}

// listShows lists the account's shows. Apple filters them by nothing: it
// refuses filter[rssUrl], which its own spec lists.
func (server *Server) listShows(writer http.ResponseWriter, request *http.Request, account *Account) {
	if request.URL.Query().Has("filter[rssUrl]") {
		writeError(writer, http.StatusBadRequest, codeParameter, "The parameter 'rssUrl' can not be used with this request")
		return
	}
	shows := []any{}
	for _, show := range sortedByID(account.shows, func(found *show) string { return found.id }) {
		shows = append(shows, show.resource())
	}
	writeCollection(writer, request, account, shows)
}

func (server *Server) getShow(writer http.ResponseWriter, request *http.Request, account *Account) {
	show, ok := account.shows[request.PathValue("id")]
	if !ok {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no show with this ID.")
		return
	}
	writeDocument(writer, http.StatusOK, request, show.resource())
}

func (server *Server) listEpisodes(writer http.ResponseWriter, request *http.Request, account *Account) {
	show, ok := account.shows[request.PathValue("id")]
	if !ok {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no show with this ID.")
		return
	}
	guid, ok := guidFilter(writer, request)
	if !ok {
		return
	}
	episodes := []any{}
	for _, found := range sortedByID(show.episodes, func(found *episode) string { return found.id }) {
		if guid == "" || found.guid == guid {
			episodes = append(episodes, found.resource())
		}
	}
	writeCollection(writer, request, account, episodes)
}

func (server *Server) listStaged(writer http.ResponseWriter, request *http.Request, account *Account) {
	show, ok := account.shows[request.PathValue("id")]
	if !ok {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no show with this ID.")
		return
	}
	guid, ok := guidFilter(writer, request)
	if !ok {
		return
	}
	staged := []any{}
	for _, asset := range sortedByID(show.staged, func(asset *stagedAsset) string { return asset.id }) {
		if guid == "" || asset.guid == guid {
			staged = append(staged, asset.resource(show.id))
		}
	}
	writeCollection(writer, request, account, staged)
}

// guidFilter is the one GUID a list is filtered by; Apple refuses several.
func guidFilter(writer http.ResponseWriter, request *http.Request) (string, bool) {
	value := request.URL.Query().Get("filter[guid]")
	if strings.Contains(value, ",") {
		writeError(writer, http.StatusBadRequest, codeParameter, "guid contains more than one value")
		return "", false
	}
	return value, true
}

func sortedByID[T any](items map[string]T, id func(T) string) []T {
	sorted := make([]T, 0, len(items))
	for _, item := range items {
		sorted = append(sorted, item)
	}
	slices.SortFunc(sorted, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	return sorted
}

type stagedCreateRequest struct {
	Data struct {
		Type          string                     `json:"type"`
		Attributes    map[string]json.RawMessage `json:"attributes"`
		Relationships struct {
			Show struct {
				Data struct {
					Type string `json:"type"`
					ID   string `json:"id"`
				} `json:"data"`
			} `json:"show"`
		} `json:"relationships"`
	} `json:"data"`
}

func (server *Server) createStaged(writer http.ResponseWriter, request *http.Request, account *Account) {
	var body stagedCreateRequest
	if !decodeBody(writer, request, &body) {
		return
	}
	server.awaitHold(request, account)
	show, staged, status, code, detail := account.newStaged(body)
	if staged == nil {
		writeError(writer, status, code, detail)
		return
	}
	show.staged[staged.id] = staged
	writeDocument(writer, http.StatusCreated, request, staged.resource(show.id))
}

// awaitHold lets a test hold this staging request, without the server lock,
// until it releases it.
func (server *Server) awaitHold(request *http.Request, account *Account) {
	if len(account.holds) == 0 {
		return
	}
	hold := account.holds[0]
	account.holds = account.holds[1:]
	close(hold.arrived)
	server.mu.Unlock()
	select {
	case <-hold.release:
	case <-request.Context().Done():
	}
	server.mu.Lock()
}

func (account *Account) newStaged(body stagedCreateRequest) (*show, *stagedAsset, int, string, string) {
	if body.Data.Type != typeStaged || body.Data.Relationships.Show.Data.Type != typeShows {
		return nil, nil, http.StatusConflict, "ENTITY_ERROR.INCORRECT_TYPE", "The resource types are wrong."
	}
	show, ok := account.shows[body.Data.Relationships.Show.Data.ID]
	if !ok {
		return nil, nil, http.StatusUnprocessableEntity, codeInvalid, "There is no show with this ID."
	}
	guid, err := stringAttribute(body.Data.Attributes, "guid")
	if err != nil || guid == "" {
		return nil, nil, http.StatusUnprocessableEntity, codeInvalid, "A GUID is required."
	}
	asset, err := assetAttributes(body.Data.Attributes, alternateAsset{})
	if err != nil || asset.URL == "" {
		return nil, nil, http.StatusUnprocessableEntity, codeInvalid, "The alternate asset is not an HLS video."
	}
	if show.stagedByGUID(guid) != nil || show.episodeByGUID(guid) != nil {
		return nil, nil, http.StatusConflict, "ENTITY_ERROR.DUPLICATE",
			"This show already has an asset staged, or an episode, for this GUID."
	}
	staged := &stagedAsset{
		id: account.server.newID(), guid: guid, asset: asset, expires: time.Now().Add(stagedAssetLife),
	}
	return show, staged, http.StatusCreated, "", ""
}

func (server *Server) getStaged(writer http.ResponseWriter, request *http.Request, account *Account) {
	show, staged := account.stagedAsset(request.PathValue("id"))
	if staged == nil {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no staged asset with this ID.")
		return
	}
	writeDocument(writer, http.StatusOK, request, staged.resource(show.id))
}

type updateRequest struct {
	Data struct {
		Type       string                     `json:"type"`
		ID         string                     `json:"id"`
		Attributes map[string]json.RawMessage `json:"attributes"`
	} `json:"data"`
}

func (server *Server) updateStaged(writer http.ResponseWriter, request *http.Request, account *Account) {
	show, staged := account.stagedAsset(request.PathValue("id"))
	if staged == nil {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no staged asset with this ID.")
		return
	}
	var body updateRequest
	if !decodeBody(writer, request, &body) {
		return
	}
	if body.Data.Type != typeStaged || body.Data.ID != staged.id {
		writeError(writer, http.StatusConflict, "ENTITY_ERROR.INCORRECT_ID", "The resource type or ID is wrong.")
		return
	}
	asset, err := assetAttributes(body.Data.Attributes, staged.asset)
	if err != nil || asset.URL == "" {
		writeError(writer, http.StatusUnprocessableEntity, codeInvalid, "The alternate asset is not an HLS video.")
		return
	}
	staged.asset = asset
	writeDocument(writer, http.StatusOK, request, staged.resource(show.id))
}

func (server *Server) deleteStaged(writer http.ResponseWriter, request *http.Request, account *Account) {
	show, staged := account.stagedAsset(request.PathValue("id"))
	if staged == nil {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no staged asset with this ID.")
		return
	}
	delete(show.staged, staged.id)
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) getEpisode(writer http.ResponseWriter, request *http.Request, account *Account) {
	found := account.episode(request.PathValue("id"))
	if found == nil {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no episode with this ID.")
		return
	}
	writeDocument(writer, http.StatusOK, request, found.resource())
}

func (server *Server) updateEpisode(writer http.ResponseWriter, request *http.Request, account *Account) {
	found := account.episode(request.PathValue("id"))
	if found == nil {
		writeError(writer, http.StatusNotFound, "NOT_FOUND", "There is no episode with this ID.")
		return
	}
	var body updateRequest
	if !decodeBody(writer, request, &body) {
		return
	}
	if body.Data.Type != "episodes" || body.Data.ID != found.id {
		writeError(writer, http.StatusConflict, "ENTITY_ERROR.INCORRECT_ID", "The resource type or ID is wrong.")
		return
	}
	asset, err := assetAttributes(body.Data.Attributes, found.asset)
	if err != nil {
		writeError(writer, http.StatusUnprocessableEntity, codeInvalid, err.Error())
		return
	}
	found.asset = asset
	writeDocument(writer, http.StatusOK, request, found.resource())
}

func (account *Account) stagedAsset(id string) (*show, *stagedAsset) {
	for _, show := range account.shows {
		if staged, ok := show.staged[id]; ok {
			return show, staged
		}
	}
	return nil, nil
}

func (account *Account) episode(id string) *episode {
	for _, show := range account.shows {
		if found, ok := show.episodes[id]; ok {
			return found
		}
	}
	return nil
}

// assetAttributes applies the alternate asset attributes in a request to
// current. The three fields are set together to an HLS video, or all cleared
// with null.
func assetAttributes(attributes map[string]json.RawMessage, current alternateAsset) (alternateAsset, error) {
	next := current
	fields := map[string]*string{
		"alternateAssetContentUrl": &next.URL, "alternateAssetContentKind": &next.Kind,
		"alternateAssetMimeType": &next.MimeType,
	}
	for name, field := range fields {
		raw, ok := attributes[name]
		if !ok {
			continue
		}
		if string(raw) == "null" {
			*field = ""
			continue
		}
		if err := json.Unmarshal(raw, field); err != nil {
			return current, fmt.Errorf("%s is not a string", name)
		}
	}
	if err := checkAsset(next); err != nil {
		return current, err
	}
	return next, nil
}

func checkAsset(asset alternateAsset) error {
	if asset == (alternateAsset{}) {
		return nil
	}
	parsed, err := url.Parse(asset.URL)
	switch {
	case err != nil || !parsed.IsAbs() || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "":
		return errors.New("alternateAssetContentUrl is not an absolute HTTP URL")
	case asset.Kind != VideoKind:
		return errors.New("alternateAssetContentKind only supports " + VideoKind)
	case asset.MimeType != HLSMimeType:
		return errors.New("alternateAssetMimeType only supports " + HLSMimeType)
	}
	return nil
}

func stringAttribute(attributes map[string]json.RawMessage, name string) (string, error) {
	var value string
	raw, ok := attributes[name]
	if !ok {
		return "", nil
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%s is not a string: %w", name, err)
	}
	return value, nil
}

func decodeBody(writer http.ResponseWriter, request *http.Request, body any) bool {
	decoder := json.NewDecoder(io.LimitReader(request.Body, maxRequestBytes))
	if err := decoder.Decode(body); err != nil {
		writeError(writer, http.StatusBadRequest, "PARAMETER_ERROR.INVALID", "The request body is not valid JSON.")
		return false
	}
	return true
}

func (show *show) resource() map[string]any {
	return map[string]any{
		fieldType: typeShows, "id": show.id,
		fieldAttributes: map[string]any{"rssUrl": show.rssURL, "alternateAssetVideoEnabled": show.videoEnabled},
	}
}

func (found *episode) resource() map[string]any {
	return map[string]any{
		fieldType: "episodes", "id": found.id,
		fieldAttributes: withAsset(map[string]any{"guid": found.guid}, found.asset),
	}
}

func (staged *stagedAsset) resource(showID string) map[string]any {
	attributes := withAsset(map[string]any{
		"guid": staged.guid, "expirationDate": staged.expires.UTC().Format(time.RFC3339),
	}, staged.asset)
	return map[string]any{
		fieldType: typeStaged, "id": staged.id, fieldAttributes: attributes,
		"relationships": map[string]any{
			"show": map[string]any{fieldData: map[string]any{fieldType: typeShows, "id": showID}},
		},
	}
}

func withAsset(attributes map[string]any, asset alternateAsset) map[string]any {
	if asset == (alternateAsset{}) {
		return attributes
	}
	attributes["alternateAssetContentUrl"] = asset.URL
	attributes["alternateAssetContentKind"] = asset.Kind
	attributes["alternateAssetMimeType"] = asset.MimeType
	return attributes
}

// writeCollection writes one page of data. The cursor is opaque to callers;
// here it is the offset of the page's first item.
func writeCollection(writer http.ResponseWriter, request *http.Request, account *Account, data []any) {
	query := request.URL.Query()
	limit := defaultLimit
	if parsed, err := strconv.Atoi(query.Get("limit")); err == nil && parsed > 0 {
		limit = min(parsed, maxLimit)
	}
	limit = min(limit, account.pageSize)
	offset := 0
	if cursor := query.Get("cursor"); cursor != "" {
		parsed, err := strconv.Atoi(cursor)
		if err != nil || parsed < 0 || parsed > len(data) {
			writeError(writer, http.StatusBadRequest, codeParameter, "The cursor is not valid.")
			return
		}
		offset = parsed
	}
	total := len(data)
	end := min(offset+limit, total)
	paging := map[string]any{"total": total, "limit": limit}
	if end < total {
		paging["nextCursor"] = strconv.Itoa(end)
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		fieldData: data[offset:end],
		"links":   map[string]any{"self": request.URL.String()},
		"meta":    map[string]any{"paging": paging},
	})
}

func writeDocument(writer http.ResponseWriter, status int, request *http.Request, data any) {
	writeJSON(writer, status, map[string]any{fieldData: data, "links": map[string]any{"self": request.URL.String()}})
}

func writeError(writer http.ResponseWriter, status int, code, detail string) {
	writeJSON(writer, status, map[string]any{"errors": []any{map[string]any{
		"status": strconv.Itoa(status), "code": code, "title": http.StatusText(status), "detail": detail,
	}}})
}

func writeJSON(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	if err := json.NewEncoder(writer).Encode(body); err != nil {
		return
	}
}
