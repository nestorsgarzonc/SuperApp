// Package testutil agrupa utilidades de prueba reutilizables entre paquetes.
package testutil

import (
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"net/url"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// MustParseURL parsea raw o entra en pánico (solo para pruebas).
func MustParseURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}

// RSAJWK publica una clave RSA como JWK (kty, use, alg, kid, n, e).
func RSAJWK(kid string, k *rsa.PublicKey) map[string]string {
	return map[string]string{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
		"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()),
	}
}

// SignRS256 firma un JWT RS256; si keyID está vacío no pone kid en la cabecera.
func SignRS256(t *testing.T, key *rsa.PrivateKey, keyID string, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	if keyID != "" {
		tok.Header["kid"] = keyID
	}
	raw, err := tok.SignedString(key)
	require.NoError(t, err)
	return raw
}

// SignHS256 firma un JWT HS256 con el secreto dado.
func SignHS256(t *testing.T, secret string, claims jwt.MapClaims) string {
	t.Helper()
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	require.NoError(t, err)
	return raw
}
