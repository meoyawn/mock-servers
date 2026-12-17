package youtubewebmock

import (
	"fmt"
	"io"
	"maps"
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
		server.videoAudioLanguages = make(map[string][]string)
		server.rateLimitedCaptions = make(map[string]bool)
	}
	server.videoCaptions[video.ID] = video.Captions
	server.videoAudioLanguages[video.ID] = video.AudioLanguages
	server.rateLimitedCaptions[video.ID] = video.CaptionsRateLimited
}

// addAudioTracks describes a dubbed video's audio the way the player response
// does: each format with audio carries its track, the original's the default
// one, and each dub adds an audio format of its own. The response it returns
// shares no format with the one it is given, which may be a stored fixture.
//
//nolint:goconst // Independent provider response contracts keep their wire keys literal.
func (server *Server) addAudioTracks(response map[string]any, videoID string) map[string]any {
	server.mu.Lock()
	languages := server.videoAudioLanguages[videoID]
	server.mu.Unlock()
	streaming, ok := response["streamingData"].(map[string]any)
	if len(languages) == 0 || !ok {
		return response
	}
	described := maps.Clone(response)
	streaming = maps.Clone(streaming)
	described["streamingData"] = streaming
	for _, key := range []string{"formats", "adaptiveFormats"} {
		if formats, listed := formatList(streaming[key]); listed {
			streaming[key] = dubbedFormats(formats, languages)
		}
	}
	return described
}

// formatList reads a stored or decoded list of formats.
func formatList(value any) ([]map[string]any, bool) {
	switch listed := value.(type) {
	case []map[string]any:
		return listed, true
	case []any:
		formats := make([]map[string]any, 0, len(listed))
		for _, format := range listed {
			if format, ok := format.(map[string]any); ok {
				formats = append(formats, format)
			}
		}
		return formats, true
	default:
		return nil, false
	}
}

// dubbedFormats copies formats, marking audio as the original language's
// default track, and adds an audio format for each dub.
//
//nolint:goconst // Independent provider response contracts keep their wire keys literal.
func dubbedFormats(formats []map[string]any, languages []string) []map[string]any {
	tracked := make([]map[string]any, 0, len(formats)+len(languages)-1)
	var dubbable map[string]any
	for _, format := range formats {
		format = maps.Clone(format)
		if _, audible := format["audioQuality"]; audible {
			format["audioTrack"] = map[string]any{
				"audioIsDefault": true, "id": languages[0] + ".4", "displayName": languages[0] + " original",
			}
			if dubbable == nil {
				dubbable = format
			}
		}
		tracked = append(tracked, format)
	}
	for _, dub := range languages[1:] {
		if dubbable != nil {
			dubbed := maps.Clone(dubbable)
			dubbed["audioTrack"] = map[string]any{"audioIsDefault": false, "id": dub + ".3", "displayName": dub}
			dubbed["url"] = fmt.Sprint(dubbable["url"]) + "&xtags=acont%3Ddubbed-auto%3Alang%3D" + dub
			tracked = append(tracked, dubbed)
		}
	}
	return tracked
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
	limited := server.rateLimitedCaptions[query.Get("v")]
	server.mu.Unlock()
	if limited {
		writeProxyResponse(writer, http.StatusTooManyRequests, "")
		return
	}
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
