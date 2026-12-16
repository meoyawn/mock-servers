package appleidmock

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"math/big"
	"net/http"
	"strings"
	"time"
)

func signRS256(key *rsa.PrivateKey, input string) ([]byte, error) {
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return nil, fmt.Errorf("sign RS256: %w", err)
	}
	return signature, nil
}

const jwtSegments = 3

type clientSecretClaims struct {
	Iss string `json:"iss"`
	Sub string `json:"sub"`
	Aud string `json:"aud"`
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
}

// checkClientSecret checks a client secret as Apple does: an ES256 JWT from
// the team's key (kid), issued by the team for clientID, for Apple, and
// live for at most six months.
func (server *Server) checkClientSecret(secret string, clientID string) error {
	parts := strings.Split(secret, ".")
	if len(parts) != jwtSegments {
		return fmt.Errorf("client secret for %q: not a JWT", clientID)
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var claims clientSecretClaims
	if err := decodeSegment(parts[0], &header); err != nil {
		return fmt.Errorf("client secret header: %w", err)
	}
	if err := decodeSegment(parts[1], &claims); err != nil {
		return fmt.Errorf("client secret claims: %w", err)
	}
	if header.Alg != "ES256" || header.Kid != server.config.KeyID {
		return fmt.Errorf("client secret: alg %q, kid %q", header.Alg, header.Kid)
	}
	now := time.Now()
	issued, expires := time.Unix(claims.Iat, 0), time.Unix(claims.Exp, 0)
	switch {
	case claims.Iss != server.config.TeamID, claims.Sub != clientID, claims.Aud != Issuer:
		return fmt.Errorf("client secret: iss %q, sub %q, aud %q", claims.Iss, claims.Sub, claims.Aud)
	case issued.After(now.Add(clockSkew)), !expires.After(now), expires.Sub(issued) > clientSecretMaxLife:
		return fmt.Errorf("client secret: iat %d, exp %d", claims.Iat, claims.Exp)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 2*p256CoordinateBytes {
		return fmt.Errorf("client secret: a %d-byte signature is not raw r||s", len(signature))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(big.Int).SetBytes(signature[:p256CoordinateBytes])
	s := new(big.Int).SetBytes(signature[p256CoordinateBytes:])
	if !ecdsa.Verify(server.config.ClientKey, digest[:], r, s) {
		return fmt.Errorf("client secret for %q: the signature does not check out", clientID)
	}
	return nil
}

func decodeSegment(segment string, into any) error {
	decoded, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return fmt.Errorf("base64url: %w", err)
	}
	if err := json.Unmarshal(decoded, into); err != nil {
		return fmt.Errorf("JSON: %w", err)
	}
	return nil
}

var formPost = template.Must(template.New("form_post").Parse(`<!doctype html>
<html><head><title>Sign in with Apple (mock)</title></head>
<body onload="document.forms[0].submit()">
<form method="post" action="{{.Action}}">
{{range .Fields}}<input type="hidden" name="{{index . 0}}" value="{{index . 1}}">
{{end}}<noscript><button type="submit">Continue</button></noscript>
</form></body></html>
`))

// writeFormPost answers with a page that posts fields to action, as Apple's
// page does once the person chooses.
func writeFormPost(writer http.ResponseWriter, action string, fields [][2]string) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	err := formPost.Execute(writer, struct {
		Action template.URL
		Fields [][2]string
	}{
		// The caller's redirect URI, on this local test boundary.
		//nolint:gosec // G203: isolated test servers post to their own callbacks.
		Action: template.URL(action),
		Fields: fields,
	})
	if err != nil {
		http.Error(writer, fmt.Sprintf("render form_post: %v", err), http.StatusInternalServerError)
	}
}
