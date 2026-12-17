package youtubewebmock

import (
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
}

// configureChapters records the chapters a video's watch page lists. The
// caller holds server.mu.
func (server *Server) configureChapters(video PlaylistVideo) {
	if server.videoChapters == nil {
		server.videoChapters = make(map[string]videoChapters)
	}
	server.videoChapters[video.ID] = videoChapters{creator: video.Chapters, auto: video.AutoChapters}
}

// serveVideoWatchNext answers a video's watch page the way YouTube's next
// endpoint does: its player bar's markers carry the creator's chapters
// (DESCRIPTION_CHAPTERS) and YouTube's own (AUTO_CHAPTERS). A video without
// chapters has no player bar.
//
//nolint:goconst // Independent provider response contracts keep their wire keys literal.
func (server *Server) serveVideoWatchNext(writer io.Writer, request *http.Request, videoID string) {
	server.recordFor(videoID, request)
	server.mu.Lock()
	chapters := server.videoChapters[videoID]
	server.mu.Unlock()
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
	response := map[string]any{"responseContext": map[string]any{}}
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
