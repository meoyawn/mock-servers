# podcasts-connect-mock

The Podcasts Connect API's HLS video delivery (`api.podcastsconnect.apple.com`)
for tests, in process only: each test makes an account for its own API key with
`Server.Account` and drives Apple's side with Go methods. It never contacts
Apple.

## Contract

Every request carries `Authorization: Bearer <JWT>`: ES256, `kid` the Key ID,
`iss` the Issuer ID, `aud` `podcastsconnect-v1`, live for at most twenty
minutes, as Apple's live API accepts. A missing, foreign, expired or revoked key gets 401
`NOT_AUTHORIZED`. A key reaches only its own account's shows.

- `GET /v1/shows`: every show of the account, with `rssUrl` and
  `alternateAssetVideoEnabled`. Like Apple's live API, it refuses
  `filter[rssUrl]` (400), which Apple's spec lists.
- `GET /v1/shows/{id}`: a show of the account; another account's is 404.
- `GET /v1/shows/{id}/episodes` and `GET /v1/shows/{id}/stagedAlternateAssets`,
  optionally `filter[guid]` with one GUID. Like Apple's, they refuse several
  comma-separated GUIDs (400).
- `POST /v1/stagedAlternateAssets`: one staged asset per GUID per show, and
  none for a GUID Apple already has an episode for (409). The asset is an
  `application/vnd.apple.mpegurl` `VIDEO` at an absolute URL (422 otherwise).
- `GET`, `PATCH` and `DELETE /v1/stagedAlternateAssets/{id}`
- `GET` and `PATCH /v1/episodes/{id}`: a PATCH sets the three
  `alternateAsset*` attributes together, or clears them all with `null`.

Responses are JSON:API documents; errors are `{"errors":[{status, code,
title, detail}]}`. Lists return at most `limit` items (default 50, at most
200) and, when more follow, `meta.paging.nextCursor`, which the next request
passes as `cursor`. Any other operation answers 404.

## Test controls

- `Account.AddShow(rssURL, videoEnabled)`: a show Apple lists.
- `Account.Crawl(showID, guid)`: Apple meets the GUID in the feed for the first
  time; the episode it creates takes the asset staged for that GUID.
- `Account.PageSize(size)`: lists return at most size items a page.
- `Account.HoldStaging()`: holds the next `POST /v1/stagedAlternateAssets`
  until released, and reports when it arrives.
- `Account.Revoke()`, `Account.Requests()`, `Account.Episode(id)`,
  `Account.Staged(showID)`.
