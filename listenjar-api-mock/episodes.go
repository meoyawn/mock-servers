package listenjarapimock

import (
	"fmt"
	"net/http"
	"slices"
)

func ownFeed(known *account, request *http.Request) (string, bool) {
	id := request.PathValue("feedId")
	return id, slices.Contains(known.feedIDs, id)
}

func (server *Server) listEpisodes(writer http.ResponseWriter, request *http.Request, known *account) {
	feed, own := ownFeed(known, request)
	if !own {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	answer(writer, http.StatusOK, append([]episode{}, server.episodes[feed]...))
}

// addEpisode adds one, or answers the one with the same source.
func (server *Server) addEpisode(writer http.ResponseWriter, request *http.Request, known *account) {
	feed, own := ownFeed(known, request)
	if !own {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	var asked struct {
		SourceURL       string `json:"sourceUrl"`
		Title           string `json:"title"`
		PublishedAt     string `json:"publishedAt"`
		DurationSeconds *int64 `json:"durationSeconds"`
		Number          *int64 `json:"number"`
	}
	if !decode(writer, request, &asked) {
		return
	}
	made := server.episodes[feed]
	for _, had := range made {
		if had.SourceURL == asked.SourceURL {
			answer(writer, http.StatusOK, had)
			return
		}
	}
	now := episode{
		ID: fmt.Sprintf("%s-%d", feed, len(made)+1), CreatedAt: asked.PublishedAt, PublishedAt: asked.PublishedAt,
		SourceURL: asked.SourceURL, Title: asked.Title, DurationSeconds: asked.DurationSeconds, Number: asked.Number,
	}
	server.episodes[feed] = append(made, now)
	answer(writer, http.StatusCreated, now)
}

// ownEpisode is the index of the request's episode in its feed's; false,
// having answered 404, when there's none.
func (server *Server) ownEpisode(
	writer http.ResponseWriter, request *http.Request, known *account,
) (string, int, bool) {
	if feed, own := ownFeed(known, request); own {
		for at, each := range server.episodes[feed] {
			if each.ID == request.PathValue("episodeId") {
				return feed, at, true
			}
		}
	}
	writer.WriteHeader(http.StatusNotFound)
	return "", 0, false
}

// presign answers where the episode's audio goes: this mock's /test/uploads.
func (server *Server) presign(writer http.ResponseWriter, request *http.Request, known *account) {
	feed, at, found := server.ownEpisode(writer, request, known)
	if !found {
		return
	}
	var asked struct {
		ContentType string `json:"contentType"`
		ByteLength  int64  `json:"byteLength"`
	}
	if !decode(writer, request, &asked) {
		return
	}
	answer(writer, http.StatusCreated, presignedUpload{
		URL:       fmt.Sprintf("http://%s/test/uploads/%s", request.Host, server.episodes[feed][at].ID),
		Method:    http.MethodPut,
		Headers:   map[string]string{"Content-Type": asked.ContentType, "If-None-Match": "*"},
		ExpiresAt: "2099-01-01T00:00:00Z",
	})
}

// complete makes the uploaded audio the episode's.
func (server *Server) complete(writer http.ResponseWriter, request *http.Request, known *account) {
	feed, at, found := server.ownEpisode(writer, request, known)
	if !found {
		return
	}
	live := server.episodes[feed][at]
	audio, uploaded := server.uploads[live.ID]
	if !uploaded {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	length := int64(len(audio.bytes))
	live.ContentType, live.ByteLength, live.UploadedAt = audio.contentType, &length, uploadedAt
	server.episodes[feed][at] = live
	answer(writer, http.StatusOK, live)
}
