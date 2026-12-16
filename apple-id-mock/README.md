# apple-id-mock

Sign in with Apple (`appleid.apple.com`) for tests: the web authorization page,
the identity tokens' public keys, the authorization code exchange, and token
revocation. Each instance signs identity tokens with an RSA key of its own,
made at startup, and never contacts Apple.

```sh
APPLE_ID_MOCK_ADDR=127.0.0.1:8089 go run ./cmd/apple-id-mock
```

| Variable                   | Default            | Meaning                                         |
| -------------------------- | ------------------ | ----------------------------------------------- |
| `APPLE_ID_MOCK_ADDR`       | `127.0.0.1:8081`   | Where it listens                                |
| `APPLE_ID_MOCK_CLIENT_IDS` | any                | Comma-separated App IDs and Services IDs        |
| `APPLE_ID_MOCK_TEAM_ID`    | `MOCKTEAM01`       | The team client secrets must be issued by (iss) |

## Contract

- `GET /auth/keys`: the JWKS that checks identity tokens (RS256).
- `GET /auth/authorize`: the web page. It takes `client_id`, `redirect_uri`,
  `response_type` (`code`, or `code id_token`), `scope` (`name`, `email`),
  `response_mode=form_post`, `state` and `nonce`, and answers a page that
  posts `state`, `code`, `id_token` and, the first time a person signs in to
  that client, `user` (`{"name":{"firstName","lastName"},"email"}`) to the
  redirect URI. Other response modes are refused.
- `POST /auth/token`: `grant_type=authorization_code` only. Each code works
  once, for the client it was made for, with the same `redirect_uri` as its
  authorization (none for a native one). The answer has an `id_token` and a
  `refresh_token`.
- `POST /auth/revoke`: `200` for any token of a client whose secret checks out.

Identity tokens carry `iss`, `aud`, `exp`, `iat`, `sub`, `email`,
`email_verified` (the string `"true"`), `is_private_email` (`"true"`, for a
relay address), `nonce` when the authorization had one, and `nonce_supported`.

`client_secret` is checked as Apple checks it: an ES256 JWT whose header names
the key (`kid`), and whose claims say the team (`iss`), the client (`sub`),
`aud` `https://appleid.apple.com`, `iat`, and an `exp` at most six months
later. A bad secret is `400 {"error":"invalid_client"}`; a used or unknown code
is `400 {"error":"invalid_grant"}`.

## Test client key

`DefaultConfig` trusts one synthetic P-256 key, `kid` `MOCKKEY001`. Sign client
secrets with its private half, which is public on purpose and works nowhere
else:

```json
{
  "kty": "EC",
  "crv": "P-256",
  "x": "w0qlXrDqjMr6g-awTMcoI2gRM0QrKV0zP0Ex7_Fm21w",
  "y": "nKvdk4RiIl8GJ9iNsk3FEimnQMpKPlmtRYsnLqvltTE",
  "d": "sAf0y9QmaZFNiy_fN_7NFxp04cngMcWimrUj18VX-js"
}
```

## Test controls

- Every authorization is a new person (`person-<random>@example.com`), unless
  it names one by `sub`, who keeps the email and name they first had unless it
  names an email too. The web page takes these as cookies: `apple_id_mock_sub` and `apple_id_mock_email` pick
  the person, `apple_id_mock_private=true` gives a
  `@privaterelay.appleid.com` address, and `apple_id_mock_cancel=true` posts
  `error=user_cancelled_authorize` instead.
- `POST /__mock__/authorize` with
  `{"clientId","nonce","sub"?,"email"?,"privateEmail"?}` stands in for the
  platform's own sheet: it answers `{"user","identityToken","authorizationCode"}`,
  with `email`, `givenName` and `familyName` the first time only.
- `GET /__mock__/state[?sub=]`: `authorizationCount`, `exchangeCount`, and the
  `revocations` (`clientId`, `sub`, `refreshToken`); with `sub`, one person's.
- `POST /__mock__/reset`.

Revoking a person's refresh token makes their next sign-in to that client a
first one again.
