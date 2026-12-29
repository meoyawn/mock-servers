package youtubewebmock

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	playlistControlBodyLimit = 1 << 20
	continuationFieldCount   = 4
)

// CookieSession contains only synthetic test credentials. Never use browser exports here.
type CookieSession struct {
	Expected string `json:"expected"`
	Rotate   string `json:"rotate,omitempty"`
	// TV shows it to nobody signed out, and to its account through a TV client
	// alone, by the TV player script (tvPlayerScript).
	TV bool `json:"tv,omitempty"`
	// AdsMS is how long the ads before it last, which hold back its streams.
	AdsMS int `json:"ads_ms,omitempty"`
}

// PlaylistVideo models visible and unavailable entries independently of absence.
type PlaylistVideo struct {
	ID              string         `json:"id"`
	MediaFixture    string         `json:"media_fixture,omitempty"`
	Title           string         `json:"title,omitempty"`
	ThumbnailURL    string         `json:"thumbnail_url,omitempty"`
	PublishedAt     string         `json:"published_at,omitempty"`
	UploadedAt      string         `json:"uploaded_at,omitempty"`
	CookieSession   *CookieSession `json:"cookie_session,omitempty"`
	DurationSeconds *int64         `json:"duration_seconds,omitempty"`
	Unavailable     bool           `json:"unavailable,omitempty"`
	Malformed       bool           `json:"malformed,omitempty"`
	Lockup          bool           `json:"lockup,omitempty"`
	ToggleableMenu  bool           `json:"toggleable_menu,omitempty"`
	UnknownMenu     bool           `json:"unknown_menu,omitempty"`
	MalformedMenu   bool           `json:"malformed_menu,omitempty"`
	UnknownItem     bool           `json:"unknown_item,omitempty"`
	// Message is YouTube's word in place of videos, as it says an emptied playlist has none.
	Message             bool   `json:"message,omitempty"`
	EmptyNode           bool   `json:"empty_node,omitempty"`
	MissingTitle        bool   `json:"missing_title,omitempty"`
	Hidden              bool   `json:"hidden,omitempty"`
	PlaybackUnavailable bool   `json:"playback_unavailable,omitempty"`
	PlaybackSubreason   string `json:"playback_subreason,omitempty"`
	MediaForbidden      bool   `json:"media_forbidden,omitempty"`
	RefusedAudioVariant bool   `json:"refused_audio_variant,omitempty"`
	// Refused720p refuses the downloads of a DASH video's 720p picture.
	// Fixture720p serves another fixture as that picture. DASHPictures are its
	// pictures, two at most and the smaller first, in place of 1280x720 and
	// 1920x1080.
	Refused720p               bool     `json:"refused_720p,omitempty"`
	Fixture720p               string   `json:"fixture_720p,omitempty"`
	DASHPictures              [][2]int `json:"dash_pictures,omitempty"`
	MobileMediaProbeForbidden bool     `json:"mobile_media_probe_forbidden,omitempty"`
	EmbeddedMediaForbidden    bool     `json:"embedded_media_forbidden,omitempty"`
	NativeMediaForbidden      bool     `json:"native_media_forbidden,omitempty"`
	// NativeMediaCutShort gives only the first range of what NativeMediaForbidden
	// refuses whole, as YouTube does for a network it has grown wary of.
	NativeMediaCutShort bool `json:"native_media_cut_short,omitempty"`
	// MediaPaddingBytes lengthens each of its MP4 media files with a free box
	// that long, which players skip, so that downloading one takes several
	// ranges, as a long video's does.
	MediaPaddingBytes         uint32 `json:"media_padding_bytes,omitempty"`
	NativePlaybackUnavailable bool   `json:"native_playback_unavailable,omitempty"`
	LoginRequired             bool   `json:"login_required,omitempty"`
	// FirstVisitorBotChecked bot-checks the first visitor to ask for it, each
	// time they ask, and no other: a session YouTube has taken against.
	FirstVisitorBotChecked bool `json:"first_visitor_bot_checked,omitempty"`
	Private                bool `json:"private,omitempty"`
	SABR                   bool `json:"sabr,omitempty"`
	MobileSABR             bool `json:"mobile_sabr,omitempty"`
	EmbeddingDisabled      bool `json:"embedding_disabled,omitempty"`
	// CombinedFile lists, beside a DASH video's streams, the 640x360 file with
	// both picture and sound that YouTube has of most videos. YouTube declares
	// its sound low-complexity AAC at 22.05 kHz, as it is here; theirs is really
	// high-efficiency AAC over that rate, which FFmpeg has no encoder for.
	CombinedFile bool `json:"combined_file,omitempty"`
	// WithheldFrom are the player clients, by number, that YouTube lists the
	// DASH streams to without their URLs, as it does for accounts it serves
	// only over its own streaming protocol.
	WithheldFrom     []string `json:"withheld_from,omitempty"`
	PlayerDisconnect bool     `json:"player_disconnect,omitempty"`
	// RateLimited answers every player client the way YouTube answers a
	// session it has rate-limited; NativeRateLimited limits only VisionOS.
	RateLimited       bool `json:"rate_limited,omitempty"`
	NativeRateLimited bool `json:"native_rate_limited,omitempty"`
	LiveOffline       bool `json:"live_offline,omitempty"`
	// Live streams as it's asked for; Upcoming has yet to.
	Live     bool `json:"live,omitempty"`
	Upcoming bool `json:"upcoming,omitempty"`
	// Owner is the channel it's of.
	Owner       *Owner `json:"owner,omitempty"`
	Description string `json:"description,omitempty"`
	// PostLive answers like a stream that ended moments ago, before YouTube
	// processed its VOD: segmented media without a known byte length.
	PostLive bool `json:"post_live,omitempty"`
	// Captions are the video's caption tracks, which every player client lists.
	Captions []CaptionTrack `json:"captions,omitempty"`
	// AudioLanguages are a dubbed video's audio tracks: its original audio's
	// language first, then YouTube's dubs. Every player client lists them.
	AudioLanguages []string `json:"audio_languages,omitempty"`
	// CaptionsRateLimited answers its caption reads with 429, as YouTube
	// does once a client has read too many.
	CaptionsRateLimited bool `json:"captions_rate_limited,omitempty"`
	// Chapters are the creator's chapters, from timestamps in the description;
	// AutoChapters are the ones YouTube made. The watch page's player bar
	// lists both, the creator's first.
	Chapters     []Chapter `json:"chapters,omitempty"`
	AutoChapters []Chapter `json:"auto_chapters,omitempty"`
	// WatchPageBlocked answers its watch page with Google's 403 page for
	// automated queries, as YouTube does once it takes a computer's requests
	// for automated ones.
	WatchPageBlocked bool `json:"watch_page_blocked,omitempty"`
}

type videoDates struct {
	published, uploaded string
}

// PlaylistFixture is scoped to a unique test playlist; changing it cannot affect sibling tests.
type PlaylistFixture struct {
	ID          string            `json:"id"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description,omitempty"`
	ArtworkURL  string            `json:"artwork_url,omitempty"`
	TitlePrefix string            `json:"title_prefix,omitempty"`
	Pages       [][]PlaylistVideo `json:"pages"`
	FailPage    *int              `json:"fail_page,omitempty"`
	// Owner is the channel whose playlist it is.
	Owner *Owner `json:"owner,omitempty"`
	// Artist is whose release it is, which only its watch page says.
	Artist *Owner `json:"artist,omitempty"`
	// HiddenVideos are omitted by YouTube, so their IDs cannot prove absence.
	HiddenVideos   int  `json:"hidden_videos,omitempty"`
	PreferenceForm bool `json:"preference_form,omitempty"`
	ItemSection    bool `json:"item_section,omitempty"`
	UnknownAlert   bool `json:"unknown_alert,omitempty"`
	// Sort is the order its pages are in, by its name in the sort menu a
	// podcast's playlist has: Latest, Oldest, Popular or Creator provided.
	// Asked for Latest or Oldest, it lists by PublishedAt instead. Without
	// one it has no menu, as other playlists have none.
	Sort string `json:"sort,omitempty"`
}

func (server *Server) configurePlaylist(writer http.ResponseWriter, request *http.Request) {
	var fixture PlaylistFixture
	if err := json.NewDecoder(io.LimitReader(request.Body, playlistControlBodyLimit)).
		Decode(&fixture); err != nil || !validPlaylistID(fixture.ID) ||
		len(fixture.Pages) == 0 || !validPlaylistSort(fixture.Sort) {
		http.Error(writer, "invalid playlist fixture", http.StatusBadRequest)
		return
	}
	// YouTube's sort menu heads an item section.
	fixture.ItemSection = fixture.ItemSection || fixture.Sort != ""
	media := make(map[string]map[string]any)
	for _, page := range fixture.Pages {
		for _, video := range page {
			if video.MediaFixture != "" {
				response, err := server.fixturePlayerResponse(
					request.Context(),
					video.ID,
					video.MediaFixture,
				)
				if err != nil {
					http.Error(writer, err.Error(), http.StatusBadRequest)
					return
				}
				media[video.ID] = response
			}
		}
	}
	server.mu.Lock()
	server.playlists[fixture.ID] = fixture
	for _, page := range fixture.Pages {
		for _, video := range page {
			server.videoTitles[video.ID] = video.Title
			server.fixturePlayers[video.ID] = media[video.ID]
			server.videoArtwork[video.ID] = video.ThumbnailURL
			server.videoDates[video.ID] = videoDates{
				published: video.PublishedAt,
				uploaded:  video.UploadedAt,
			}
			server.unavailableVideos[video.ID] = video.PlaybackUnavailable
			server.playbackSubreasons[video.ID] = video.PlaybackSubreason
			server.sabrVideos[video.ID] = video.SABR
			server.mobileSABR[video.ID] = video.MobileSABR
			server.embeddingDisabled[video.ID] = video.EmbeddingDisabled
			server.configureLogin(video)
			server.configureMedia(video)
			server.nativeUnavailableVideos[video.ID] = video.NativePlaybackUnavailable
			server.cookieSessions[video.ID] = video.CookieSession
			server.playerDisconnects[video.ID] = video.PlayerDisconnect
			server.rateLimitedVideos[video.ID] = video.RateLimited
			server.nativeRateLimited[video.ID] = video.NativeRateLimited
			server.configureDetails(video)
		}
	}
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

// configureMedia sets which of the video's media downloads YouTube refuses,
// and how much longer its media files are than the fixtures.
func (server *Server) configureMedia(video PlaylistVideo) {
	server.forbiddenMedia[video.ID] = video.MediaForbidden
	server.refusedAudioVariants[video.ID] = video.RefusedAudioVariant
	if server.videos720p == nil {
		server.videos720p = make(map[string]PlaylistVideo)
	}
	server.videos720p[video.ID] = video
	server.mobileForbiddenProbes[video.ID] = video.MobileMediaProbeForbidden
	server.embeddedForbiddenMedia[video.ID] = video.EmbeddedMediaForbidden
	server.nativeForbiddenMedia[video.ID] = video.NativeMediaForbidden
	server.nativeCutShortMedia[video.ID] = video.NativeMediaCutShort
	if server.mediaPadding == nil {
		server.mediaPadding = make(map[string]uint32)
	}
	server.mediaPadding[video.ID] = video.MediaPaddingBytes
}

// configureLogin sets who the video wants signed in: everyone, or the first
// visitor to ask from now on.
func (server *Server) configureLogin(video PlaylistVideo) {
	server.loginRequiredVideos[video.ID] = video.loginReason()
	delete(server.botChecked, video.ID)
	if !video.FirstVisitorBotChecked {
		return
	}
	if server.botChecked == nil {
		server.botChecked = make(map[string]string)
	}
	server.botChecked[video.ID] = ""
}

func (video PlaylistVideo) loginReason() string {
	if video.Private {
		return "Private video"
	}
	if video.LoginRequired {
		return botCheckReason
	}
	return ""
}

func (server *Server) servePlaylist(writer io.Writer, request *http.Request) {
	asked, err := parsePlaylistRequest(request)
	if err != nil {
		writeProxyResponse(writer, http.StatusBadRequest, err.Error())
		return
	}
	id, page := asked.id, asked.page
	// Each page is also recorded under its gate's name, id:page, so a test
	// can tell a first page from the ones listing goes on to.
	server.recordFor(id, request)
	server.recordFor(fmt.Sprintf("%s:%d", id, page), request)
	server.waitForGate(fmt.Sprintf("%s:%d", id, page))
	server.mu.Lock()
	fixture, found := server.playlists[id]
	server.mu.Unlock()
	if !found {
		if shorts, kept := server.shortsPlaylist(id); kept {
			writeJSON(writer, shorts)
			return
		}
		writeJSON(writer, playlistResponse(strings.TrimPrefix(id, "PL")))
		return
	}
	if fixture.FailPage != nil && *fixture.FailPage == page {
		writeProxyResponse(writer, http.StatusServiceUnavailable, "injected playlist failure")
		return
	}
	if page < 0 || page >= len(fixture.Pages) {
		writeProxyResponse(writer, http.StatusBadRequest, "page outside fixture")
		return
	}
	fixture, err = fixture.sorted(asked.sort)
	if err != nil {
		writeProxyResponse(writer, http.StatusBadRequest, err.Error())
		return
	}
	entries := playlistEntries(fixture.Pages[page], fixture.TitlePrefix, asked.showUnavailable)
	writeJSON(writer, playlistPageResponse(fixture, entries, asked))
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func playlistPageResponse(fixture PlaylistFixture, entries []map[string]any, asked playlistRequest) map[string]any {
	id, page := asked.id, asked.page
	if page+1 < len(fixture.Pages) {
		// Continuation tokens retain the initial browse mode, independently of
		// the stable id:page request gates used by integrated tests.
		token := fmt.Sprintf("%s:%d:%t:%s", id, page+1, asked.showUnavailable, asked.sort)
		if fixture.ItemSection {
			entries = append(entries, playlistContinuationView(token))
		} else {
			entries = append(entries, map[string]any{"continuationItemRenderer": map[string]any{
				"trigger": "CONTINUATION_TRIGGER_ON_ITEM_SHOWN",
				"continuationEndpoint": map[string]any{
					"continuationCommand": map[string]string{
						"token":   token,
						"request": "CONTINUATION_REQUEST_TYPE_BROWSE",
					},
				},
			}})
		}
	}
	if page > 0 {
		response := map[string]any{
			"onResponseReceivedActions": []map[string]any{
				{"appendContinuationItemsAction": map[string]any{"continuationItems": entries}},
			},
		}
		if fixture.ItemSection {
			// Structural fixture based on the 2026-10-22 capture: continuation
			// responses retain bodyless tab chrome alongside the append action.
			response["contents"] = map[string]any{
				"twoColumnBrowseResultsRenderer": map[string]any{"tabs": []any{
					map[string]any{
						"tabRenderer": map[string]any{"selected": true, "title": "Playlist"},
					},
				}},
			}
		}
		return response
	}
	if asked.mobile {
		return playlistMobileResponse(fixture, entries)
	}
	return playlistInitialResponse(fixture, entries, asked.showUnavailable)
}

// mobilePageSize is how many videos the mobile website lists first.
const mobilePageSize = 20

// playlistMobileResponse is a playlist's page on YouTube's mobile website: one
// column of fewer videos, and how many there are in its header alone, a
// channel's uploads in one of its own.
//
//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func playlistMobileResponse(fixture PlaylistFixture, entries []map[string]any) map[string]any {
	// Structural fixture based on the 2026-12-28 capture.
	if len(entries) > mobilePageSize {
		entries = entries[:mobilePageSize]
	}
	count := strconv.Itoa(fixture.videoCount())
	header := map[string]any{"pageHeaderRenderer": map[string]any{"content": map[string]any{
		"pageHeaderViewModel": map[string]any{"metadata": map[string]any{"contentMetadataViewModel": map[string]any{
			"metadataRows": []any{
				map[string]any{"metadataParts": []any{map[string]any{"text": map[string]string{"content": "Local channel"}}}},
				map[string]any{"metadataParts": []any{
					map[string]any{"text": map[string]string{"content": "Playlist"}},
					map[string]any{"text": map[string]string{"content": count + " videos"}},
					map[string]any{"text": map[string]string{"content": "1,234 views"}},
				}},
			},
		}}},
	}}}
	if strings.HasPrefix(fixture.ID, "UU") {
		header = map[string]any{"playlistHeaderRenderer": map[string]any{
			"playlistId": fixture.ID,
			"numVideosText": map[string]any{"runs": []any{
				map[string]string{"text": count}, map[string]string{"text": " videos"},
			}},
			"viewCountText": map[string]any{"runs": []any{map[string]string{"text": "1,234 views"}}},
		}}
	}
	section := map[string]any{"contents": entries}
	if fixture.Sort != "" {
		section["header"] = playlistSortMenu(fixture)
	}
	return map[string]any{
		"header": header,
		"contents": map[string]any{"singleColumnBrowseResultsRenderer": map[string]any{"tabs": []any{
			map[string]any{"tabRenderer": map[string]any{"selected": true, "content": map[string]any{
				"sectionListRenderer": map[string]any{"contents": []any{
					map[string]any{"itemSectionRenderer": section},
				}},
			}}},
		}}},
	}
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func playlistInitialResponse(fixture PlaylistFixture, entries []map[string]any,
	showUnavailable bool,
) map[string]any {
	title := fixture.Title
	if title == "" {
		title = "Local sync playlist " + fixture.ID
	}
	metadata := map[string]string{"title": title}
	// YouTube leaves the key out of a playlist that has no description.
	if fixture.Description != "" {
		metadata["description"] = fixture.Description
	}
	response := map[string]any{
		"metadata": map[string]any{"playlistMetadataRenderer": metadata},
		"contents": map[string]any{
			"twoColumnBrowseResultsRenderer": map[string]any{
				"tabs": []map[string]any{
					{
						"tabRenderer": map[string]any{
							"content": map[string]any{
								"sectionListRenderer": map[string]any{
									"contents": []map[string]any{
										{
											"playlistVideoListRenderer": map[string]any{
												"contents": entries,
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	response["sidebar"] = playlistSidebar(fixture, title)
	if fixture.ItemSection {
		response["contents"] = playlistSectionContents(fixture, entries)
	}
	if fixture.PreferenceForm {
		response["actions"] = playlistPreferences()
	}
	if fixture.HiddenVideos > 0 {
		message := fmt.Sprintf("%d unavailable videos are hidden", fixture.HiddenVideos)
		if showUnavailable {
			message = "Unavailable videos will be hidden during playback"
		}
		response["alerts"] = []map[string]any{{"alertWithButtonRenderer": map[string]any{
			"type": "INFO",
			"text": map[string]string{"simpleText": message},
		}}}
	}
	if fixture.UnknownAlert {
		response["alerts"] = []any{map[string]any{"unrecognizedAlertRenderer": map[string]any{
			"type": "WARNING",
			"text": map[string]string{"simpleText": "Some playlist items are omitted"},
		}}}
	}
	return response
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func playlistContinuationView(token string) map[string]any {
	return map[string]any{"continuationItemViewModel": map[string]any{
		"trigger": "CONTINUATION_TRIGGER_ON_ITEM_SHOWN",
		"continuationCommand": map[string]any{"innertubeCommand": map[string]any{
			"commandMetadata": map[string]any{"webCommandMetadata": map[string]any{
				"sendPost": true, "apiUrl": browsePath,
			}},
			"continuationCommand": map[string]string{
				"token": token, "request": "CONTINUATION_REQUEST_TYPE_BROWSE",
			},
		}},
	}}
}

func validPlaylistID(id string) bool {
	return strings.HasPrefix(id, "PL") || strings.HasPrefix(id, "UU")
}

// playlistRequest is what a browse request asks of a playlist: one of its
// pages, in the order sort names, or its own.
type playlistRequest struct {
	id              string
	page            int
	showUnavailable bool
	sort            string
	mobile          bool
}

func parsePlaylistRequest(request *http.Request) (playlistRequest, error) {
	var body struct {
		BrowseID     string `json:"browseId"`
		Continuation string `json:"continuation"`
		Params       string `json:"params"`
		Context      struct {
			Client struct {
				Name string `json:"clientName"`
			} `json:"client"`
		} `json:"context"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, controlBodyLimit)).Decode(&body); err != nil {
		return playlistRequest{}, errors.New("invalid playlist request")
	}
	asked := playlistRequest{id: strings.TrimPrefix(body.BrowseID, "VL"), mobile: body.Context.Client.Name == "MWEB"}
	asked.showUnavailable, asked.sort = parsePlaylistParams(body.Params)
	if body.Continuation != "" {
		parts := strings.Split(body.Continuation, ":")
		if len(parts) != continuationFieldCount {
			return playlistRequest{}, errors.New("invalid continuation")
		}
		asked.id, asked.sort = parts[0], parts[3]
		var err error
		asked.page, err = strconv.Atoi(parts[1])
		if err != nil {
			return playlistRequest{}, errors.New("invalid page")
		}
		asked.showUnavailable, err = strconv.ParseBool(parts[2])
		if err != nil {
			return playlistRequest{}, errors.New("invalid availability mode")
		}
	}
	if !validPlaylistID(asked.id) {
		return playlistRequest{}, errors.New("invalid playlist")
	}
	return asked, nil
}

func playlistEntries(videos []PlaylistVideo, titlePrefix string, showUnavailable bool) []map[string]any {
	entries := make([]map[string]any, 0, len(videos))
	for _, video := range videos {
		if video.Hidden && !showUnavailable {
			continue
		}
		entries = append(entries, playlistEntry(video, titlePrefix))
	}
	return entries
}

// playlistOther is what the playlist lists in place of video, if anything.
//
//nolint:goconst // Independent provider response contracts keep their wire keys literal.
func playlistOther(video PlaylistVideo) map[string]any {
	switch {
	case video.EmptyNode:
		return map[string]any{}
	case video.UnknownItem:
		return map[string]any{"unrecognizedPlaylistItemRenderer": map[string]any{"videoId": video.ID}}
	case video.Message:
		return map[string]any{"messageRenderer": map[string]any{
			"text": map[string]any{"simpleText": "This playlist has no videos."},
		}}
	default:
		return nil
	}
}

//nolint:goconst,mnd // Independent provider response contracts keep their wire keys and fixture values literal.
func playlistEntry(video PlaylistVideo, titlePrefix string) map[string]any {
	if entry := playlistOther(video); entry != nil {
		return entry
	}
	title := "Local video " + video.ID
	if titlePrefix != "" {
		title = titlePrefix + video.ID
	}
	if video.Title != "" {
		title = video.Title
	}
	if video.Unavailable {
		title = "[Private video]"
	}
	duration := int64(2)
	if video.DurationSeconds != nil {
		duration = *video.DurationSeconds
	}
	durationText := fmt.Sprintf("%d:%02d:%02d", duration/int64(time.Hour/time.Second),
		duration/int64(time.Minute/time.Second)%int64(time.Minute/time.Second),
		duration%int64(time.Minute/time.Second))
	if duration == 0 {
		durationText = ""
	}
	if video.Lockup {
		return playlistLockup(video, title, durationText)
	}
	if video.Unavailable {
		return playlistUnavailableEntry(video, title)
	}
	renderer := map[string]any{
		"videoId":    video.ID,
		"isPlayable": true,
		"title": map[string]any{
			"runs": []map[string]string{{"text": title}},
			"accessibility": map[string]any{
				"accessibilityData": map[string]string{"label": title},
			},
		},
		"lengthSeconds":      strconv.FormatInt(duration, 10),
		"lengthText":         map[string]string{"simpleText": durationText},
		"thumbnail":          map[string]any{"thumbnails": []any{}},
		"navigationEndpoint": playlistWatchEndpoint(video.ID),
	}
	if duration == 0 {
		delete(renderer, "lengthSeconds")
		delete(renderer, "lengthText")
	}
	if video.Malformed {
		delete(renderer, "title")
	}
	video.describe(renderer)
	return map[string]any{"playlistVideoRenderer": renderer}
}

// playlistUnavailableEntry lists a private or deleted video as YouTube does:
// its placeholder title alone, with no label, length or owner, and not playable.
func playlistUnavailableEntry(video PlaylistVideo, title string) map[string]any {
	renderer := map[string]any{
		"videoId":            video.ID,
		"title":              map[string]any{"runs": []map[string]string{{"text": title}}},
		"thumbnail":          map[string]any{"thumbnails": []any{}},
		"navigationEndpoint": playlistWatchEndpoint(video.ID),
	}
	if video.Malformed {
		delete(renderer, "title")
	}
	return map[string]any{"playlistVideoRenderer": renderer}
}

func playlistWatchEndpoint(videoID string) map[string]any {
	return map[string]any{"watchEndpoint": map[string]string{"videoId": videoID}}
}

func playlistLockup(video PlaylistVideo, title, durationText string) map[string]any {
	metadata := map[string]any{"title": map[string]string{"content": title}}
	if video.MissingTitle {
		delete(metadata, "title")
	}
	if video.ToggleableMenu {
		metadata["menuButton"] = playlistMenu(video)
	}
	if age, ok := video.age(true); ok {
		metadata["metadata"] = map[string]any{"contentMetadataViewModel": map[string]any{
			"metadataRows": []any{map[string]any{"metadataParts": []any{
				map[string]any{"text": map[string]string{"content": "2 views"}},
				map[string]any{"text": map[string]string{"content": age}},
			}}},
		}}
	}
	return map[string]any{"lockupViewModel": map[string]any{
		"contentId":   video.ID,
		"contentType": "LOCKUP_CONTENT_TYPE_VIDEO",
		"contentImage": map[string]any{
			"thumbnailViewModel": map[string]any{
				"image": map[string]any{"sources": []any{}},
				"overlays": []any{
					map[string]any{
						"thumbnailOverlayBadgeViewModel": map[string]any{
							"thumbnailBadges": []any{
								map[string]any{
									"thumbnailBadgeViewModel": map[string]any{
										"text":       durationText,
										"badgeStyle": "THUMBNAIL_BADGE_STYLE_DEFAULT",
									},
								},
							},
						},
					},
				},
			},
		},
		"metadata": map[string]any{"lockupMetadataViewModel": metadata},
	}}
}

// age says how long ago the video came out, as YouTube's listings say it:
// rounded down, in days up to two weeks, then weeks, months and years. A
// lockup says it short (`3d ago`), an older renderer in words (`3 days ago`).
// Nothing for a video without a [PlaylistVideo.PublishedAt].
//
//nolint:mnd // YouTube's own thresholds.
func (video PlaylistVideo) age(short bool) (string, bool) {
	published, err := time.Parse(time.RFC3339, video.PublishedAt)
	if err != nil {
		return "", false
	}
	age := time.Since(published)
	days := int(age.Hours() / 24)
	var count int
	var unit, abbreviation string
	switch {
	case age < time.Hour:
		count, unit, abbreviation = int(age.Minutes()), "minute", "m"
	case days < 1:
		count, unit, abbreviation = int(age.Hours()), "hour", "h"
	case days < 14:
		count, unit, abbreviation = days, "day", "d"
	case days < 30:
		count, unit, abbreviation = days/7, "week", "w"
	case days < 365:
		count, unit, abbreviation = max(1, days*12/365), "month", "mo"
	default:
		count, unit, abbreviation = days/365, "year", "y"
	}
	if short {
		return fmt.Sprintf("%d%s ago", count, abbreviation), true
	}
	if count != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s ago", count, unit), true
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func playlistMenu(video PlaylistVideo) map[string]any {
	sheet := map[string]any{
		"content": map[string]any{
			"listViewModel": map[string]any{"listItems": []any{
				map[string]any{
					"toggleableListItemViewModel": map[string]any{
						"defaultListItem": map[string]any{
							"listItemViewModel": map[string]any{
								"title": map[string]string{
									"content": "Mark as watched",
								},
							},
						},
						"toggledListItem": map[string]any{
							"listItemViewModel": map[string]any{
								"title": map[string]string{
									"content": "Mark as unwatched",
								},
							},
						},
						"initialState": map[string]bool{
							"isToggled": false,
						},
						"entityKey":          video.ID,
						"entitySelectorType": "TOGGLEABLE_LIST_ITEM_ENTITY_SELECTOR_TYPE_TOGGLE_MENU_SERVICE_ITEM_ENTITY",
					},
				},
			}},
		},
	}
	// These faults exercise tolerance of unrelated UI; they are not
	// captured provider regressions.
	if video.UnknownMenu {
		sheet["content"] = map[string]any{
			"listViewModel": map[string]any{"listItems": []any{
				map[string]any{
					"unrecognizedMenuItemViewModel": map[string]any{
						"title": map[string]string{"content": "Synthetic menu action"},
					},
				},
			}},
		}
	}
	if video.MalformedMenu {
		sheet["content"] = map[string]any{
			"listViewModel": map[string]any{
				"listItems": map[string]string{"unexpected": "object instead of array"},
			},
		}
	}
	return map[string]any{"buttonViewModel": map[string]any{
		"iconName": "MORE_VERT",
		"onTap": map[string]any{
			"innertubeCommand": map[string]any{"showSheetCommand": map[string]any{
				"panelLoadingStrategy": map[string]any{
					"inlineContent": map[string]any{"sheetViewModel": sheet},
				},
			}},
		},
	}}
}

// videoCount is how many videos the playlist's sidebar says it holds.
func (fixture PlaylistFixture) videoCount() int {
	count := fixture.HiddenVideos
	for _, page := range fixture.Pages {
		count += len(page)
	}
	return count
}

//nolint:goconst,mnd // Independent provider response contracts keep their wire keys and fixture values literal.
func playlistSidebar(fixture PlaylistFixture, title string) map[string]any {
	thumbnails := []any{}
	if fixture.ArtworkURL != "" {
		thumbnails = append(thumbnails, map[string]any{
			"url":    fixture.ArtworkURL,
			"width":  1400,
			"height": 1400,
		})
	}
	items := []any{
		map[string]any{"playlistSidebarPrimaryInfoRenderer": map[string]any{
			// Like YouTube's, the count takes in videos it hides.
			"stats": []any{map[string]any{"runs": []any{
				map[string]string{"text": strconv.Itoa(fixture.videoCount())},
				map[string]string{"text": " videos"},
			}}},
			"title": map[string]string{"simpleText": title},
			"thumbnailRenderer": map[string]any{
				"playlistCustomThumbnailRenderer": map[string]any{
					"thumbnail": map[string]any{"thumbnails": thumbnails},
				},
			},
		}},
	}
	if fixture.Owner != nil {
		items = append(items, map[string]any{"playlistSidebarSecondaryInfoRenderer": map[string]any{
			"videoOwner": map[string]any{"videoOwnerRenderer": map[string]any{
				"title":     fixture.Owner.byline(),
				"thumbnail": fixture.Owner.thumbnail(),
			}},
		}})
	}
	return map[string]any{"playlistSidebarRenderer": map[string]any{"items": items}}
}

func playlistSectionContents(fixture PlaylistFixture, entries []map[string]any) map[string]any {
	// Structural fixture based on the 2026-10-22 capture: members belong
	// to ItemSection, with a sibling continuation outside that listing.
	section := map[string]any{"contents": entries}
	if fixture.Sort != "" {
		section["header"] = playlistSortMenu(fixture)
	}
	return map[string]any{
		"twoColumnBrowseResultsRenderer": map[string]any{"tabs": []any{
			map[string]any{
				"tabRenderer": map[string]any{
					"selected": true,
					"content": map[string]any{
						"sectionListRenderer": map[string]any{"contents": []any{
							map[string]any{
								"itemSectionRenderer": section,
							},
							playlistContinuationView("sibling:" + fixture.ID),
						}},
					},
				},
			},
		}},
	}
}

func playlistPreferences() []any {
	// Signed-in browse responses can include an unrelated preferences popup.
	// YouTube.js 18.1.0's ToggleFormField references an undefined Text class.
	return []any{map[string]any{"openPopupAction": map[string]any{
		"popupType": "DIALOG",
		"popup": map[string]any{"formPopupRenderer": map[string]any{
			"title": map[string]string{"simpleText": "Preferences"},
			"form": map[string]any{"formRenderer": map[string]any{"fields": []any{
				map[string]any{"toggleFormFieldRenderer": map[string]any{
					"label": map[string]string{
						"simpleText": "Synthetic preference",
					},
					"toggled": false,
				}},
			}}},
			"buttons": []any{},
		}},
	}}}
}
