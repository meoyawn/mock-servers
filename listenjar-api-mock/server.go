// Package listenjarapimock stands in for Listenjar's API as the Listenjar app
// calls it: the operations of the app's public.yaml its tests use, answered
// from memory, and the /wisp/ tunnel the app opens in a browser, which reaches
// only this machine. Accounts are the tests' own (/test/accounts), each test
// its own; what it doesn't have answers 501 and is listed at /test/unknown.
package listenjarapimock

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"
)

const readHeaderTimeout = 5 * time.Second

// Server is one API, with its own accounts.
type Server struct {
	mux *http.ServeMux

	mu       sync.Mutex
	accounts map[string]*account
	// Whose each token is, by email.
	sessions map[string]string
	signIns  int
	// Each feed's episodes, oldest first, by the feed's id.
	episodes map[string][]episode
	// What each listener's devices told of their library, oldest first, by email.
	libraries map[string][]change
	// The installs each account's calls came from, by email.
	installs map[string][]string
	// The Google accounts connected to each account, and its passkeys, by email.
	google   map[string][]googleAccount
	passkeys map[string][]json.RawMessage
	// The accounts that have a password.
	passwords map[string]bool
	// What was uploaded, by its episode's id.
	uploads map[string]upload
	unknown []string
}

type account struct {
	email    string
	user     json.RawMessage
	cloud    bool
	password string
	feeds    []json.RawMessage
	feedIDs  []string
}

type change struct {
	token   string
	follow  bool
	payload json.RawMessage
}

type upload struct {
	contentType string
	bytes       []byte
}

// NewServer serves a new API on addr.
func NewServer(addr string) (*http.Server, error) {
	if addr == "" {
		return nil, errors.New("new Listenjar API mock: listener address is empty")
	}
	return &http.Server{Addr: addr, Handler: NewHandler(), ReadHeaderTimeout: readHeaderTimeout}, nil
}

// NewHandler is a new API with no accounts.
func NewHandler() *Server {
	server := &Server{
		mux:       http.NewServeMux(),
		accounts:  map[string]*account{},
		sessions:  map[string]string{},
		episodes:  map[string][]episode{},
		libraries: map[string][]change{},
		installs:  map[string][]string{},
		google:    map[string][]googleAccount{},
		passkeys:  map[string][]json.RawMessage{},
		passwords: map[string]bool{},
		uploads:   map[string]upload{},
	}
	server.route()
	return server
}

// ServeHTTP lets any page call it, as the app in a browser does, and notes the
// install each signed-in call came from.
func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	header := writer.Header()
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("Access-Control-Expose-Headers", "*")
	if request.Method == http.MethodOptions {
		header.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
		header.Set("Access-Control-Allow-Headers", request.Header.Get("Access-Control-Request-Headers"))
		header.Set("Access-Control-Max-Age", "86400")
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	if _, pattern := server.mux.Handler(request); pattern == "" {
		server.notModeled(writer, request, "")
		return
	}
	server.noteInstall(request)
	server.mux.ServeHTTP(writer, request)
}

func (server *Server) route() {
	server.mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})
	server.mux.HandleFunc("GET /test/unknown", server.listUnknown)
	server.mux.HandleFunc("POST /test/accounts", server.makeAccount)
	server.mux.HandleFunc("GET /test/installs/{email}", server.listInstalls)
	server.mux.HandleFunc("PUT /test/uploads/{id}", server.takeUpload)
	server.mux.HandleFunc("GET /test/uploads/{id}", server.giveUpload)
	server.mux.HandleFunc("GET /wisp/", server.tunnel)
	server.routeAPI()
}

func (server *Server) noteInstall(request *http.Request) {
	install := request.Header.Get("X-Install")
	if install == "" {
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	known := server.accountOf(request)
	if known == nil {
		return
	}
	if slices.Contains(server.installs[known.email], install) {
		return
	}
	server.installs[known.email] = append(server.installs[known.email], install)
}

// notModeled answers 501 for what the mock doesn't have, and lists it.
func (server *Server) notModeled(writer http.ResponseWriter, request *http.Request, why string) {
	what := fmt.Sprintf("%s %s", request.Method, request.URL.RequestURI())
	if why != "" {
		what += ": " + why
	}
	server.mu.Lock()
	server.unknown = append(server.unknown, what)
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNotImplemented)
}

func (server *Server) listUnknown(writer http.ResponseWriter, _ *http.Request) {
	server.mu.Lock()
	defer server.mu.Unlock()
	answer(writer, http.StatusOK, append([]string{}, server.unknown...))
}

func answer(writer http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write(body)
}

// decode reads the request's JSON into into; false, having answered 400, when
// it isn't.
func decode(writer http.ResponseWriter, request *http.Request, into any) bool {
	if err := json.NewDecoder(request.Body).Decode(into); err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}
