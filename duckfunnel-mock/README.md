# duckfunnel-mock

[duckfunnel](https://github.com/meoyawn/duckfunnel)'s ingest, `POST /v1/in`, `/v1/here` and
`/v1/forget` (plus legacy `/v1/events` and `/v1/online`): it keeps what each client sends, by the client ID in its Basic credentials (any secret
does), without checking what a client may send. A page on any origin may send, as duckfunnel lets an
app in a browser.

## Test controls

| Endpoint                   | What it does                                                          |
| -------------------------- | --------------------------------------------------------------------- |
| `GET /test/told/{client}`  | `{events, online, forgotten}`: what the client sent, oldest first.    |
| `GET /test/unknown`        | What was asked that the mock doesn't have.                            |
| `GET /healthz`             | 204 once it serves.                                                   |

## Running

```sh
DUCKFUNNEL_MOCK_ADDRESS=127.0.0.1:8797 go run ./cmd/duckfunnel-mock
```
