package youtubewebmock

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// SearchVideo is one result, in the order YouTube lists it.
type SearchVideo struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Channel string `json:"channel"`
	// Length is the badge over the thumbnail, such as "4:05". A result without one is live.
	Length string `json:"length,omitempty"`
	// Live streams as it's searched for.
	Live bool `json:"live,omitempty"`
}

// SearchFixture is scoped to one exact query; changing it cannot affect sibling tests.
type SearchFixture struct {
	Query  string        `json:"query"`
	Videos []SearchVideo `json:"videos"`
	// Status other than 200 fails the search.
	Status int `json:"status,omitempty"`
}

func (server *Server) configureSearch(writer http.ResponseWriter, request *http.Request) {
	var fixture SearchFixture
	if err := json.NewDecoder(io.LimitReader(request.Body, playlistControlBodyLimit)).
		Decode(&fixture); err != nil {
		http.Error(writer, fmt.Sprintf("invalid search fixture: %v", err), http.StatusBadRequest)
		return
	}
	if fixture.Query == "" {
		http.Error(writer, "invalid search fixture: query is required", http.StatusBadRequest)
		return
	}
	server.mu.Lock()
	server.searches[fixture.Query] = fixture
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) serveSearch(writer io.Writer, request *http.Request) {
	var body struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, controlBodyLimit)).
		Decode(&body); err != nil || body.Query == "" {
		writeProxyResponse(writer, http.StatusBadRequest, "missing search query")
		return
	}
	server.recordFor(body.Query, request)
	server.waitForGate(body.Query)
	server.mu.Lock()
	fixture, found := server.searches[body.Query]
	server.mu.Unlock()
	if !found {
		writeProxyResponse(writer, http.StatusNotFound, "search not found")
		return
	}
	if fixture.Status != 0 && fixture.Status != http.StatusOK {
		writeProxyResponse(writer, fixture.Status, "injected search failure")
		return
	}
	writeJSON(writer, searchResponse(fixture.Videos))
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func searchResponse(videos []SearchVideo) map[string]any {
	results := make([]map[string]any, 0, len(videos))
	for _, video := range videos {
		results = append(results, map[string]any{"videoRenderer": searchVideoRenderer(video)})
	}
	return map[string]any{
		"estimatedResults": strconv.Itoa(len(videos)),
		"contents": map[string]any{"twoColumnSearchResultsRenderer": map[string]any{
			"primaryContents": map[string]any{"sectionListRenderer": map[string]any{
				"contents": []map[string]any{
					{"itemSectionRenderer": map[string]any{"contents": results}},
				},
			}},
		}},
	}
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func searchVideoRenderer(video SearchVideo) map[string]any {
	text := func(value string) map[string]any {
		return map[string]any{"runs": []map[string]string{{"text": value}}}
	}
	renderer := map[string]any{
		"videoId":            video.ID,
		"thumbnail":          map[string]any{"thumbnails": []any{}},
		"title":              text(video.Title),
		"ownerText":          text(video.Channel),
		"longBylineText":     text(video.Channel),
		"shortViewCountText": map[string]string{"simpleText": "1M views"},
	}
	if video.Live {
		renderer["badges"] = []map[string]any{{"metadataBadgeRenderer": map[string]string{
			"style": "BADGE_STYLE_TYPE_LIVE_NOW", "label": "LIVE",
		}}}
	}
	if video.Length != "" {
		length := map[string]string{"simpleText": video.Length}
		renderer["lengthText"] = length
		renderer["thumbnailOverlays"] = []map[string]any{{
			"thumbnailOverlayTimeStatusRenderer": map[string]any{"text": length, "style": "DEFAULT"},
		}}
	}
	return renderer
}
