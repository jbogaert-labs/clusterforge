// Package minisign ondertekent en controleert bestanden in het formaat van
// minisign (https://jedisct1.github.io/minisign/): Ed25519, standaard over
// de BLAKE2b-512 van het bestand ("ED"), of over het bestand zelf ("Ed").
//
// ClusterForge ondertekent hiermee het manifest van de agent-binaries
// (cf-agent.manifest). Iedereen kan dat nakijken met het gewone
// `minisign -Vm cf-agent.manifest -P <sleutel>`, en install.sh doet het met
// minisign of, zonder minisign, met openssl.
package minisign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/scrypt"
)

const (
	algLegacy    = "Ed" // Ed25519 over het bestand
	algPrehashed = "ED" // Ed25519 over BLAKE2b-512 van het bestand
)

// PublicKey is een publieke minisign-sleutel.
type PublicKey struct {
	KeyID [8]byte
	Key   ed25519.PublicKey
}

// PrivateKey is een geheime minisign-sleutel.
type PrivateKey struct {
	KeyID [8]byte
	Key   ed25519.PrivateKey
}

// Public geeft de publieke sleutel.
func (k PrivateKey) Public() PublicKey {
	return PublicKey{KeyID: k.KeyID, Key: k.Key.Public().(ed25519.PublicKey)}
}

// ID is de sleutel-ID zoals minisign hem toont.
func (k PublicKey) ID() string {
	return fmt.Sprintf("%016X", binary.LittleEndian.Uint64(k.KeyID[:]))
}

// String is de publieke sleutel op één regel (minisign -P).
func (k PublicKey) String() string {
	b := make([]byte, 0, 42)
	b = append(b, algLegacy...)
	b = append(b, k.KeyID[:]...)
	b = append(b, k.Key...)
	return base64.StdEncoding.EncodeToString(b)
}

// File is de publieke sleutel als minisign.pub.
func (k PublicKey) File() []byte {
	return []byte("untrusted comment: minisign public key " + k.ID() + "\n" + k.String() + "\n")
}

// GenerateKey maakt een nieuw sleutelpaar.
func GenerateKey() (PrivateKey, error) {
	var k PrivateKey
	if _, err := rand.Read(k.KeyID[:]); err != nil {
		return k, err
	}
	_, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return k, err
	}
	k.Key = sk
	return k, nil
}

// ParsePublicKey leest een publieke sleutel: de regel van minisign -P of een
// heel minisign.pub-bestand.
func ParsePublicKey(s string) (PublicKey, error) {
	var k PublicKey
	line := keyLine(s)
	b, err := base64.StdEncoding.DecodeString(line)
	if err != nil || len(b) != 42 || string(b[:2]) != algLegacy {
		return k, errors.New("geen publieke minisign-sleutel")
	}
	copy(k.KeyID[:], b[2:10])
	k.Key = ed25519.PublicKey(bytes.Clone(b[10:]))
	return k, nil
}

// keyLine haalt de base64-regel uit een sleutelbestand (of geeft de regel
// zelf terug).
func keyLine(s string) string {
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "untrusted comment:") {
			return l
		}
	}
	return ""
}

const secretKeyLen = 2 + 2 + 2 + 32 + 8 + 8 + 8 + 64 + 32

// ParsePrivateKey leest een geheime sleutel in het formaat van minisign
// (minisign.key). Een sleutel met wachtwoord (minisign -G zonder -W) heeft
// password nodig; een sleutel zonder wachtwoord negeert het.
func ParsePrivateKey(s, password string) (PrivateKey, error) {
	var k PrivateKey
	b, err := base64.StdEncoding.DecodeString(keyLine(s))
	if err != nil || len(b) != secretKeyLen || string(b[:2]) != algLegacy || string(b[4:6]) != "B2" {
		return k, errors.New("geen geheime minisign-sleutel")
	}
	kdf := b[2:4]
	salt := b[6:38]
	ops := binary.LittleEndian.Uint64(b[38:46])
	mem := binary.LittleEndian.Uint64(b[46:54])
	keynum := bytes.Clone(b[54:])
	switch string(kdf) {
	case "\x00\x00":
	case "Sc":
		if password == "" {
			return k, errors.New("deze geheime sleutel heeft een wachtwoord")
		}
		nLog2, r, p := pickParams(ops, mem)
		stream, err := scrypt.Key([]byte(password), salt, 1<<nLog2, r, p, len(keynum))
		if err != nil {
			return k, err
		}
		for i := range keynum {
			keynum[i] ^= stream[i]
		}
	default:
		return k, errors.New("onbekende sleutelafleiding in de geheime sleutel")
	}
	copy(k.KeyID[:], keynum[:8])
	sk := keynum[8:72]
	h, _ := blake2b.New256(nil)
	h.Write(b[:2])
	h.Write(keynum[:72])
	if !bytes.Equal(h.Sum(nil), keynum[72:]) {
		return k, errors.New("controlesom van de geheime sleutel klopt niet (verkeerd wachtwoord?)")
	}
	k.Key = ed25519.PrivateKey(bytes.Clone(sk))
	return k, nil
}

// pickParams is pickparams van libsodium voor scrypt.
func pickParams(ops, mem uint64) (nLog2 uint, r, p int) {
	if ops < 32768 {
		ops = 32768
	}
	r = 8
	var maxN uint64
	if ops < mem/32 {
		p = 1
		maxN = ops / uint64(r*4)
	} else {
		maxN = mem / uint64(r*128)
	}
	for nLog2 = 1; nLog2 < 63; nLog2++ {
		if uint64(1)<<nLog2 > maxN/2 {
			break
		}
	}
	if ops >= mem/32 {
		maxrp := (ops / 4) / (uint64(1) << nLog2)
		if maxrp > 0x3fffffff {
			maxrp = 0x3fffffff
		}
		p = int(uint32(maxrp)) / r
	}
	return nLog2, r, p
}

// File is de geheime sleutel als minisign.key zonder wachtwoord (zoals
// minisign -G -W): zo past hij in één geheim van GitHub.
func (k PrivateKey) File() []byte {
	b := make([]byte, 0, secretKeyLen)
	b = append(b, algLegacy...)
	b = append(b, 0, 0)
	b = append(b, "B2"...)
	b = append(b, make([]byte, 32+8+8)...)
	b = append(b, k.KeyID[:]...)
	b = append(b, k.Key...)
	h, _ := blake2b.New256(nil)
	h.Write([]byte(algLegacy))
	h.Write(k.KeyID[:])
	h.Write(k.Key)
	b = h.Sum(b)
	return []byte("untrusted comment: minisign secret key (cf-release-sign, zonder wachtwoord)\n" +
		base64.StdEncoding.EncodeToString(b) + "\n")
}

// Sign maakt een handtekening (.minisig) over msg, met trusted comment
// trusted (één regel).
func Sign(k PrivateKey, msg []byte, trusted string) []byte {
	trusted = strings.ReplaceAll(trusted, "\n", " ")
	h := blake2b.Sum512(msg)
	sig := ed25519.Sign(k.Key, h[:])
	line := make([]byte, 0, 74)
	line = append(line, algPrehashed...)
	line = append(line, k.KeyID[:]...)
	line = append(line, sig...)
	global := ed25519.Sign(k.Key, append(bytes.Clone(sig), trusted...))
	return []byte("untrusted comment: signature from cf-release-sign\n" +
		base64.StdEncoding.EncodeToString(line) + "\n" +
		"trusted comment: " + trusted + "\n" +
		base64.StdEncoding.EncodeToString(global) + "\n")
}

// Verify controleert een handtekening over msg en geeft het trusted
// comment terug.
func Verify(k PublicKey, msg, sigFile []byte) (string, error) {
	lines := strings.Split(strings.TrimRight(string(sigFile), "\n"), "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[2], "trusted comment: ") {
		return "", errors.New("geen minisign-handtekening")
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(b) != 74 {
		return "", errors.New("geen minisign-handtekening")
	}
	if !bytes.Equal(b[2:10], k.KeyID[:]) {
		return "", fmt.Errorf("ondertekend met een andere sleutel dan %s", k.ID())
	}
	sig := b[10:]
	data := msg
	switch string(b[:2]) {
	case algPrehashed:
		h := blake2b.Sum512(msg)
		data = h[:]
	case algLegacy:
	default:
		return "", errors.New("onbekend handtekeningalgoritme")
	}
	if !ed25519.Verify(k.Key, data, sig) {
		return "", errors.New("handtekening klopt niet")
	}
	trusted := strings.TrimPrefix(strings.TrimRight(lines[2], "\r"), "trusted comment: ")
	global, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[3]))
	if err != nil || !ed25519.Verify(k.Key, append(bytes.Clone(sig), trusted...), global) {
		return "", errors.New("handtekening van het trusted comment klopt niet")
	}
	return trusted, nil
}
