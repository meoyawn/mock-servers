package youtubewebmock

import (
	"io"
	"net/http"
	"strings"
)

const timedTextPath = "/api/timedtext"

// CaptionTrack is one of a video's caption tracks: its captioner's, or
// YouTube's speech recognition's when Kind is "asr". Every player client's
// response lists the video's tracks; /api/timedtext serves each as json3.
type CaptionTrack struct {
	Language string       `json:"language"`
	Kind     string       `json:"kind,omitempty"`
	Cues     []CaptionCue `json:"cues"`
}

// CaptionCue is one caption line.
type CaptionCue struct {
	StartMs    int64  `json:"start_ms"`
	DurationMs int64  `json:"duration_ms"`
	Text       string `json:"text"`
}

func (server *Server) configureCaptions(video PlaylistVideo) {
	if server.videoCaptions == nil {
		server.videoCaptions = make(map[string][]CaptionTrack)
	}
	server.videoCaptions[video.ID] = video.Captions
}

// addCaptions lists the video's tracks the way the player response does, each
// at a signed address that names a format of its own (srv3), which a client
// replaces with the format it reads.
//
//nolint:goconst // Independent provider response contracts keep their wire keys literal.
func (server *Server) addCaptions(response map[string]any, videoID string) {
	server.mu.Lock()
	tracks := server.videoCaptions[videoID]
	server.mu.Unlock()
	if len(tracks) == 0 {
		return
	}
	listed := make([]any, 0, len(tracks))
	for _, track := range tracks {
		address := "https://" + youtubeWebHost + timedTextPath + "?v=" + videoID +
			"&ei=fixture&caps=asr&opi=112496729&xoaf=5&hl=en&ip=0.0.0.0&ipbits=0&expire=4102444800" +
			"&sparams=ip,ipbits,expire,v,ei,caps,opi,xoaf&signature=FIXTURE.SIGNATURE&key=yt8"
		name, vssID := track.Language, "."+track.Language
		if track.Kind != "" {
			address += "&kind=" + track.Kind
			name, vssID = track.Language+" (auto-generated)", "a."+track.Language
		}
		address += "&lang=" + track.Language + "&fmt=srv3"
		entry := map[string]any{
			"baseUrl": address, "name": map[string]any{"simpleText": name}, "vssId": vssID,
			"languageCode": track.Language, "isTranslatable": true,
		}
		if track.Kind != "" {
			entry["kind"] = track.Kind
		}
		listed = append(listed, entry)
	}
	response["captions"] = map[string]any{"playerCaptionsTracklistRenderer": map[string]any{
		"captionTracks": listed,
		"translationLanguages": []any{
			map[string]any{"languageCode": "de", "languageName": map[string]any{"simpleText": "German"}},
		},
	}}
}

// serveTimedText answers a caption track's address with its json3, which
// is all the mock serves.
func (server *Server) serveTimedText(writer io.Writer, request *http.Request) {
	query := request.URL.Query()
	if query.Get("fmt") != "json3" {
		writeProxyResponse(writer, http.StatusBadRequest, "caption fixtures are json3")
		return
	}
	if query.Get("signature") != "FIXTURE.SIGNATURE" || query.Get("tlang") != "" {
		writeProxyResponse(writer, http.StatusForbidden, "caption address is not one the player listed")
		return
	}
	server.mu.Lock()
	tracks := server.videoCaptions[query.Get("v")]
	server.mu.Unlock()
	for _, track := range tracks {
		if track.Language == query.Get("lang") && track.Kind == query.Get("kind") {
			writeJSON(writer, json3Captions(track))
			return
		}
	}
	// YouTube answers an address it no longer knows with an empty success.
	writeProxyResponse(writer, http.StatusOK, "")
}

// json3Captions is a track the way YouTube writes it. A captioner's line is
// one segment. Speech recognition opens a window, times every word within
// its line, keeps each line up while the next one is said, and appends the
// line break as an event of its own.
//
//nolint:goconst,mnd // Independent provider response contract keeps its wire keys and values literal.
func json3Captions(track CaptionTrack) map[string]any {
	events := []any{}
	if track.Kind == "asr" {
		events = append(events, map[string]any{
			"tStartMs": 0, "dDurationMs": 3600000, "id": 1, "wpWinPosId": 1, "wsWinStyleId": 1,
		})
	}
	for index, cue := range track.Cues {
		if track.Kind != "asr" {
			events = append(events, map[string]any{
				"tStartMs": cue.StartMs, "dDurationMs": cue.DurationMs,
				"segs": []any{map[string]any{"utf8": cue.Text}},
			})
			continue
		}
		shown := cue.DurationMs
		if index+1 < len(track.Cues) {
			shown += track.Cues[index+1].DurationMs
		}
		words := strings.Fields(cue.Text)
		segments := make([]any, 0, len(words))
		for position, word := range words {
			segment := map[string]any{"utf8": word, "acAsrConf": 0}
			if position > 0 {
				segment["utf8"] = " " + word
				segment["tOffsetMs"] = cue.DurationMs * int64(position) / int64(len(words))
			}
			segments = append(segments, segment)
		}
		events = append(events,
			map[string]any{"tStartMs": cue.StartMs, "dDurationMs": shown, "wWinId": 1, "segs": segments},
			map[string]any{
				"tStartMs": cue.StartMs + cue.DurationMs, "dDurationMs": shown - cue.DurationMs,
				"wWinId": 1, "aAppend": 1, "segs": []any{map[string]any{"utf8": "\n"}},
			},
		)
	}
	return map[string]any{"wireMagic": "pb3", "events": events}
}
