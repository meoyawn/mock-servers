# duckfunnel-mock

[duckfunnel](https://github.com/meoyawn/duckfunnel)'s ingest, `POST /v1/in`, `/v1/here` and
`/v1/forget` (plus legacy `/v1/events` and `/v1/online`): it keeps what each client sends, by the client ID in its Basic credentials (any secret
does), without checking what a client may send. As duckfunnel does an app's, it drops an event stamped
more than 5 minutes past the client's clock or more than 30 days before it, and counts it in `dropped`;
every answer's `Date` is the client's clock. A page on any origin may send, as duckfunnel lets an
app in a browser.

## Test controls

| Endpoint                   | What it does                                                          |
| -------------------------- | --------------------------------------------------------------------- |
| `GET /test/told/{client}`  | `{events, online, forgotten}`: what the client sent, oldest first.    |
| `PUT /test/clock/{client}` | `{"now": "<RFC 3339>"}`: the client's clock reads this, and runs on.  |
| `PUT /test/refuse/{client}`| `{"names": [...]}`: a request with any of these events answers 400.   |
| `GET /test/unknown`        | What was asked that the mock doesn't have.                            |
| `GET /healthz`             | 204 once it serves.                                                   |

## Running

```sh
DUCKFUNNEL_MOCK_ADDRESS=127.0.0.1:8797 go run ./cmd/duckfunnel-mock
```
