# youtube-web-mock

A non-forwarding HTTPS `CONNECT` proxy that answers YouTube web, InnerTube, and
`googlevideo.com` media traffic from local state. Clients trust the CA it
writes to `CAFile`; every other host is refused.

## Media corpus

All media is synthetic FFmpeg `lavfi` output, generated rather than committed:

```sh
moon run youtube-web-mock:generate-fixtures
```

The task writes `fixtures/` (Git-ignored): single-file source videos at its top
level and YouTube stream topologies (native HLS, DASH byte ranges, progressive
fallbacks, Opus audio, `manifest.json`) under `fixtures/youtube`. Each source
keeps the geometry, cadence, codec profile, and keyframe layout that consumers
assert; the pixels and tones are arbitrary. Moon caches the output, shared
across Git worktrees, so it re-encodes only when the generator changes. `test`
depends on it.

At startup the mock checks every manifest entry's SHA-256 and probes it with
`ffprobe`, so a stale or partial corpus fails fast. A process does this once per
corpus directory: later mocks over the same directory reuse that check.

## Running

In-process from Go:

```go
mock, err := youtubewebmock.Start(ctx, youtubewebmock.Config{
	Address:          "127.0.0.1:0",
	CAFile:           caPath,
	FixtureDirectory: "path/to/youtube-web-mock/fixtures/youtube",
})
```

Or as a container. The image carries only the binary and `ffprobe`; mount the
generated corpus read-only and a writable directory for the CA:

```sh
docker build -t youtube-web-mock .
docker run --rm -p 3128:3128 \
  -v "$PWD/fixtures:/fixtures:ro" -v "$PWD/.cache/ca:/ca" youtube-web-mock
curl --proxy http://127.0.0.1:3128 --cacert .cache/ca/youtube-web-mock-ca.pem \
  'https://r1.googlevideo.com/videoplayback?fixture=demo--native-hls%2Fmaster.m3u8'
```

| Variable                             | Image default                      |
| ------------------------------------ | ---------------------------------- |
| `YOUTUBE_WEB_MOCK_ADDRESS`           | `0.0.0.0:3128`                     |
| `YOUTUBE_WEB_MOCK_CA_FILE`           | `/ca/youtube-web-mock-ca.pem`      |
| `YOUTUBE_WEB_MOCK_FIXTURE_DIRECTORY` | `/fixtures/youtube`                |

Test controls (`/__mock__/playlist`, `channel`, `search`, `gate`,
`range-failure`, `media-window`, `requests`) are plain HTTP on the same port.

A playlist's `sort` (`Latest`, `Oldest`, `Popular` or `Creator provided`) names
the order its `pages` are in and gives it the sort menu YouTube puts over a
podcast's playlist. Asked for Latest or Oldest with that menu's `params`, alone
or after those that list unavailable videos, it lists by `published_at`.

A playlist video's `captions` become caption tracks in every player client's
response, at signed `/api/timedtext` addresses that name `fmt=srv3`. The mock
serves only `fmt=json3`, the way YouTube writes it: a captioner's track as one
segment per line, a speech recognition (`"kind": "asr"`) track with each word
timed, each line kept up while the next is said, and the break appended as an
event of its own.

A playlist video's `chapters` (the creator's, from its description) and
`auto_chapters` (YouTube's own) become the markers of its watch page's player
bar: `/youtubei/v1/next` for its `videoId` answers with a
`multiMarkersPlayerBarRenderer` whose `DESCRIPTION_CHAPTERS` and
`AUTO_CHAPTERS` markers list them, and no player bar when it has neither.
