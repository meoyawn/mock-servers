// Package duckfunnelmock stands in for duckfunnel's ingest
// (github.com/meoyawn/duckfunnel, api/openapi.yaml): it keeps what each
// client sends, by the ID in its Basic credentials (any secret does), and
// tells tests at /test/told/{client}. A page on any origin may send, as an app
// in a browser does; what it doesn't have answers 501 and is listed at
// /test/unknown.
package duckfunnelmock

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const readHeaderTimeout = 5 * time.Second

// Server is one duckfunnel, with what its clients told.
type Server struct {
	mux     *http.ServeMux
	mu      sync.Mutex
	told    map[string]*told
	unknown []string
}

// What a client told, oldest first.
type told struct {
	Events    []json.RawMessage `json:"events"`
	Online    []json.RawMessage `json:"online"`
	Forgotten []json.RawMessage `json:"forgotten"`
}

// NewServer serves a new duckfunnel on addr.
func NewServer(addr string) (*http.Server, error) {
	if addr == "" {
		return nil, errors.New("new duckfunnel mock: listener address is empty")
	}
	return &http.Server{Addr: addr, Handler: NewHandler(), ReadHeaderTimeout: readHeaderTimeout}, nil
}

// NewHandler is a new duckfunnel that was told nothing.
func NewHandler() *Server {
	server := &Server{mux: http.NewServeMux(), told: map[string]*told{}}
	server.mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})
	server.mux.HandleFunc("GET /test/unknown", server.listUnknown)
	server.mux.HandleFunc("GET /test/told/{client}", server.tell)
	online := server.keep(func(to *told, sent json.RawMessage) {
		to.Online = append(to.Online, sent)
	})
	server.mux.HandleFunc("POST /v1/in", server.takeEvents)
	server.mux.HandleFunc("POST /v1/here", online)
	server.mux.HandleFunc("POST /v1/events", server.takeEvents)
	server.mux.HandleFunc("POST /v1/online", online)
	server.mux.HandleFunc("POST /v1/forget", server.keep(func(to *told, sent json.RawMessage) {
		to.Forgotten = append(to.Forgotten, sent)
	}))
	return server
}

// ServeHTTP answers a page that asks first as duckfunnel does.
func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	header := writer.Header()
	header.Set("Access-Control-Allow-Origin", "*")
	if request.Method == http.MethodOptions && strings.HasPrefix(request.URL.Path, "/v1/") {
		header.Set("Access-Control-Allow-Methods", "POST")
		header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		header.Set("Access-Control-Max-Age", "86400")
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	if _, pattern := server.mux.Handler(request); pattern == "" {
		server.mu.Lock()
		server.unknown = append(server.unknown, fmt.Sprintf("%s %s", request.Method, request.URL.RequestURI()))
		server.mu.Unlock()
		writer.WriteHeader(http.StatusNotImplemented)
		return
	}
	server.mux.ServeHTTP(writer, request)
}

// client is the ID in the request's Basic credentials.
func client(request *http.Request) (string, bool) {
	encoded, basic := strings.CutPrefix(request.Header.Get("Authorization"), "Basic ")
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if !basic || err != nil {
		return "", false
	}
	id, _, found := strings.Cut(string(decoded), ":")
	return id, found && id != ""
}

func (server *Server) of(id string) *told {
	if server.told[id] == nil {
		server.told[id] = &told{Events: []json.RawMessage{}, Online: []json.RawMessage{}, Forgotten: []json.RawMessage{}}
	}
	return server.told[id]
}

func (server *Server) takeEvents(writer http.ResponseWriter, request *http.Request) {
	id, known := client(request)
	if !known {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	var sent struct {
		Events []json.RawMessage `json:"events"`
	}
	if err := json.NewDecoder(request.Body).Decode(&sent); err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	server.mu.Lock()
	to := server.of(id)
	to.Events = append(to.Events, sent.Events...)
	server.mu.Unlock()
	answer(writer, map[string]int{"accepted": len(sent.Events), "duplicate": 0, "dropped": 0})
}

func (server *Server) keep(into func(*told, json.RawMessage)) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		id, known := client(request)
		if !known {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		var sent json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&sent); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		server.mu.Lock()
		into(server.of(id), sent)
		server.mu.Unlock()
		writer.WriteHeader(http.StatusNoContent)
	}
}

func (server *Server) tell(writer http.ResponseWriter, request *http.Request) {
	server.mu.Lock()
	defer server.mu.Unlock()
	answer(writer, server.of(request.PathValue("client")))
}

func (server *Server) listUnknown(writer http.ResponseWriter, _ *http.Request) {
	server.mu.Lock()
	defer server.mu.Unlock()
	answer(writer, append([]string{}, server.unknown...))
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
