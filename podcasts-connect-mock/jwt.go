package podcastsconnectmock

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	jwtSegments         = 3
	p256CoordinateBytes = 32
)

type tokenHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	Typ string `json:"typ"`
}

type tokenClaims struct {
	Iss string `json:"iss"`
	Aud string `json:"aud"`
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
}

// checkToken finds the account whose live key signed token: an ES256 JWT
// whose kid is the Key ID, issued by the account's Issuer ID for Audience,
// and live for at most twenty minutes.
func (server *Server) checkToken(token string, found bool, now time.Time) (*Account, error) {
	if !found {
		return nil, errors.New("the request has no bearer token")
	}
	parts := strings.Split(token, ".")
	if len(parts) != jwtSegments {
		return nil, errors.New("the bearer token is not a JWT")
	}
	var header tokenHeader
	var claims tokenClaims
	if err := decodeSegment(parts[0], &header); err != nil {
		return nil, fmt.Errorf("the JWT header: %w", err)
	}
	if err := decodeSegment(parts[1], &claims); err != nil {
		return nil, fmt.Errorf("the JWT claims: %w", err)
	}
	account, err := server.tokenAccount(header, claims, now)
	if err != nil {
		return nil, err
	}
	return account, checkSignature(account.publicKey, parts)
}

func (server *Server) tokenAccount(header tokenHeader, claims tokenClaims, now time.Time) (*Account, error) {
	account, ok := server.accounts[header.Kid]
	switch {
	case header.Alg != "ES256" || header.Typ != "JWT":
		return nil, fmt.Errorf("the JWT is %q of type %q, not an ES256 JWT", header.Alg, header.Typ)
	case !ok:
		return nil, fmt.Errorf("no API key has the ID %q", header.Kid)
	case account.revoked:
		return nil, errors.New("this API key was revoked")
	case claims.Iss != account.issuerID || claims.Aud != Audience:
		return nil, fmt.Errorf("the JWT's iss %q or aud %q is wrong", claims.Iss, claims.Aud)
	}
	issued, expires := time.Unix(claims.Iat, 0), time.Unix(claims.Exp, 0)
	if issued.After(now.Add(clockSkew)) || !expires.After(now) || expires.Sub(issued) > tokenMaxLife {
		return nil, fmt.Errorf("the JWT is not live: iat %d, exp %d", claims.Iat, claims.Exp)
	}
	return account, nil
}

func checkSignature(publicKey *ecdsa.PublicKey, parts []string) error {
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 2*p256CoordinateBytes {
		return fmt.Errorf("a %d-byte signature is not a raw P-256 r||s", len(signature))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(big.Int).SetBytes(signature[:p256CoordinateBytes])
	s := new(big.Int).SetBytes(signature[p256CoordinateBytes:])
	if !ecdsa.Verify(publicKey, digest[:], r, s) {
		return errors.New("the JWT signature does not check out")
	}
	return nil
}

func decodeSegment(segment string, value any) error {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return fmt.Errorf("decode base64url: %w", err)
	}
	if err := json.Unmarshal(raw, value); err != nil {
		return fmt.Errorf("decode JSON: %w", err)
	}
	return nil
}
