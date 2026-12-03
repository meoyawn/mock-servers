package listenjarapimock

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The app's models (public.yaml), as far as the mock makes them itself.
type (
	googleAccount struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
	}
	session struct {
		Token string          `json:"token"`
		User  json.RawMessage `json:"user"`
	}
	episode struct {
		ID              string `json:"id"`
		SourceURL       string `json:"sourceUrl"`
		Title           string `json:"title"`
		PublishedAt     string `json:"publishedAt"`
		CreatedAt       string `json:"createdAt"`
		DurationSeconds *int64 `json:"durationSeconds,omitempty"`
		Number          *int64 `json:"number,omitempty"`
		ContentType     string `json:"contentType,omitempty"`
		ByteLength      *int64 `json:"byteLength,omitempty"`
		UploadedAt      string `json:"uploadedAt,omitempty"`
	}
	presignedUpload struct {
		URL       string            `json:"url"`
		Method    string            `json:"method"`
		Headers   map[string]string `json:"headers"`
		ExpiresAt string            `json:"expiresAt"`
	}
	signInMethods struct {
		Email       string            `json:"email"`
		Google      []googleAccount   `json:"google"`
		HasPassword bool              `json:"hasPassword"`
		Passkeys    []json.RawMessage `json:"passkeys"`
	}
	syncResponse struct {
		User     json.RawMessage   `json:"user"`
		Feeds    []json.RawMessage `json:"feeds"`
		Follows  []json.RawMessage `json:"follows"`
		Episodes []json.RawMessage `json:"episodes"`
		Version  int               `json:"version"`
		More     bool              `json:"more"`
	}
)

const (
	uploadedAt = "2026-11-29T00:00:00Z"
	// A way in goes only while another stays.
	waysToKeepOne = 2
)

// handler is an operation for a signed-in account, called with the lock held.
type handler func(http.ResponseWriter, *http.Request, *account)

func (server *Server) routeAPI() {
	server.mux.HandleFunc("POST /desktop/password", server.passwordSignIn)
	server.mux.HandleFunc("POST /desktop/google", server.googleSignIn)
	server.mux.HandleFunc("GET /desktop/google/url", googlePage)
	for pattern, each := range map[string]handler{
		"GET /me":                          me,
		"POST /logout":                     server.logOut,
		"POST /me/sync":                    server.sync,
		"POST /me/feeds/checked":           checkedFeeds,
		"GET /me/security":                 server.security,
		"POST /me/password-link":           passwordLink,
		"POST /me/google":                  server.connectGoogle,
		"DELETE /me/password":              server.removeWayIn,
		"DELETE /me/google/{sub}":          server.removeWayIn,
		"DELETE /me/passkeys/{id}":         server.removeWayIn,
		"GET /me/feeds/{feedId}/episodes":  server.listEpisodes,
		"POST /me/feeds/{feedId}/episodes": server.addEpisode,
		"POST /me/feeds/{feedId}/episodes/{episodeId}/upload":   server.presign,
		"POST /me/feeds/{feedId}/episodes/{episodeId}/complete": server.complete,
	} {
		server.mux.HandleFunc(pattern, server.signedIn(each))
	}
}

// signedIn answers 401 to a call without an account's token.
func (server *Server) signedIn(next handler) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		server.mu.Lock()
		defer server.mu.Unlock()
		known := server.accountOf(request)
		if known == nil {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		next(writer, request, known)
	}
}

func (server *Server) accountOf(request *http.Request) *account {
	token, bearer := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if !bearer {
		return nil
	}
	return server.accounts[server.sessions[token]]
}

func (server *Server) newSession(known *account) session {
	server.signIns++
	made := session{Token: fmt.Sprintf("token-%d", server.signIns), User: known.user}
	server.sessions[made.Token] = known.email
	return made
}

func (server *Server) passwordSignIn(writer http.ResponseWriter, request *http.Request) {
	var asked struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(writer, request, &asked) {
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	known := server.accounts[asked.Email]
	if known == nil || !server.passwords[asked.Email] || known.password != asked.Password {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	answer(writer, http.StatusOK, server.newSession(known))
}

// googleSignIn signs in as the Google account whose email is the `code`: the
// account it's connected to, else the one with its email.
func (server *Server) googleSignIn(writer http.ResponseWriter, request *http.Request) {
	var asked struct {
		Code string `json:"code"`
	}
	if !decode(writer, request, &asked) {
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	owner := asked.Code
	if connected := server.googleOwner(asked.Code); connected != "" {
		owner = connected
	}
	known := server.accounts[owner]
	if known == nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	answer(writer, http.StatusOK, server.newSession(known))
}

func (server *Server) googleOwner(email string) string {
	for owner, connected := range server.google {
		for _, each := range connected {
			if each.Email == email {
				return owner
			}
		}
	}
	return ""
}

// googlePage is Google's page for redirectUri: straight back there, where the
// `code` the app then signs in with is the email of the account to sign in to.
func googlePage(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	back, err := url.Parse(query.Get("redirectUri"))
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	back.RawQuery = url.Values{"state": {query.Get("state")}}.Encode()
	answer(writer, http.StatusOK, map[string]string{"url": back.String()})
}

func me(writer http.ResponseWriter, _ *http.Request, known *account) {
	answer(writer, http.StatusOK, known.user)
}

func (server *Server) logOut(writer http.ResponseWriter, request *http.Request, _ *account) {
	delete(server.sessions, strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
	writer.WriteHeader(http.StatusNoContent)
}

// sync tells each device what the others told; which change is newer, only
// the real backend says. Without the Cloud a library stays on its device.
func (server *Server) sync(writer http.ResponseWriter, request *http.Request, known *account) {
	var asked struct {
		Since    int               `json:"since"`
		Follows  []json.RawMessage `json:"follows"`
		Episodes []json.RawMessage `json:"episodes"`
	}
	if !decode(writer, request, &asked) {
		return
	}
	token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
	if !known.cloud && len(asked.Follows)+len(asked.Episodes) > 0 {
		server.unknown = append(server.unknown, "POST /me/sync: changes from an account without the Cloud")
		writer.WriteHeader(http.StatusNotImplemented)
		return
	}
	library := server.libraries[known.email]
	reply := syncResponse{
		User: known.user, Feeds: known.feeds, Follows: []json.RawMessage{}, Episodes: []json.RawMessage{},
	}
	for _, each := range library[min(asked.Since, len(library)):] {
		switch {
		case each.token == token:
		case each.follow:
			reply.Follows = append(reply.Follows, each.payload)
		default:
			reply.Episodes = append(reply.Episodes, each.payload)
		}
	}
	for _, follow := range asked.Follows {
		library = append(library, change{token: token, follow: true, payload: follow})
	}
	for _, state := range asked.Episodes {
		library = append(library, change{token: token, payload: state})
	}
	server.libraries[known.email] = library
	reply.Version = len(library)
	answer(writer, http.StatusOK, reply)
}

func checkedFeeds(writer http.ResponseWriter, request *http.Request, known *account) {
	var asked struct {
		Feeds []json.RawMessage `json:"feeds"`
	}
	if !decode(writer, request, &asked) {
		return
	}
	answer(writer, http.StatusOK, append([]json.RawMessage{}, known.feeds...))
}

func (server *Server) security(writer http.ResponseWriter, _ *http.Request, known *account) {
	answer(writer, http.StatusOK, signInMethods{
		Email: known.email, Google: server.google[known.email],
		HasPassword: server.passwords[known.email], Passkeys: server.passkeys[known.email],
	})
}

func passwordLink(writer http.ResponseWriter, request *http.Request, _ *account) {
	var asked map[string]any
	if !decode(writer, request, &asked) {
		return
	}
	writer.WriteHeader(http.StatusAccepted)
}

// connectGoogle connects the Google account whose email is the `code`, as
// signing in with Google does.
func (server *Server) connectGoogle(writer http.ResponseWriter, request *http.Request, known *account) {
	var asked struct {
		Code string `json:"code"`
	}
	if !decode(writer, request, &asked) {
		return
	}
	if owner := server.googleOwner(asked.Code); owner != "" && owner != known.email {
		writer.WriteHeader(http.StatusConflict)
		return
	}
	if server.googleOwner(asked.Code) == "" {
		connected := googleAccount{Sub: "sub-" + asked.Code, Email: asked.Code}
		server.google[known.email] = append(server.google[known.email], connected)
	}
	writer.WriteHeader(http.StatusNoContent)
}

// removeWayIn removes a password, a Google account or a passkey, while
// another way in stays.
func (server *Server) removeWayIn(writer http.ResponseWriter, request *http.Request, known *account) {
	email := known.email
	ways := len(server.google[email]) + len(server.passkeys[email])
	if server.passwords[email] {
		ways++
	}
	if ways < waysToKeepOne {
		writer.WriteHeader(http.StatusConflict)
		return
	}
	gone := true
	switch {
	case request.PathValue("sub") != "":
		server.google[email], gone = without(server.google[email], func(each googleAccount) bool {
			return each.Sub == request.PathValue("sub")
		})
	case request.PathValue("id") != "":
		server.passkeys[email], gone = without(server.passkeys[email], func(each json.RawMessage) bool {
			var named identified
			return json.Unmarshal(each, &named) == nil && named.ID == request.PathValue("id")
		})
	default:
		delete(server.passwords, email)
	}
	if !gone {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func without[T any](all []T, matches func(T) bool) ([]T, bool) {
	kept := make([]T, 0, len(all))
	for _, each := range all {
		if !matches(each) {
			kept = append(kept, each)
		}
	}
	return kept, len(kept) < len(all)
}
