package listenjarapimock

import (
	"encoding/json"
	"io"
	"net/http"
)

// What a test makes an account of: without a password it has none, and signs
// in with Google alone, as the Google account of its email.
type testAccount struct {
	User     json.RawMessage   `json:"user"`
	Password string            `json:"password"`
	Feeds    []json.RawMessage `json:"feeds"`
	Passkeys []json.RawMessage `json:"passkeys"`
}

type identified struct {
	ID string `json:"id"`
}

// makeAccount makes a test's account: 409 when its email is taken, since no
// two tests share one.
func (server *Server) makeAccount(writer http.ResponseWriter, request *http.Request) {
	var made testAccount
	if !decode(writer, request, &made) {
		return
	}
	var user struct {
		Email             string `json:"email"`
		StorageLimitBytes *int64 `json:"storageLimitBytes"`
	}
	if err := json.Unmarshal(made.User, &user); err != nil || user.Email == "" {
		http.Error(writer, "an account needs a user with an email", http.StatusBadRequest)
		return
	}
	ids := make([]string, 0, len(made.Feeds))
	for _, feed := range made.Feeds {
		var named identified
		if err := json.Unmarshal(feed, &named); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		ids = append(ids, named.ID)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if _, taken := server.accounts[user.Email]; taken {
		writer.WriteHeader(http.StatusConflict)
		return
	}
	server.accounts[user.Email] = &account{
		email: user.Email, user: made.User, cloud: user.StorageLimitBytes != nil,
		password: made.Password, feeds: made.Feeds, feedIDs: ids,
	}
	server.passkeys[user.Email] = append([]json.RawMessage{}, made.Passkeys...)
	server.google[user.Email] = []googleAccount{}
	if made.Password == "" {
		server.google[user.Email] = []googleAccount{{Sub: "sub-" + user.Email, Email: user.Email}}
	} else {
		server.passwords[user.Email] = true
	}
	writer.WriteHeader(http.StatusNoContent)
}

// listInstalls answers the installs an account's calls came from.
func (server *Server) listInstalls(writer http.ResponseWriter, request *http.Request) {
	server.mu.Lock()
	defer server.mu.Unlock()
	answer(writer, http.StatusOK, append([]string{}, server.installs[request.PathValue("email")]...))
}

// takeUpload is where an episode's audio goes, once.
func (server *Server) takeUpload(writer http.ResponseWriter, request *http.Request) {
	bytes, err := io.ReadAll(request.Body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	id := request.PathValue("id")
	if _, had := server.uploads[id]; had {
		writer.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	server.uploads[id] = upload{contentType: request.Header.Get("Content-Type"), bytes: bytes}
	writer.WriteHeader(http.StatusOK)
}

func (server *Server) giveUpload(writer http.ResponseWriter, request *http.Request) {
	server.mu.Lock()
	audio, had := server.uploads[request.PathValue("id")]
	server.mu.Unlock()
	if !had {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	writer.Header().Set("Content-Type", audio.contentType)
	_, _ = writer.Write(audio.bytes)
}
