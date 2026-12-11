// Package podcasthostmock stands in for a podcast's host: shows of one
// episode each unless asked for more, at /feed.xml?title=…, whose audio and
// video nobody fetches, and whose transcript (`&transcript`) is a few lines
// of WebVTT. It answers for Apple's podcast directory too, which
// finds those shows and their episodes by what a search says
// ("about <title>", "once about <title>" for an episode a feed no longer
// has) and nothing else, its chart empty; and for Listenjar's own feeds, at
// /listenjar/<feed id>.xml. A test publishes a show's next episode at
// /test/episodes. What it doesn't have answers 501 and is listed at
// /test/unknown.
package podcasthostmock

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	readHeaderTimeout = 5 * time.Second
	feedPath          = "/feed.xml"
	audioPath         = "/silence.mp3"
	transcriptPath    = "/transcript.vtt"
	videoPrefix       = "/silence-"
	// EpisodeTitle is every show's first episode's.
	EpisodeTitle = "Ten minutes of nothing"
	about        = "about "
	// Every episode is ten minutes long.
	episodeMillis = 10 * 60 * 1000
	gone          = "once about "
)

// Server is one host.
type Server struct {
	mux     *http.ServeMux
	mu      sync.Mutex
	unknown []string
	// published is how many episodes each show, by title, has had published
	// since the host started.
	published map[string]int
}

// NewServer serves a new host on addr.
func NewServer(addr string) (*http.Server, error) {
	if addr == "" {
		return nil, errors.New("new podcast host mock: listener address is empty")
	}
	return &http.Server{Addr: addr, Handler: NewHandler(), ReadHeaderTimeout: readHeaderTimeout}, nil
}

// NewHandler is a new host.
func NewHandler() *Server {
	server := &Server{mux: http.NewServeMux(), published: map[string]int{}}
	nothing := func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNotFound) }
	server.mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})
	server.mux.HandleFunc("GET /test/unknown", server.listUnknown)
	server.mux.HandleFunc("POST /test/episodes", server.publish)
	server.mux.HandleFunc("GET "+feedPath, server.feed)
	server.mux.HandleFunc("GET /listenjar/{file}", listenjarFeed)
	server.mux.HandleFunc("GET /search", search)
	// Apple's lookup by id: it knows no show by one.
	server.mux.HandleFunc("GET /lookup", func(writer http.ResponseWriter, _ *http.Request) {
		nothingFound(writer)
	})
	server.mux.HandleFunc("GET "+transcriptPath, transcriptFile)
	// Asked for chapters, or a connection to play on: there's nothing to it.
	server.mux.HandleFunc("GET "+audioPath, nothing)
	server.mux.HandleFunc("GET /{video}", func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasPrefix(request.URL.Path, videoPrefix) {
			server.notModeled(writer, request)
			return
		}
		nothing(writer, request)
	})
	return server
}

// ServeHTTP lets any page read it, as the app in a browser does Apple's directory.
func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Access-Control-Allow-Origin", "*")
	// Apple's charts, the older one by country and the newer one: both empty.
	if request.Method == http.MethodGet &&
		(strings.Contains(request.URL.Path, "/rss/toppodcasts/") || strings.Contains(request.URL.Path, "/podcasts/top/")) {
		answer(writer, map[string]any{"feed": map[string]any{}})
		return
	}
	if _, pattern := server.mux.Handler(request); pattern == "" {
		server.notModeled(writer, request)
		return
	}
	server.mux.ServeHTTP(writer, request)
}

func (server *Server) notModeled(writer http.ResponseWriter, request *http.Request) {
	server.mu.Lock()
	server.unknown = append(server.unknown, fmt.Sprintf("%s %s", request.Method, request.URL.RequestURI()))
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNotImplemented)
}

func (server *Server) listUnknown(writer http.ResponseWriter, _ *http.Request) {
	server.mu.Lock()
	defer server.mu.Unlock()
	answer(writer, append([]string{}, server.unknown...))
}

// FeedURL is the feed, at the host serving host, of a show titled title, as
// the app's UI tests name it.
func FeedURL(host, title string) string {
	return "http://" + host + feedPath + "?title=" + url.QueryEscape(title)
}

// local is the host the request came to, as localhost: the name tests use.
func local(request *http.Request) string {
	address, ok := request.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return request.Host
	}
	_, port, err := net.SplitHostPort(address.String())
	if err != nil {
		return request.Host
	}
	return net.JoinHostPort("localhost", port)
}

// nothingFound answers as Apple's directory does when it has nothing.
func nothingFound(writer http.ResponseWriter) {
	answer(writer, map[string]any{"results": []any{}})
}

// search is Apple's answer to a search.
func search(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	term := query.Get("term")
	lost := strings.HasPrefix(term, gone)
	if !lost && !strings.HasPrefix(term, about) {
		nothingFound(writer)
		return
	}
	title := strings.TrimPrefix(strings.TrimPrefix(term, gone), about)
	found := FeedURL(local(request), title)
	results := []any{}
	switch {
	case query.Get("entity") == "podcastEpisode":
		name, guid := EpisodeTitle, "1"
		if lost {
			name, guid = "Ten minutes lost", "gone"
		}
		results = append(results, map[string]any{
			"wrapperType": "podcastEpisode", "trackId": id(title), "trackName": name,
			"collectionName": title, "feedUrl": found, "episodeGuid": guid,
			"releaseDate": "2026-11-28T12:00:00Z", "trackTimeMillis": episodeMillis,
		})
	case !lost:
		results = append(results, map[string]any{
			"collectionId": id(title), "collectionName": title, "artistName": "Nobody", "feedUrl": found, "trackCount": 1,
		})
	}
	answer(writer, map[string]any{"results": results})
}

func id(title string) uint32 {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(title))
	return hash.Sum32()
}

func answer(writer http.ResponseWriter, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write(body)
}
