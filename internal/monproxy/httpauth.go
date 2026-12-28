package monproxy

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // what Digest and NTLM are defined with
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck // the hash NTLM is defined with
)

// Signing in to an HTTP server (step 18 of the monitoring plan): what the
// authentication of an HTTP agent item and of a web scenario asks. Basic
// sends the credentials with the request. Digest (RFC 7616) and NTLM
// (MS-NLMP, version 2 only) answer a challenge of the server, so the
// password itself never leaves the proxy.

// httpAuth is how the requests of a check sign in.
type httpAuth struct {
	Kind     string // "" for none, BASIC, DIGEST or NTLM
	User     string
	Password string
}

// authKind reads authtype as the Zabbix export writes it.
func authKind(v string) string {
	v = strings.ToUpper(strings.TrimSpace(v))
	if v == "NONE" {
		return ""
	}
	return v
}

func (a httpAuth) check() error {
	switch a.Kind {
	case "", "BASIC", "DIGEST", "NTLM":
		return nil
	}
	return fmt.Errorf("aanmelden met %s kan de proxy niet", a.Kind)
}

// authTransport signs the requests to one server in. A request to any
// other server, such as the target of a redirect, goes out as it is: the
// credentials are for the server of the item only.
type authTransport struct {
	next   http.RoundTripper
	auth   httpAuth
	origin string // scheme://host[:port] the credentials are for
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme+"://"+req.URL.Host != t.origin || req.Header.Get("Authorization") != "" {
		return t.next.RoundTrip(req)
	}
	switch t.auth.Kind {
	case "BASIC":
		r := req.Clone(req.Context())
		r.SetBasicAuth(t.auth.User, t.auth.Password)
		return t.next.RoundTrip(r)
	case "DIGEST":
		return t.digest(req)
	case "NTLM":
		return t.ntlm(req)
	}
	return t.next.RoundTrip(req)
}

// again gives a copy of req to send, with a body of its own: a request
// that answers a challenge goes out more than once.
func again(req *http.Request) (*http.Request, error) {
	r := req.Clone(req.Context())
	if req.Body == nil || req.Body == http.NoBody {
		return r, nil
	}
	if req.GetBody == nil {
		return nil, errors.New("de aanvraag is niet te herhalen")
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	r.Body = body
	return r, nil
}

// drain reads the rest of an answer that is not the final one, so its
// connection can carry the next request.
func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	_ = resp.Body.Close()
}

// --- challenges ---------------------------------------------------------------------

// challenge is one way to sign in that a server offers in WWW-Authenticate.
type challenge struct {
	scheme string            // lower case
	token  string            // the data of NTLM
	params map[string]string // names in lower case
}

// challenges reads the WWW-Authenticate headers. One header may hold
// several challenges, and a comma separates both the challenges and the
// parameters of one: a word followed by "=" is a parameter, any other word
// starts a challenge.
func challenges(h http.Header) []challenge {
	var out []challenge
	for _, line := range h.Values("Www-Authenticate") {
		i := 0
		skip := func(set string) {
			for i < len(line) && strings.IndexByte(set, line[i]) >= 0 {
				i++
			}
		}
		word := func(stop string) string {
			start := i
			for i < len(line) && strings.IndexByte(stop, line[i]) < 0 {
				i++
			}
			return line[start:i]
		}
		for i < len(line) {
			skip(" \t,")
			name := word(" \t,=")
			if name == "" {
				i++
				continue
			}
			skip(" \t")
			if i < len(line) && line[i] == '=' && len(out) > 0 {
				i++
				skip(" \t")
				val := ""
				if i < len(line) && line[i] == '"' {
					i++
					var b strings.Builder
					for i < len(line) && line[i] != '"' {
						if line[i] == '\\' && i+1 < len(line) {
							i++
						}
						b.WriteByte(line[i])
						i++
					}
					i++
					val = b.String()
				} else {
					val = word(" \t,")
				}
				out[len(out)-1].params[strings.ToLower(name)] = val
				continue
			}
			c := challenge{scheme: strings.ToLower(name), params: map[string]string{}}
			// The data of NTLM is one word of base64, which may end in "=".
			at := i
			if data := word(" \t,"); data != "" && !strings.Contains(strings.TrimRight(data, "="), "=") {
				c.token = data
			} else {
				i = at
			}
			out = append(out, c)
		}
	}
	return out
}

// --- Digest -------------------------------------------------------------------------

// digestHash gives the hash of an algorithm of Digest, and whether it is
// the variant with a session key.
func digestHash(algorithm string) (func() hash.Hash, bool, bool) {
	name, sess := strings.CutSuffix(strings.ToUpper(algorithm), "-SESS")
	switch name {
	case "", "MD5":
		return md5.New, sess, true //nolint:gosec // the algorithm the server asks
	case "SHA-256":
		return sha256.New, sess, true
	case "SHA-512-256":
		return sha512.New512_256, sess, true
	}
	return nil, false, false
}

func hexHash(h func() hash.Hash, parts ...string) string {
	w := h()
	_, _ = io.WriteString(w, strings.Join(parts, ":"))
	return hex.EncodeToString(w.Sum(nil))
}

func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// digestAnswer is the Authorization header that answers a Digest
// challenge. body is only read for the protection auth-int.
func digestAnswer(c challenge, a httpAuth, method, uri string, body []byte, cnonce string) (string, bool) {
	h, sess, ok := digestHash(c.params["algorithm"])
	if !ok || c.params["nonce"] == "" {
		return "", false
	}
	realm, nonce := c.params["realm"], c.params["nonce"]
	qop := ""
	for _, q := range strings.Split(c.params["qop"], ",") {
		switch q = strings.ToLower(strings.TrimSpace(q)); {
		case q == "auth":
			qop = q
		case q == "auth-int" && qop == "":
			qop = q
		}
	}
	if c.params["qop"] != "" && qop == "" {
		return "", false
	}
	user := a.User
	if strings.EqualFold(c.params["userhash"], "true") {
		user = hexHash(h, a.User, realm)
	}
	ha1 := hexHash(h, a.User, realm, a.Password)
	if sess {
		ha1 = hexHash(h, ha1, nonce, cnonce)
	}
	ha2 := hexHash(h, method, uri)
	if qop == "auth-int" {
		w := h()
		_, _ = w.Write(body)
		ha2 = hexHash(h, method, uri, hex.EncodeToString(w.Sum(nil)))
	}
	const nc = "00000001"
	response := hexHash(h, ha1, nonce, ha2)
	if qop != "" {
		response = hexHash(h, ha1, nonce, nc, cnonce, qop, ha2)
	}
	out := []string{"username=" + quoted(user), "realm=" + quoted(realm), "nonce=" + quoted(nonce), "uri=" + quoted(uri),
		"response=" + quoted(response)}
	if alg := c.params["algorithm"]; alg != "" {
		out = append(out, "algorithm="+alg)
	}
	if qop != "" {
		out = append(out, "qop="+qop, "nc="+nc, "cnonce="+quoted(cnonce))
	} else if sess {
		out = append(out, "cnonce="+quoted(cnonce))
	}
	if v, ok := c.params["opaque"]; ok {
		out = append(out, "opaque="+quoted(v))
	}
	if strings.EqualFold(c.params["userhash"], "true") {
		out = append(out, "userhash=true")
	}
	return "Digest " + strings.Join(out, ", "), true
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// digest sends the request, and when the server answers with a Digest
// challenge sends it once more with the answer to the first challenge it
// offers that the proxy can answer.
func (t *authTransport) digest(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
	}
	first, err := again(req)
	if err != nil {
		return nil, err
	}
	resp, err := t.next.RoundTrip(first)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	var body []byte
	if req.GetBody != nil {
		if rc, err := req.GetBody(); err == nil {
			body, _ = io.ReadAll(io.LimitReader(rc, maxBody))
			_ = rc.Close()
		}
	}
	for _, c := range challenges(resp.Header) {
		if c.scheme != "digest" {
			continue
		}
		header, ok := digestAnswer(c, t.auth, req.Method, req.URL.RequestURI(), body, randomHex(16))
		if !ok {
			continue
		}
		second, err := again(req)
		if err != nil {
			return resp, nil
		}
		drain(resp)
		second.Header.Set("Authorization", header)
		return t.next.RoundTrip(second)
	}
	return resp, nil
}

// --- NTLM ---------------------------------------------------------------------------

// The flags of NTLM the proxy asks for and answers with (MS-NLMP 2.2.2.5).
const (
	ntlmUnicode     = 0x00000001
	ntlmTarget      = 0x00000004
	ntlmNTLM        = 0x00000200
	ntlmAlwaysSign  = 0x00008000
	ntlmExtended    = 0x00080000
	ntlmTargetInfo  = 0x00800000
	ntlm128         = 0x20000000
	ntlm56          = 0x80000000
	ntlmFlags       = ntlmUnicode | ntlmTarget | ntlmNTLM | ntlmAlwaysSign | ntlmExtended | ntlmTargetInfo | ntlm128 | ntlm56
	ntlmSignature   = "NTLMSSP\x00"
	ntlmAvEOL       = 0
	ntlmAvTimestamp = 7
)

// ntlmNegotiate is the first message: what the proxy can do.
func ntlmNegotiate() []byte {
	b := make([]byte, 32)
	copy(b, ntlmSignature)
	binary.LittleEndian.PutUint32(b[8:], 1)
	binary.LittleEndian.PutUint32(b[12:], ntlmFlags)
	// No domain and no workstation: both fields are empty, at the end.
	binary.LittleEndian.PutUint32(b[20:], 32)
	binary.LittleEndian.PutUint32(b[28:], 32)
	return b
}

// ntlmChallenge is what the answer needs from the second message.
type ntlmChallenge struct {
	flags      uint32
	challenge  []byte
	targetInfo []byte
}

func parseNTLMChallenge(b []byte) (ntlmChallenge, error) {
	bad := errors.New("ongeldig NTLM-antwoord van de server")
	if len(b) < 32 || string(b[:8]) != ntlmSignature || binary.LittleEndian.Uint32(b[8:]) != 2 {
		return ntlmChallenge{}, bad
	}
	c := ntlmChallenge{flags: binary.LittleEndian.Uint32(b[20:]), challenge: b[24:32]}
	if c.flags&ntlmUnicode == 0 {
		return ntlmChallenge{}, errors.New("de server vraagt NTLM zonder Unicode, dat kan de proxy niet")
	}
	if len(b) >= 48 {
		n, off := int(binary.LittleEndian.Uint16(b[40:])), int(binary.LittleEndian.Uint32(b[44:]))
		if off < 0 || n < 0 || off+n > len(b) {
			return ntlmChallenge{}, bad
		}
		c.targetInfo = b[off : off+n]
	}
	return c, nil
}

// ntlmTimestamp gives the time of the server from the target information,
// when it sent one.
func ntlmTimestamp(info []byte) []byte {
	for len(info) >= 4 {
		id, n := binary.LittleEndian.Uint16(info), int(binary.LittleEndian.Uint16(info[2:]))
		if id == ntlmAvEOL || 4+n > len(info) {
			return nil
		}
		if id == ntlmAvTimestamp && n == 8 {
			return info[4:12]
		}
		info = info[4+n:]
	}
	return nil
}

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return b
}

func hmacMD5(key []byte, parts ...[]byte) []byte {
	m := hmac.New(md5.New, key)
	for _, p := range parts {
		_, _ = m.Write(p)
	}
	return m.Sum(nil)
}

// ntlmV2Hash is the key of version 2: NTOWFv2 of MS-NLMP 3.3.2.
func ntlmV2Hash(user, domain, password string) []byte {
	h := md4.New()
	_, _ = h.Write(utf16le(password))
	return hmacMD5(h.Sum(nil), utf16le(strings.ToUpper(user)+domain))
}

// ntlmV2Responses gives the NT and LM answers of version 2 to a challenge.
// A server that sends its time gets no LM answer (MS-NLMP 3.1.5.1.2).
func ntlmV2Responses(key, serverChallenge, clientChallenge, timestamp, targetInfo []byte, withLM bool) (nt, lm []byte) {
	temp := []byte{1, 1, 0, 0, 0, 0, 0, 0}
	temp = append(temp, timestamp...)
	temp = append(temp, clientChallenge...)
	temp = append(temp, 0, 0, 0, 0)
	temp = append(temp, targetInfo...)
	temp = append(temp, 0, 0, 0, 0)
	nt = append(hmacMD5(key, serverChallenge, temp), temp...)
	lm = make([]byte, 24)
	if withLM {
		lm = append(hmacMD5(key, serverChallenge, clientChallenge), clientChallenge...)
	}
	return nt, lm
}

// ntlmUser splits DOMAIN\user; user@domain goes as one name without a domain.
func ntlmUser(name string) (user, domain string) {
	if d, u, ok := strings.Cut(name, `\`); ok {
		return u, d
	}
	return name, ""
}

// ntlmAuthenticate is the third message: the answer to the challenge.
func ntlmAuthenticate(c ntlmChallenge, a httpAuth, now time.Time, clientChallenge []byte) []byte {
	user, domain := ntlmUser(a.User)
	timestamp := ntlmTimestamp(c.targetInfo)
	withLM := timestamp == nil
	if timestamp == nil {
		// 100 ns since 1601, as Windows counts.
		timestamp = make([]byte, 8)
		binary.LittleEndian.PutUint64(timestamp, uint64(now.UnixNano()/100)+116444736000000000)
	}
	nt, lm := ntlmV2Responses(ntlmV2Hash(user, domain, a.Password), c.challenge, clientChallenge, timestamp, c.targetInfo, withLM)
	fields := [][]byte{lm, nt, utf16le(domain), utf16le(user), nil, nil}
	const header = 64
	b := make([]byte, header)
	copy(b, ntlmSignature)
	binary.LittleEndian.PutUint32(b[8:], 3)
	off := header
	for i, f := range fields {
		at := 12 + 8*i
		binary.LittleEndian.PutUint16(b[at:], uint16(len(f)))   //nolint:gosec // a name or an answer of some hundred bytes
		binary.LittleEndian.PutUint16(b[at+2:], uint16(len(f))) //nolint:gosec // idem
		binary.LittleEndian.PutUint32(b[at+4:], uint32(off))    //nolint:gosec // idem
		off += len(f)
	}
	binary.LittleEndian.PutUint32(b[60:], c.flags&ntlmFlags)
	return append(b, bytes.Join(fields, nil)...)
}

// ntlmOffer gives the NTLM challenge among what the server offers: with
// data when it answers the first message, without when it only names NTLM.
func ntlmOffer(h http.Header) (challenge, bool) {
	for _, c := range challenges(h) {
		if c.scheme == "ntlm" {
			return c, true
		}
	}
	return challenge{}, false
}

// ntlm signs a connection in, which takes three requests on it: the
// request as it is, which a server that asks NTLM refuses, the first
// message without the body, and the request with the answer to the
// challenge. A server that does not ask NTLM gets the request once.
func (t *authTransport) ntlm(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
	}
	first, err := again(req)
	if err != nil {
		return nil, err
	}
	resp, err := t.next.RoundTrip(first)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	if _, ok := ntlmOffer(resp.Header); !ok {
		return resp, nil
	}
	drain(resp)
	hello := req.Clone(req.Context())
	hello.Body, hello.GetBody, hello.ContentLength = http.NoBody, nil, 0
	hello.Header.Set("Authorization", "NTLM "+base64.StdEncoding.EncodeToString(ntlmNegotiate()))
	resp, err = t.next.RoundTrip(hello)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	offer, ok := ntlmOffer(resp.Header)
	if !ok || offer.token == "" {
		return resp, nil
	}
	raw, err := base64.StdEncoding.DecodeString(offer.token)
	if err != nil {
		return resp, nil
	}
	c, err := parseNTLMChallenge(raw)
	if err != nil {
		drain(resp)
		return nil, err
	}
	last, err := again(req)
	if err != nil {
		return resp, nil
	}
	drain(resp)
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	last.Header.Set("Authorization", "NTLM "+base64.StdEncoding.EncodeToString(ntlmAuthenticate(c, t.auth, time.Now(), nonce)))
	return t.next.RoundTrip(last)
}
