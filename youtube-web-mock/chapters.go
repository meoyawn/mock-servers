package youtubewebmock

import (
	"fmt"
	"io"
	"net/http"
)

// Chapter is one of a video's chapters on its watch page's player bar.
type Chapter struct {
	StartMs int64  `json:"start_ms"`
	Title   string `json:"title"`
}

type videoChapters struct {
	creator, auto []Chapter
	blocked       bool
}

// configureChapters records the chapters a video's watch page lists. The
// caller holds server.mu.
func (server *Server) configureChapters(video PlaylistVideo) {
	if server.videoChapters == nil {
		server.videoChapters = make(map[string]videoChapters)
	}
	server.videoChapters[video.ID] = videoChapters{
		creator: video.Chapters, auto: video.AutoChapters, blocked: video.WatchPageBlocked,
	}
}

// automatedQueriesPage is the page Google answers a computer it takes for a
// bot with, in place of whatever was asked.
const automatedQueriesPage = `<html><head><title>Sorry...</title></head><body>` +
	`<h1>We're sorry...</h1><p>... but your computer or network may be sending automated queries. ` +
	`To protect our users, we can't process your request right now.</p></body></html>`

// serveVideoWatchNext answers a video's watch page the way YouTube's next
// endpoint does: its player bar's markers carry the creator's chapters
// (DESCRIPTION_CHAPTERS) and YouTube's own (AUTO_CHAPTERS). A video without
// chapters has no player bar. Both columns of the page are there, empty:
// YouTube.js reads the player bar only of a page that has them. A blocked
// video's watch page is Google's page for automated queries.
//
//nolint:goconst // Independent provider response contracts keep their wire keys literal.
func (server *Server) serveVideoWatchNext(writer io.Writer, request *http.Request, videoID string) {
	server.recordFor(videoID, request)
	server.mu.Lock()
	chapters := server.videoChapters[videoID]
	server.mu.Unlock()
	if chapters.blocked {
		_, _ = fmt.Fprintf(
			writer,
			"HTTP/1.1 403 Forbidden\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Length: %d\r\n"+
				"Connection: close\r\n\r\n%s",
			len(automatedQueriesPage),
			automatedQueriesPage,
		)
		return
	}
	markers := []map[string]any{}
	for _, marker := range []struct {
		key      string
		chapters []Chapter
	}{{"DESCRIPTION_CHAPTERS", chapters.creator}, {"AUTO_CHAPTERS", chapters.auto}} {
		if len(marker.chapters) == 0 {
			continue
		}
		renderers := make([]map[string]any, 0, len(marker.chapters))
		for _, chapter := range marker.chapters {
			renderers = append(renderers, map[string]any{"chapterRenderer": map[string]any{
				"title":                map[string]string{"simpleText": chapter.Title},
				"timeRangeStartMillis": chapter.StartMs,
				"thumbnail":            map[string]any{"thumbnails": []any{}},
			}})
		}
		markers = append(markers, map[string]any{
			"key": marker.key, "value": map[string]any{"chapters": renderers},
		})
	}
	response := map[string]any{
		"responseContext": map[string]any{},
		"contents": map[string]any{"twoColumnWatchNextResults": map[string]any{
			"results": map[string]any{"results": map[string]any{"contents": []any{}}},
			"secondaryResults": map[string]any{
				"secondaryResults": map[string]any{"results": []any{}},
			},
		}},
	}
	if len(markers) > 0 {
		response["playerOverlays"] = map[string]any{"playerOverlayRenderer": map[string]any{
			"decoratedPlayerBarRenderer": map[string]any{"decoratedPlayerBarRenderer": map[string]any{
				"playerBar": map[string]any{"multiMarkersPlayerBarRenderer": map[string]any{
					"visibleOnLoad": map[string]any{"key": markers[0]["key"]},
					"markersMap":    markers,
				}},
			}},
		}}
	}
	writeJSON(writer, response)
}
