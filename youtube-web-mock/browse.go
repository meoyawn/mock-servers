package youtubewebmock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	browsePath       = "/youtubei/v1/browse"
	secondsPerMinute = 60
	// channelTabSeparator keeps a tab's params apart from its channel's ID.
	channelTabSeparator = "/"
)

// ChannelPlaylist is a playlist or podcast that a channel's page lists.
type ChannelPlaylist struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Podcast is a playlist its channel calls a podcast.
	Podcast bool `json:"podcast,omitempty"`
	// Release is an album, which the channel's releases list.
	Release bool `json:"release,omitempty"`
	// Count is the badge over the thumbnail, such as "24 videos".
	Count string `json:"count,omitempty"`
}

// ChannelShort is a Short that a channel's page lists, as does the playlist
// YouTube keeps of them.
type ChannelShort struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Owner is the channel a video or a playlist is of.
type Owner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Avatar is the address of its square picture, less the size YouTube ends it with.
	Avatar string `json:"avatar,omitempty"`
}

// videoDetails is what a video's player says over its fixture's own.
type videoDetails struct {
	owner       *Owner
	live        bool
	upcoming    bool
	description string
}

func (details videoDetails) apply(target map[string]any) {
	if details.owner != nil {
		target["channelId"] = details.owner.ID
		target["author"] = details.owner.Name
	}
	if details.description != "" {
		target["shortDescription"] = details.description
	}
	if details.live {
		target["isLive"] = true
		target["isLiveContent"] = true
	}
	if details.upcoming {
		target["isUpcoming"] = true
		target["isLiveContent"] = true
	}
}

// byline is a channel's name, linked to its page.
//
//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func (owner Owner) byline() map[string]any {
	return map[string]any{"runs": []map[string]any{{
		"text": owner.Name,
		"navigationEndpoint": map[string]any{
			"commandMetadata": map[string]any{"webCommandMetadata": map[string]string{
				"url": "/channel/" + owner.ID, "apiUrl": browsePath,
			}},
			"browseEndpoint": map[string]string{"browseId": owner.ID},
		},
	}}}
}

// thumbnail is a channel's picture in the sizes a playlist's sidebar lists.
//
//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func (owner Owner) thumbnail() map[string]any {
	thumbnails := []any{}
	if owner.Avatar != "" {
		for _, size := range []int{48, 88, 176} {
			thumbnails = append(thumbnails, map[string]any{
				"url":   fmt.Sprintf("%s=s%d-c-k-c0x00ffffff-no-rj", owner.Avatar, size),
				"width": size, "height": size,
			})
		}
	}
	return map[string]any{"thumbnails": thumbnails}
}

// serveBrowse tells a channel's page from a playlist's.
func (server *Server) serveBrowse(writer io.Writer, request *http.Request) {
	body, err := io.ReadAll(io.LimitReader(request.Body, controlBodyLimit))
	if err != nil {
		writeProxyResponse(writer, http.StatusBadRequest, "invalid browse request")
		return
	}
	request.Body = io.NopCloser(bytes.NewReader(body))
	var browse struct {
		BrowseID string `json:"browseId"`
		Params   string `json:"params"`
	}
	if err := json.Unmarshal(body, &browse); err != nil || !strings.HasPrefix(browse.BrowseID, "UC") {
		server.servePlaylist(writer, request)
		return
	}
	server.recordFor(browse.BrowseID, request)
	_, tab, _ := strings.Cut(browse.Params, channelTabSeparator)
	if tab == "" {
		server.waitForGate(browse.BrowseID)
	} else {
		server.waitForGate(browse.BrowseID + ":" + tab)
	}
	server.mu.Lock()
	fixture, found := server.channelPages[browse.BrowseID]
	server.mu.Unlock()
	if !found {
		writeProxyResponse(writer, http.StatusNotFound, "channel not found")
		return
	}
	writeJSON(writer, channelResponse(fixture, tab))
}

// serveWatchNext says whose playlist the watch page plays, an album's artist
// too.
//
//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func (server *Server) serveWatchNext(writer io.Writer, request *http.Request) {
	var body struct {
		PlaylistID string `json:"playlistId"`
		VideoID    string `json:"videoId"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, controlBodyLimit)).Decode(&body); err != nil {
		writeProxyResponse(writer, http.StatusBadRequest, "invalid watch request")
		return
	}
	if body.PlaylistID == "" && body.VideoID != "" {
		server.serveVideoWatchNext(writer, request, body.VideoID)
		return
	}
	server.mu.Lock()
	fixture, found := server.playlists[body.PlaylistID]
	server.mu.Unlock()
	if !found {
		writeProxyResponse(writer, http.StatusNotFound, "playlist not found")
		return
	}
	playlist := map[string]any{"playlistId": fixture.ID, "title": fixture.Title}
	owner := fixture.Artist
	if owner == nil {
		owner = fixture.Owner
	}
	if owner != nil {
		playlist["shortBylineText"] = owner.byline()
		playlist["longBylineText"] = owner.byline()
	}
	writeJSON(writer, map[string]any{"contents": map[string]any{
		"twoColumnWatchNextResults": map[string]any{"playlist": map[string]any{"playlist": playlist}},
	}})
}

// serveResolveURL says which channel a handle is.
func (server *Server) serveResolveURL(writer io.Writer, request *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, controlBodyLimit)).Decode(&body); err != nil {
		writeProxyResponse(writer, http.StatusBadRequest, "invalid URL")
		return
	}
	_, handle, _ := strings.Cut(body.URL, "/@")
	server.recordFor(handle, request)
	server.waitForGate(handle)
	server.mu.Lock()
	fixture, found := server.channels[handle]
	server.mu.Unlock()
	if !found {
		writeProxyResponse(writer, http.StatusNotFound, "channel not found")
		return
	}
	writeJSON(writer, map[string]any{"endpoint": map[string]any{
		"commandMetadata": map[string]any{"webCommandMetadata": map[string]string{
			"url": "/@" + handle, "apiUrl": browsePath,
		}},
		"browseEndpoint": map[string]string{"browseId": fixture.ID},
	}})
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func channelResponse(fixture ChannelFixture, selected string) map[string]any {
	tabs := make([]map[string]any, 0, len(fixture.Tabs))
	for _, tab := range fixture.Tabs {
		renderer := map[string]any{
			"title":    tab,
			"selected": tab == selected,
			"endpoint": map[string]any{
				"commandMetadata": map[string]any{"webCommandMetadata": map[string]string{
					"url": fmt.Sprintf("/channel/%s/%s", fixture.ID, tab), "apiUrl": browsePath,
				}},
				"browseEndpoint": map[string]string{
					"browseId": fixture.ID, "params": "tab" + channelTabSeparator + tab,
				},
			},
		}
		switch {
		case tab != selected:
		case tab == "shorts":
			renderer["content"] = shortsGrid(fixture)
		default:
			renderer["content"] = map[string]any{"sectionListRenderer": map[string]any{"contents": []map[string]any{
				{"itemSectionRenderer": map[string]any{"contents": []map[string]any{
					{"gridRenderer": map[string]any{"items": channelPlaylists(fixture, selected)}},
				}}},
			}}}
		}
		tabs = append(tabs, map[string]any{"tabRenderer": renderer})
	}
	return map[string]any{
		"metadata": map[string]any{"channelMetadataRenderer": map[string]any{
			"title": fixture.Name, "externalId": fixture.ID, "description": fixture.Description,
			"avatar": map[string]any{"thumbnails": []any{}},
		}},
		"contents": map[string]any{"twoColumnBrowseResultsRenderer": map[string]any{"tabs": tabs}},
	}
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func channelPlaylists(fixture ChannelFixture, tab string) []map[string]any {
	items := make([]map[string]any, 0, len(fixture.Playlists))
	for _, playlist := range fixture.Playlists {
		kind := "LOCKUP_CONTENT_TYPE_PLAYLIST"
		switch {
		case tab == "podcasts" && !playlist.Podcast, playlist.Release != (tab == "releases"):
			continue
		case playlist.Podcast:
			kind = "LOCKUP_CONTENT_TYPE_PODCAST"
		}
		items = append(items, map[string]any{"lockupViewModel": map[string]any{
			"contentId":   playlist.ID,
			"contentType": kind,
			"contentImage": map[string]any{"collectionThumbnailViewModel": map[string]any{
				"primaryThumbnail": map[string]any{"thumbnailViewModel": map[string]any{
					"image": map[string]any{"sources": []any{}},
					"overlays": []any{map[string]any{"thumbnailOverlayBadgeViewModel": map[string]any{
						"thumbnailBadges": []any{map[string]any{"thumbnailBadgeViewModel": map[string]any{
							"text": playlist.Count, "badgeStyle": "THUMBNAIL_BADGE_STYLE_DEFAULT",
						}}},
					}}},
				}},
			}},
			"metadata": map[string]any{"lockupMetadataViewModel": map[string]any{
				"title": map[string]string{"content": playlist.Title},
			}},
		}})
	}
	return items
}

//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func shortsGrid(fixture ChannelFixture) map[string]any {
	items := make([]map[string]any, 0, len(fixture.Shorts))
	for _, short := range fixture.Shorts {
		items = append(items, map[string]any{"richItemRenderer": map[string]any{
			"content": map[string]any{"shortsLockupViewModel": map[string]any{
				"entityId": "shorts-shelf-item-" + short.ID,
				"onTap": map[string]any{"innertubeCommand": map[string]any{
					"reelWatchEndpoint": map[string]string{"videoId": short.ID},
				}},
				"overlayMetadata": map[string]any{"primaryText": map[string]string{"content": short.Title}},
			}},
		}})
	}
	return map[string]any{"richGridRenderer": map[string]any{"contents": items}}
}

// shortsPlaylist is the playlist YouTube keeps of a channel's Shorts, whose
// page shows a grid of them.
//
//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func (server *Server) shortsPlaylist(id string) (map[string]any, bool) {
	rest, found := strings.CutPrefix(id, "UUSH")
	if !found {
		return nil, false
	}
	server.mu.Lock()
	fixture, found := server.channelPages["UC"+rest]
	server.mu.Unlock()
	if !found {
		return nil, false
	}
	return map[string]any{
		"metadata": map[string]any{"playlistMetadataRenderer": map[string]string{"title": "Shorts"}},
		"contents": map[string]any{"twoColumnBrowseResultsRenderer": map[string]any{"tabs": []map[string]any{
			{"tabRenderer": map[string]any{"selected": true, "content": shortsGrid(fixture)}},
		}}},
	}, true
}

// configureDetails records what a video's player says over its fixture's own,
// its captions, and its live lifecycle. The caller holds server.mu.
func (server *Server) configureDetails(video PlaylistVideo) {
	server.videoDetails[video.ID] = videoDetails{
		owner: video.Owner, live: video.Live, upcoming: video.Upcoming, description: video.playerDescription(),
	}
	server.configureCaptions(video)
	server.configureChapters(video)
	server.configureLiveState(video)
}

// playerDescription is the video's description as its player gives it: the
// creator's chapters are its timestamped lines.
func (video PlaylistVideo) playerDescription() string {
	lines := []string{}
	if video.Description != "" {
		lines = append(lines, video.Description)
	}
	for _, chapter := range video.Chapters {
		seconds := chapter.StartMs / int64(time.Second/time.Millisecond)
		lines = append(lines, fmt.Sprintf("%d:%02d %s", seconds/secondsPerMinute, seconds%secondsPerMinute, chapter.Title))
	}
	return strings.Join(lines, "\n")
}

// describe adds a video's channel, how long ago it came out, and that it's
// live, to its entry in a playlist.
//
//nolint:goconst // Independent provider response contracts keep their wire keys and fixture values literal.
func (video PlaylistVideo) describe(renderer map[string]any) {
	if video.Owner != nil {
		renderer["shortBylineText"] = video.Owner.byline()
	}
	if age, ok := video.age(false); ok {
		renderer["videoInfo"] = map[string]any{"runs": []map[string]string{
			{"text": "2 views"}, {"text": " • "}, {"text": age},
		}}
	}
	if !video.Live && !video.Upcoming {
		return
	}
	style := "LIVE"
	if video.Upcoming {
		style = "UPCOMING"
	}
	delete(renderer, "lengthSeconds")
	delete(renderer, "lengthText")
	renderer["thumbnailOverlays"] = []any{map[string]any{
		"thumbnailOverlayTimeStatusRenderer": map[string]any{
			"text": map[string]string{"simpleText": style}, "style": style,
		},
	}}
}
