package podcasthostmock

import (
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
)

// feed is a show's RSS: titled `title`, its page `link`, with as many
// `episodes`, which have `video` too if asked.
func feed(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	title := query.Get("title")
	if title == "" {
		http.Error(writer, "a feed needs a title", http.StatusBadRequest)
		return
	}
	episodes := 1
	if asked := query.Get("episodes"); asked != "" {
		count, err := strconv.Atoi(asked)
		if err != nil || count < 1 {
			http.Error(writer, "episodes is a count", http.StatusBadRequest)
			return
		}
		episodes = count
	}
	rss(writer, local(request), title, query.Get("link"), query.Has("video"), episodes)
}

// listenjarFeed is a feed Listenjar hosts, `<feed id>.xml`: a show titled
// "Listenjar feed <feed id>".
func listenjarFeed(writer http.ResponseWriter, request *http.Request) {
	feedID, xml := strings.CutSuffix(request.PathValue("file"), ".xml")
	if !xml || feedID == "" {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	rss(writer, local(request), "Listenjar feed "+feedID, "", false, 1)
}

func rss(writer http.ResponseWriter, host, title, link string, video bool, episodes int) {
	var items strings.Builder
	for number := 1; number <= episodes; number++ {
		name := EpisodeTitle
		if number > 1 {
			name = fmt.Sprintf("%s, again %d", EpisodeTitle, number)
		}
		fmt.Fprintf(&items, `
<item><title>%s</title><guid>%d</guid><pubDate>Sat, 28 Nov 2026 12:00:00 GMT</pubDate>
<enclosure url="http://%s%s" type="audio/mpeg" length="1"/>`, name, number, host, audioPath)
		if video {
			for _, height := range []int{360, 1080} {
				fmt.Fprintf(&items, `
<podcast:alternateEnclosure type="video/mp4" length="1" height="%d">
<podcast:source uri="http://%s%s%d.mp4"/></podcast:alternateEnclosure>`, height, host, videoPrefix, height)
			}
		}
		items.WriteString("</item>")
	}
	page := ""
	if link != "" {
		page = "<link>" + html.EscapeString(link) + "</link>"
	}
	writer.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	_, _ = fmt.Fprintf(writer, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:podcast="https://podcastindex.org/namespace/1.0"><channel>
<title>%s</title><description>Silence.</description>
%s%s
</channel></rss>`, html.EscapeString(title), page, items.String())
}
