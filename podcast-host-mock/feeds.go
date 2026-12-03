package podcasthostmock

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// firstPublished is when every show's first episodes came out; each episode
// published since came a day after the one before.
var firstPublished = time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)

// feed is a show's RSS: titled `title`, its page `link`, with as many
// `episodes` and those published since, which have `video` too if asked.
func (server *Server) feed(writer http.ResponseWriter, request *http.Request) {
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
	server.mu.Lock()
	since := server.published[title]
	server.mu.Unlock()
	rss(writer, request, title, query.Get("link"), query.Has("video"), episodes, since)
}

// publish puts out the next episode of the show titled `title`, after the
// ones its feed has: "Ten minutes of nothing, again <its number>".
func (server *Server) publish(writer http.ResponseWriter, request *http.Request) {
	title := request.URL.Query().Get("title")
	if title == "" {
		http.Error(writer, "an episode needs its show's title", http.StatusBadRequest)
		return
	}
	server.mu.Lock()
	server.published[title]++
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

// listenjarFeed is a feed Listenjar hosts, `<feed id>.xml`: a show titled
// "Listenjar feed <feed id>".
func listenjarFeed(writer http.ResponseWriter, request *http.Request) {
	feedID, xml := strings.CutSuffix(request.PathValue("file"), ".xml")
	if !xml || feedID == "" {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	rss(writer, request, "Listenjar feed "+feedID, "", false, 1, 0)
}

// rss answers as a podcast's host does: with what the feed is (ETag) and when
// it changed (Last-Modified), 304 to a request that names either, and to HEAD
// the length its body would have. Its `episodes` came out together, the
// `since` after them a day apart.
func rss(writer http.ResponseWriter, request *http.Request, title, link string, video bool, episodes, since int) {
	host := local(request)
	changed := firstPublished.AddDate(0, 0, since)
	var items strings.Builder
	for number := 1; number <= episodes+since; number++ {
		name := EpisodeTitle
		if number > 1 {
			name = fmt.Sprintf("%s, again %d", EpisodeTitle, number)
		}
		out := firstPublished.AddDate(0, 0, max(0, number-episodes))
		fmt.Fprintf(&items, `
<item><title>%s</title><guid>%d</guid><pubDate>%s</pubDate>
<enclosure url="http://%s%s" type="audio/mpeg" length="1"/>`,
			name, number, out.Format(http.TimeFormat), host, audioPath)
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
	var body bytes.Buffer
	_, _ = fmt.Fprintf(&body, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:podcast="https://podcastindex.org/namespace/1.0"><channel>
<title>%s</title><description>Silence.</description>
%s%s
</channel></rss>`, html.EscapeString(title), page, items.String())
	sum := fnv.New64a()
	_, _ = sum.Write(body.Bytes())
	writer.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	writer.Header().Set("ETag", fmt.Sprintf(`"%x"`, sum.Sum64()))
	http.ServeContent(writer, request, "", changed, bytes.NewReader(body.Bytes()))
}
