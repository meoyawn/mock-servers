# podcast-host-mock

A podcast's host, and Apple's podcast directory that finds its shows.

- `GET /feed.xml?title=…`: a show's RSS, of one episode, "Ten minutes of nothing" (guid `1`), unless
  `episodes=` asks for more; `link=` is its page, and `video` gives each episode a 360p and a 1080p
  video too. Nobody fetches the audio or video: `/silence.mp3` and `/silence-*` answer 404.
- `GET /listenjar/{feed id}.xml`: a feed Listenjar hosts, titled "Listenjar feed {feed id}".
- `GET /search`: Apple's search, which finds a show by `term=about <title>` and, with
  `entity=podcastEpisode`, its episode; `once about <title>` finds an episode its feed no longer
  has. Its feed is `/feed.xml?title=<title>` on this host as `localhost`, encoded as the URL's own.
- Apple's chart, any path with `/rss/toppodcasts/`: empty.

Any page may read it. Anything else answers 501 and is listed at `GET /test/unknown`; `GET /healthz`
answers 204 once it serves.

## Running

```sh
PODCAST_HOST_MOCK_ADDRESS=127.0.0.1:8798 go run ./cmd/podcast-host-mock
```
