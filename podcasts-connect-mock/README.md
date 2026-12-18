# podcasts-connect-mock

The Podcasts Connect API's HLS video delivery (`api.podcastsconnect.apple.com`)
for tests, in process only: each test makes an account for its own API key with
`Server.Account` and drives Apple's side with Go methods. It never contacts
Apple.

## Contract

Every request carries `Authorization: Bearer <JWT>`: ES256, `kid` the Key ID,
`iss` the Issuer ID, `aud` `podcastsconnect-v1` (unconfirmed by Apple), live
for at most twenty minutes. A missing, foreign, expired or revoked key gets 401
`NOT_AUTHORIZED`. A key reaches only its own account's shows.

- `GET /v1/shows?filter[rssUrl]=…`: the account's shows at those feed URLs,
  with `rssUrl` and `alternateAssetVideoEnabled`.
- `GET /v1/shows/{id}`
- `GET /v1/shows/{id}/episodes?filter[guid]=…` and
  `GET /v1/shows/{id}/stagedAlternateAssets?filter[guid]=…`
- `POST /v1/stagedAlternateAssets`: one staged asset per GUID per show, and
  none for a GUID Apple already has an episode for (409). The asset is an
  `application/vnd.apple.mpegurl` `VIDEO` at an absolute URL (422 otherwise).
- `GET`, `PATCH` and `DELETE /v1/stagedAlternateAssets/{id}`
- `GET` and `PATCH /v1/episodes/{id}`: a PATCH sets the three
  `alternateAsset*` attributes together, or clears them all with `null`.

Responses are JSON:API documents; errors are `{"errors":[{status, code,
title, detail}]}`. Any other operation answers 404.

## Test controls

- `Account.AddShow(rssURL, videoEnabled)`: a show Apple lists.
- `Account.Crawl(showID, guid)`: Apple meets the GUID in the feed for the first
  time; the episode it creates takes the asset staged for that GUID.
- `Account.HoldStaging()`: holds the next `POST /v1/stagedAlternateAssets`
  until released, and reports when it arrives.
- `Account.Revoke()`, `Account.Requests()`, `Account.Episode(id)`,
  `Account.Staged(showID)`.
