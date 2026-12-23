package youtubewebmock

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"time"
)

const (
	sortLatest  = "Latest"
	sortOldest  = "Oldest"
	sortPopular = "Popular"
	sortCreator = "Creator provided"
)

// showUnavailableParams list the videos YouTube otherwise hides.
const showUnavailableParams = "wgYCCAA="

// playlistSorts are what a playlist's sort menu offers, and the browse params
// that ask for each: none for the creator's own order.
//
//nolint:gochecknoglobals // An immutable table of YouTube's own values.
var playlistSorts = []struct{ title, params string }{
	{sortLatest, "2ggECAIQAQ=="},
	{sortOldest, "2ggECAEQAQ=="},
	{sortPopular, "2ggECAIQAg=="},
	{sortCreator, ""},
}

func validPlaylistSort(sort string) bool {
	if sort == "" {
		return true
	}
	for _, offered := range playlistSorts {
		if offered.title == sort {
			return true
		}
	}
	return false
}

// parsePlaylistParams reads browse params as YouTube does: protobuf fields end
// to end, so one request can ask both for unavailable videos and for an order.
func parsePlaylistParams(params string) (bool, string) {
	fields := decodeParams(params)
	sort := ""
	for _, offered := range playlistSorts {
		if offered.params != "" && bytes.Contains(fields, decodeParams(offered.params)) {
			sort = offered.title
		}
	}
	return bytes.Contains(fields, decodeParams(showUnavailableParams)), sort
}

// decodeParams is nil for params that aren't base64, which ask for nothing
// the mock knows. YouTube's own links have them percent-encoded.
func decodeParams(params string) []byte {
	unescaped, err := url.PathUnescape(params)
	if err != nil {
		return nil
	}
	fields, err := base64.StdEncoding.DecodeString(unescaped)
	if err != nil {
		return nil
	}
	return fields
}

// sorted is the playlist in the order asked for, its pages as long as they
// were; its own order when none is.
func (fixture PlaylistFixture) sorted(sort string) (PlaylistFixture, error) {
	if sort == "" || sort == fixture.Sort {
		return fixture, nil
	}
	if fixture.Sort == "" || sort != sortLatest && sort != sortOldest {
		return fixture, fmt.Errorf("playlist %q can't be sorted by %q", fixture.ID, sort)
	}
	videos := slices.Concat(fixture.Pages...)
	slices.SortStableFunc(videos, func(first, second PlaylistVideo) int {
		if sort == sortLatest {
			return second.publishedTime().Compare(first.publishedTime())
		}
		return first.publishedTime().Compare(second.publishedTime())
	})
	pages := make([][]PlaylistVideo, 0, len(fixture.Pages))
	for _, page := range fixture.Pages {
		pages = append(pages, videos[:len(page)])
		videos = videos[len(page):]
	}
	fixture.Pages, fixture.Sort = pages, sort
	return fixture, nil
}

// publishedTime is the zero time for a video without a PublishedAt.
func (video PlaylistVideo) publishedTime() time.Time {
	published, err := time.Parse(time.RFC3339, video.PublishedAt)
	if err != nil {
		return time.Time{}
	}
	return published
}

// playlistSortMenu is the chip over a podcast's playlist, named for the order
// it's in, and the sheet of orders it opens. Structural fixture based on the
// 2026-12-23 capture.
//
//nolint:goconst // Independent provider response contracts keep their wire keys literal.
func playlistSortMenu(fixture PlaylistFixture) map[string]any {
	items := make([]any, 0, len(playlistSorts))
	for _, offered := range playlistSorts {
		if offered.title == sortCreator && fixture.Sort != sortCreator {
			continue
		}
		browse := map[string]any{"browseId": "VL" + fixture.ID}
		if offered.params != "" {
			browse["params"] = url.QueryEscape(offered.params)
		}
		items = append(items, map[string]any{"listItemViewModel": map[string]any{
			"title":      map[string]string{"content": offered.title},
			"isSelected": offered.title == fixture.Sort,
			"rendererContext": map[string]any{"commandContext": map[string]any{
				"onTap": map[string]any{"innertubeCommand": map[string]any{
					"commandExecutorCommand": map[string]any{
						"commands": []any{map[string]any{"browseEndpoint": browse}},
					},
				}},
			}},
		}})
	}
	return map[string]any{"chipBarViewModel": map[string]any{"chips": []any{
		map[string]any{"chipViewModel": map[string]any{
			"text":        fixture.Sort,
			"displayType": "CHIP_VIEW_MODEL_DISPLAY_TYPE_DROP_DOWN",
			"tapCommand": map[string]any{"innertubeCommand": map[string]any{
				"showSheetCommand": map[string]any{"panelLoadingStrategy": map[string]any{
					"inlineContent": map[string]any{"sheetViewModel": map[string]any{
						"content": map[string]any{"listViewModel": map[string]any{"listItems": items}},
					}},
				}},
			}},
		}},
	}}}
}
