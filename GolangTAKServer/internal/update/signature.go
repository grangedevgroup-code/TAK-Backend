package update

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const (
	sumsAsset      = "SHA256SUMS"
	signatureAsset = sumsAsset + ".sig"
)

// releaseKey is the public half of the release key as base64 X.509 text, which a test build can replace while linking.
var releaseKey = "MCowBQYDK2VwAyEAsuzCJiSDAwjmVh/1HWsuuTzgbCCybA+2Atavh0dN9JQ="

var errUnsigned = errors.New("the release is not signed, so it was not installed")

// trustedKey is the key that release signatures are checked against.
var trustedKey = mustParseKey(releaseKey)

func mustParseKey(encoded string) ed25519.PublicKey {
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		panic(err)
	}
	key, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		panic(err)
	}
	return key.(ed25519.PublicKey)
}

// signedText is the version and checksum list that the release key signs.
func signedText(version string, sums []byte) []byte {
	return append([]byte("golangtakserver "+version+"\n"), sums...)
}

func verifySums(version string, sums []byte, signature string) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signature))
	if err != nil || !ed25519.Verify(trustedKey, signedText(version, sums), sig) {
		return fmt.Errorf("the signature of release %s is not from the GolangTAKServer release key, so it was not installed", version)
	}
	return nil
}
