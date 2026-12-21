package protocol

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

var errFingerprint = errors.New("certificaat van de server komt niet overeen met de gepinde fingerprint")

// Fingerprint is de hex-sha256 van een DER-certificaat.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// PinnedTLSConfig is de TLS-configuratie van de agent: alleen een server met
// precies dit certificaat wordt vertrouwd.
func PinnedTLSConfig(fingerprint string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// De standaardcontrole kan niet: het certificaat is self-signed en de
		// hostnaam verschilt per installatie. VerifyConnection doet de echte check.
		InsecureSkipVerify: true, //nolint:gosec // vervangen door certificaat-pinning hieronder
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || Fingerprint(cs.PeerCertificates[0].Raw) != fingerprint {
				return errFingerprint
			}
			return nil
		},
	}
}

var errKeyPin = errors.New("de sleutel van de server komt niet overeen met de gepinde sleutel (--fingerprint)")

// PublicKeyPin is the pin of a certificate's public key: base64 of the
// sha256 of its SubjectPublicKeyInfo, the form curl takes as
// --pinnedpubkey sha256//<pin>. The server's own HTTPS listener uses the
// NATS certificate, so agents pin one identity for both.
func PublicKeyPin(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// NormalizePin accepts a pin with or without the "sha256//" prefix of curl.
func NormalizePin(pin string) string {
	return strings.TrimPrefix(strings.TrimSpace(pin), "sha256//")
}

// PinnedKeyTLSConfig trusts only a server whose certificate carries the
// public key with this pin, for the self-signed HTTPS listener of
// ClusterForge (security review CF-03).
func PinnedKeyTLSConfig(pin string) *tls.Config {
	pin = NormalizePin(pin)
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Self-signed and the host name differs per installation; the
		// check on the pinned key below replaces the standard one.
		InsecureSkipVerify: true, //nolint:gosec // replaced by public key pinning below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || PublicKeyPin(cs.PeerCertificates[0]) != pin {
				return errKeyPin
			}
			return nil
		},
	}
}
