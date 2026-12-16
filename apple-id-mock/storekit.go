package appleidmock

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"time"
)

// The App Store's signed data: StoreKit 2 transactions and renewal info, and
// App Store Server Notifications v2. Apple signs each as a JWS (ES256) whose
// header carries the chain (x5c): a leaf, Apple's WWDR intermediate, and Apple
// Root CA - G3. This instance makes a chain of its own at startup, with the
// extensions Apple's certificates carry, and signs whatever payload a test
// posts with it; the server under test trusts the root that
// GET /__mock__/storekit/root answers.

const (
	storeKitLifetime = 10 * 365 * 24 * time.Hour
	serialBits       = 64
	maxSignBody      = 1 << 20
	// es256Bytes is an ES256 signature's length: r then s.
	es256Bytes = 2 * p256CoordinateBytes
)

// leafOID marks Apple's App Store receipt signing certificates.
func leafOID() asn1.ObjectIdentifier {
	return asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
}

// intermediateOID marks Apple's WWDR intermediate certificates.
func intermediateOID() asn1.ObjectIdentifier {
	return asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
}

// asn1Null is the value Apple's marker extensions hold.
func asn1Null() []byte { return []byte{0x05, 0x00} }

type storeKitChain struct {
	leaf *ecdsa.PrivateKey
	// x5c is the header's chain: base64 (standard, padded) DER, leaf first.
	x5c  []string
	root []byte
}

func newStoreKitChain() (*storeKitChain, error) {
	// Valid from a year back, so news signed earlier checks out too.
	now := time.Now().AddDate(-1, 0, 0)
	rootKey, errRoot := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	middleKey, errMiddle := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafKey, errLeaf := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err := errors.Join(errRoot, errMiddle, errLeaf); err != nil {
		return nil, fmt.Errorf("StoreKit keys: %w", err)
	}
	rootTemplate := certificate("Apple Root CA - G3 (mock)", now, true, nil)
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTemplate, rootTemplate, &rootKey.PublicKey, rootKey)
	if err != nil {
		return nil, fmt.Errorf("StoreKit root: %w", err)
	}
	root, err := x509.ParseCertificate(rootDER)
	if err != nil {
		return nil, fmt.Errorf("StoreKit root: %w", err)
	}
	middleTemplate := certificate("Apple Worldwide Developer Relations Certification Authority (mock)", now, true,
		&pkix.Extension{Id: intermediateOID(), Critical: false, Value: asn1Null()})
	middleDER, err := x509.CreateCertificate(rand.Reader, middleTemplate, root, &middleKey.PublicKey, rootKey)
	if err != nil {
		return nil, fmt.Errorf("StoreKit intermediate: %w", err)
	}
	middle, err := x509.ParseCertificate(middleDER)
	if err != nil {
		return nil, fmt.Errorf("StoreKit intermediate: %w", err)
	}
	leafTemplate := certificate("Prod ECC Mac App Store and iTunes Store Receipt Signing (mock)", now, false,
		&pkix.Extension{Id: leafOID(), Critical: false, Value: asn1Null()})
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, middle, &leafKey.PublicKey, middleKey)
	if err != nil {
		return nil, fmt.Errorf("StoreKit leaf: %w", err)
	}
	return &storeKitChain{
		leaf: leafKey,
		x5c: []string{
			base64.StdEncoding.EncodeToString(leafDER),
			base64.StdEncoding.EncodeToString(middleDER),
			base64.StdEncoding.EncodeToString(rootDER),
		},
		root: rootDER,
	}, nil
}

func certificate(name string, from time.Time, isCA bool, marker *pkix.Extension) *x509.Certificate {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), serialBits))
	if err != nil {
		panic(fmt.Errorf("serial number: %w", err))
	}
	usage := x509.KeyUsageDigitalSignature
	if isCA {
		usage |= x509.KeyUsageCertSign
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: name, Organization: []string{"Apple Inc. (mock)"}, Country: []string{"US"},
		},
		NotBefore:             from,
		NotAfter:              from.Add(storeKitLifetime),
		KeyUsage:              usage,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
	}
	if marker != nil {
		template.ExtraExtensions = []pkix.Extension{*marker}
	}
	return template
}

// sign makes a JWS of payload, as the App Store signs its data.
func (chain *storeKitChain) sign(payload []byte) (string, error) {
	header, err := json.Marshal(struct {
		Alg string   `json:"alg"`
		X5c []string `json:"x5c"`
	}{Alg: "ES256", X5c: chain.x5c})
	if err != nil {
		return "", fmt.Errorf("JWS header: %w", err)
	}
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, chain.leaf, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign a JWS: %w", err)
	}
	signature := make([]byte, es256Bytes)
	r.FillBytes(signature[:p256CoordinateBytes])
	s.FillBytes(signature[p256CoordinateBytes:])
	return input + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// storeKitRoot answers the chain's root certificate as PEM.
func (server *Server) storeKitRoot(writer http.ResponseWriter, _ *http.Request) {
	writer.Header().Set("Content-Type", "application/x-pem-file")
	err := pem.Encode(writer, &pem.Block{Type: "CERTIFICATE", Headers: nil, Bytes: server.storeKit.root})
	if err != nil {
		http.Error(writer, fmt.Sprintf("encode the root: %v", err), http.StatusInternalServerError)
	}
}

// storeKitSign signs the JSON object posted as the App Store would sign it,
// and answers {"jws": "..."}.
func (server *Server) storeKitSign(writer http.ResponseWriter, request *http.Request) {
	body, err := io.ReadAll(io.LimitReader(request.Body, maxSignBody))
	if err != nil {
		http.Error(writer, fmt.Sprintf("read the payload: %v", err), http.StatusBadRequest)
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(writer, "the payload must be a JSON object", http.StatusBadRequest)
		return
	}
	jws, err := server.storeKit.sign(body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(writer, map[string]string{"jws": jws})
}
