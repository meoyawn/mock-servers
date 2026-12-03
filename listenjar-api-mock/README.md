# listenjar-api-mock

Listenjar's API as the [Listenjar app](https://github.com/meoyawn/listenjar-app) calls it: the
operations of the app's `public.yaml` its UI tests use, answered from memory, and the `/wisp/` tunnel
the app opens in a browser. Every page may call it (CORS for any origin), as the app in a browser
does.

## Contract

- Signing in: `POST /desktop/password`, `POST /desktop/google` (the `code` is the email of the Google
  account to sign in as), `GET /desktop/google/url` (Google's page is straight back to `redirectUri`).
- With a session's bearer token: `GET /me`, `POST /logout`, `POST /me/sync` (each device gets what the
  others told; changes from an account without the Cloud are not modeled), `POST /me/feeds/checked`,
  a feed's episodes, their uploads and completion, `GET /me/security`, `POST /me/password-link`,
  `POST /me/google`, and removing a password, Google account or passkey while another way in stays.
  Without one they answer 401.
- `GET /wisp/`: a Wisp v1 tunnel with no pass, as the backend's in development, that reaches only
  this machine (`localhost`, `127.0.0.1`, `::1`, any port): the other mocks. Every other host is
  blocked, never forwarded.

Anything else answers 501 and is listed at `/test/unknown`.

## Test controls

| Endpoint                     | What it does                                                                 |
| ---------------------------- | ---------------------------------------------------------------------------- |
| `POST /test/accounts`        | Makes an account: `{user, password, feeds, passkeys}` in the API's models. Without a password it signs in with Google alone. 409 when its email is taken. |
| `GET /test/installs/{email}` | The `X-Install`s the account's calls came from, in order.                    |
| `PUT /test/uploads/{id}`     | Where an episode's audio goes (the presigned upload's URL), once.            |
| `GET /test/uploads/{id}`     | The audio uploaded for an episode.                                           |
| `GET /test/unknown`          | What was asked that the mock doesn't have.                                   |
| `GET /healthz`               | 204 once it serves.                                                          |

## Running

```sh
LISTENJAR_API_MOCK_ADDRESS=127.0.0.1:8796 go run ./cmd/listenjar-api-mock
```
