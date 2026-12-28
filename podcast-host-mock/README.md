# podcast-host-mock

A podcast's host, and Apple's podcast directory that finds its shows.

- `GET /feed.xml?title=…`: a show's RSS, of one episode, "Ten minutes of nothing" (guid `1`), unless
  `episodes=` asks for more; `link=` is its page, and `video` gives each episode a 360p and a 1080p
  video too, and `transcript` a WebVTT `podcast:transcript`, `/transcript.vtt`: four lines over the
  ten minutes, at 0:00, 0:05, 5:00 and 9:50. Nobody fetches the audio or video: `/silence.mp3` and
  `/silence-*` answer 404.
- `GET /listenjar/{feed id}.xml`: a feed Listenjar hosts, titled "Listenjar feed {feed id}".
- Each feed answers as a host's does: with an `ETag` and a `Last-Modified`, 304 to a request that
  names either, and `HEAD` with the length of the body it would send.
- `POST /test/episodes?title=…`: publishes the show's next episode, "Ten minutes of nothing, again
  {its number}", a day after the one before; its feed has it from then on.
- `GET /search`: Apple's search, which finds a show by `term=about <title>` and, with
  `entity=podcastEpisode`, its episode; `once about <title>` finds an episode its feed no longer
  has. Its feed is `/feed.xml?title=<title>` on this host as `localhost`, encoded as the URL's own.
- `GET /lookup`: Apple's lookup by `id`, which knows the shows its search has found, by the
  `collectionId` it gave them; with `entity=podcastEpisode`, their first episode too, whose `trackId`
  is the same.
- Apple's charts, any path with `/rss/toppodcasts/` (the older one) or `/podcasts/top/` (the newer):
  empty.

Any page may read it. Anything else answers 501 and is listed at `GET /test/unknown`; `GET /healthz`
answers 204 once it serves.

## Running

```sh
PODCAST_HOST_MOCK_ADDRESS=127.0.0.1:8798 go run ./cmd/podcast-host-mock
```
