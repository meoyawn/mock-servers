package youtubewebmock

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	accountsHost      = "accounts.youtube.com"
	rotateCookiesPath = "/RotateCookies"
	resultsPath       = "/results"
	tvPlayerPath      = "/s/player/deadbeef/player_ias_tcl.vflset/en_US/base.js"
	// tvPlayerTimestamp is the TV script's own: YouTube refuses the web
	// script's from a TV client, and the other way around.
	tvPlayerTimestamp = 20802001
	tvClient          = "7"
	nativeClient      = "101"
	// accountVisitor is who a signed-in account is to YouTube: a visitor ID as
	// its own are, which YouTube.js reads.
	accountVisitor = "CgtmaXh0dXJlYWNjdCiAnOauBg=="
	// tvChallenge comes back solved, which here is reversed, or the stream is refused.
	tvChallenge       = "tv-fixture"
	tvChallengeSolved = "erutxif-vt"
	// tvPlayerScript has the shape of the TV clients' script that solves their
	// stream URLs: a pool of strings, and a function that builds a URL and sets
	// `alr` to `yes` on it. The URL's own method solves its `n` in place.
	tvPlayerScript = `(function(g){var window=this;` +
		`var T="set}alr}yes".split("}");` +
		`g.U=function(u,x){this.u=u;this.x=x;this.p={}};` +
		`g.U.prototype.set=function(k,v){this.p[k]=v};` +
		`g.U.prototype.get=function(k){return this.p[k]};` +
		`g.U.prototype.v=function(){if(this.p.n)this.p.n=this.p.n.split("").reverse().join("")};` +
		`g.S=function(){return{signatureTimestamp:20802001}};` +
		`g.B=function(u,k,s){var b=new g.U(u,!0);b[T[0]](T[1],T[2]);s&&b.set(k,s);return b};` +
		`})(_yt_player);`
)

// AccountFixture signs a listener's YouTube account out, or back in, whatever
// cookies they hold. It's told by its SAPISID, which some video's CookieSession has.
type AccountFixture struct {
	SAPISID   string `json:"sapisid"`
	SignedOut bool   `json:"signed_out"`
}

func (server *Server) configureAccount(writer http.ResponseWriter, request *http.Request) {
	var fixture AccountFixture
	if err := json.NewDecoder(io.LimitReader(request.Body, controlBodyLimit)).
		Decode(&fixture); err != nil {
		http.Error(writer, fmt.Sprintf("invalid account fixture: %v", err), http.StatusBadRequest)
		return
	}
	if fixture.SAPISID == "" {
		http.Error(writer, "invalid account fixture: sapisid is required", http.StatusBadRequest)
		return
	}
	server.mu.Lock()
	if server.signedOut == nil {
		server.signedOut = make(map[string]bool)
	}
	server.signedOut[fixture.SAPISID] = fixture.SignedOut
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

// accountOf names the account the request's cookies are of; "" is nobody.
func (server *Server) accountOf(request *http.Request) string {
	cookie, err := request.Cookie("SAPISID")
	if err != nil {
		return ""
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.signedOut[cookie.Value] {
		return ""
	}
	for _, session := range server.cookieSessions {
		if session != nil && session.holds(cookie.Value) {
			return cookie.Value
		}
	}
	return ""
}

// ended reports whether the request comes with the cookies of an account
// YouTube has signed out.
func (server *Server) ended(request *http.Request) bool {
	cookie, err := request.Cookie("SAPISID")
	if err != nil {
		return false
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.signedOut[cookie.Value]
}

// serveResults is the search page, which says who is signed in.
func (server *Server) serveResults(writer io.Writer, request *http.Request) {
	account := server.accountOf(request)
	if account == "" {
		writeProxyResponse(writer, http.StatusOK, `<!doctype html><script>ytcfg.set({"LOGGED_IN":false});</script>`)
		return
	}
	server.recordFor("account:"+account, request)
	config, err := json.Marshal(map[string]any{
		"LOGGED_IN": true, "SESSION_INDEX": "0", "USER_SESSION_ID": "fixture-user",
		"datasyncId": "fixture-user||", "VISITOR_DATA": accountVisitor,
	})
	if err != nil {
		panic(err)
	}
	writeProxyResponse(writer, http.StatusOK, "<!doctype html><script>ytcfg.set("+string(config)+");</script>")
}

// serveRotateCookies replaces a signed-in session's short-lived cookies, as
// Google does for an open YouTube tab.
func (server *Server) serveRotateCookies(writer io.Writer, request *http.Request) {
	account := server.accountOf(request)
	if account == "" {
		writeProxyResponse(writer, http.StatusUnauthorized, "")
		return
	}
	server.recordFor("account:"+account, request)
	_, _ = fmt.Fprint(writer, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"+
		"Set-Cookie: __Secure-1PSIDTS=rotated; Domain=.youtube.com; Path=/; Secure; HttpOnly\r\n"+
		"Content-Length: 2\r\nConnection: close\r\n\r\n[]")
}

// refuses says whether YouTube asks the player request to sign in.
func (session *CookieSession) refuses(request *http.Request, client string) bool {
	if session == nil || (client == nativeClient && !session.TV) {
		return false
	}
	return !session.authorizes(request)
}

func (session *CookieSession) holds(value string) bool {
	return value == session.Expected || (session.Rotate != "" && value == session.Rotate)
}

// timestamp is the player script's that the client's request has to name.
func (session *CookieSession) timestamp(client string) int {
	if session != nil && session.TV && client == tvClient {
		return tvPlayerTimestamp
	}
	return playerTimestamp
}

// holdBack makes a TV session's streams wait for a solved challenge, and for
// as long as the ads before the video last, which the response lists.
func (session *CookieSession) holdBack(response map[string]any) {
	if session == nil || !session.TV {
		return
	}
	over := time.Now().Add(time.Duration(session.AdsMS) * time.Millisecond).UnixMilli()
	rewritePlayerStreamURLs(response, func(source string) string {
		return fmt.Sprintf("%s&n=%s&ads_over=%d", source, tvChallenge, over)
	})
	if session.AdsMS > 0 {
		response["adPlacements"] = []any{map[string]any{"adPlacementRenderer": map[string]any{
			"config": map[string]any{"adPlacementConfig": map[string]any{"kind": "AD_PLACEMENT_KIND_START"}},
			"renderer": map[string]any{"instreamVideoAdRenderer": map[string]any{
				"skipOffsetMilliseconds": session.AdsMS,
			}},
		}}}
	}
}

// heldBack says whether the media request is for a stream that holdBack holds.
func heldBack(request *http.Request) bool {
	query := request.URL.Query()
	over, err := strconv.ParseInt(query.Get("ads_over"), decimalBase, 64)
	if err != nil {
		return false
	}
	return query.Get("n") != tvChallengeSolved || time.Now().UnixMilli() < over
}

// serveAccount answers what a signed-in session asks besides videos.
func (server *Server) serveAccount(writer io.Writer, request *http.Request) bool {
	switch {
	case strings.EqualFold(request.Host, accountsHost):
		if request.Method != http.MethodPost || request.URL.Path != rotateCookiesPath {
			writeProxyResponse(writer, http.StatusNotFound, "unknown Google accounts mock path")
			return true
		}
		server.serveRotateCookies(writer, request)
	case request.URL.Path == resultsPath:
		server.serveResults(writer, request)
	case request.URL.Path == tvPlayerPath:
		server.recordFor("tv-player-script", request)
		writeProxyResponse(writer, http.StatusOK, tvPlayerScript)
	default:
		return false
	}
	return true
}
