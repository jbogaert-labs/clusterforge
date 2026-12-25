package configbackup

// OPNsense zonder agent, via de API (zoals de plugin opnsense van het
// mediaplatform, PR 342 daar): back-up met GET /api/core/backup/download/this,
// de eigen geschiedenis van OPNsense, terugzetten uit die geschiedenis
// (revert_backup) en herstarten. Volledig terugzetten van een willekeurige
// versie gaat via de webinterface (diag_backup.php), want daarvoor heeft
// OPNsense geen API. Sleutel, geheim en wachtwoord komen nooit in een fout of
// een log.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	opnTimeout        = 30 * time.Second
	opnRestoreTimeout = 180 * time.Second
	maxOPNConfig      = 50 << 20
	opnUserAgent      = "clusterforge-configbackup"
)

// OPNError is een fout van een OPNsense, zonder geheimen.
type OPNError struct{ Msg string }

func (e *OPNError) Error() string { return e.Msg }

func opnErr(format string, a ...any) error { return &OPNError{fmt.Sprintf(format, a...)} }

// opnClient praat met één OPNsense.
type opnClient struct {
	base   *url.URL
	key    string
	secret string
	hc     *http.Client
}

func newOPNClient(raw string, verifyTLS bool, key, secret string) (*opnClient, error) {
	u, err := ValidOPNURL(raw)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		// Een firewall in het eigen net: geen proxy.
		Proxy:               nil,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: !verifyTLS}, //nolint:gosec // keuze van de beheerder (zelfondertekend)
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     30 * time.Second,
	}
	return &opnClient{base: u, key: key, secret: secret, hc: &http.Client{Transport: tr, Timeout: opnTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// ValidOPNURL controleert het adres van een OPNsense (https of http, host,
// geen pad of gebruiker).
func ValidOPNURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return nil, &FieldError{"het adres is https://host[:poort] van de OPNsense, zonder pad"}
	}
	u.Path = ""
	return u, nil
}

func (c *opnClient) api(ctx context.Context, method, p string, body io.Reader, limit int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+p, body)
	if err != nil {
		return nil, 0, err
	}
	req.SetBasicAuth(c.key, c.secret)
	req.Header.Set("User-Agent", opnUserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, 0, opnErr("OPNsense onbereikbaar: %s", scrub(err.Error(), c.key, c.secret))
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, opnErr("antwoord van OPNsense onvolledig")
	}
	if int64(len(data)) > limit {
		return nil, resp.StatusCode, opnErr("antwoord van OPNsense groter dan %d MB", limit>>20)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return data, 200, nil
	case http.StatusUnauthorized:
		return nil, 401, opnErr("OPNsense weigert de API-sleutel (401): klopt sleutel en geheim?")
	case http.StatusForbidden:
		return nil, 403, opnErr("de API-gebruiker mist een recht (403): Diagnostics: Configuration History (en Reboot System om te herstarten)")
	}
	return nil, resp.StatusCode, opnErr("OPNsense antwoordt %d op %s", resp.StatusCode, p)
}

func scrub(s string, secrets ...string) string {
	for _, x := range secrets {
		if x != "" {
			s = strings.ReplaceAll(s, x, "***")
		}
	}
	return s
}

// Test probeert de sleutel.
func (c *opnClient) Test(ctx context.Context) error {
	_, _, err := c.api(ctx, http.MethodGet, "/api/core/backup/providers", nil, 1<<20)
	return err
}

// Download haalt de huidige config.xml; bij een oude OPNsense via de plugin
// os-api-backup.
func (c *opnClient) Download(ctx context.Context) ([]byte, error) {
	data, code, err := c.api(ctx, http.MethodGet, "/api/core/backup/download/this", nil, maxOPNConfig)
	if code == http.StatusNotFound {
		data, _, err = c.api(ctx, http.MethodGet, "/api/backup/backup/download", nil, maxOPNConfig)
	}
	if err != nil {
		return nil, err
	}
	if _, err := ParseOPNConfig(data); err != nil {
		return nil, err
	}
	return data, nil
}

// OPNHistoryItem is een versie in de eigen geschiedenis van OPNsense.
type OPNHistoryItem struct {
	ID          string `json:"id"`
	Time        string `json:"time"`
	Description string `json:"description"`
	Username    string `json:"username"`
}

func (c *opnClient) History(ctx context.Context) ([]OPNHistoryItem, error) {
	data, _, err := c.api(ctx, http.MethodGet, "/api/core/backup/backups/this", nil, 8<<20)
	if err != nil {
		return nil, err
	}
	var out struct {
		Items []OPNHistoryItem `json:"items"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, opnErr("onverwacht antwoord op de geschiedenis van OPNsense")
	}
	return out.Items, nil
}

var opnHistoryID = regexp.MustCompile(`^config-[0-9]{1,12}(\.[0-9]{1,9})?(_[0-9]{1,20})?\.xml$`)

// Revert zet een versie uit de eigen geschiedenis terug.
func (c *opnClient) Revert(ctx context.Context, id string) error {
	if !opnHistoryID.MatchString(id) {
		return &FieldError{"ongeldige versie in de geschiedenis van OPNsense"}
	}
	data, _, err := c.api(ctx, http.MethodPost, "/api/core/backup/revert_backup/"+url.PathEscape(id), strings.NewReader("{}"), 1<<20)
	if err != nil {
		return err
	}
	var out struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(data, &out)
	switch out.Status {
	case "reverted":
		return nil
	case "not_found":
		return opnErr("die versie staat niet meer in de geschiedenis van OPNsense; zet ze volledig terug via de webinterface")
	}
	return opnErr("OPNsense zette de versie niet terug (status %q)", out.Status)
}

func (c *opnClient) Reboot(ctx context.Context) error {
	_, _, err := c.api(ctx, http.MethodPost, "/api/core/system/reboot", strings.NewReader("{}"), 1<<20)
	return err
}

// --- volledig terugzetten via de webinterface ---------------------------

var (
	csrfField  = regexp.MustCompile(`<input[^>]*name=["']([A-Za-z0-9_]+)["'][^>]*value=["']([A-Za-z0-9_+/=.-]{8,})["'][^>]*>`)
	csrfHeader = regexp.MustCompile(`setRequestHeader\(\s*["']X-CSRFToken["']\s*,\s*["']([A-Za-z0-9_+/=.-]{8,})["']`)
	alertRe    = regexp.MustCompile(`(?s)class=["'][^"']*alert-(danger|info|success)[^"']*["'][^>]*>(.*?)</div>`)
	tagRe      = regexp.MustCompile(`<[^>]+>`)
)

// csrf leest het token uit de HTML: een verborgen veld (csrf.inc) of de
// kop X-CSRFToken in het script.
func csrf(html []byte) (field, value, header string) {
	for _, m := range csrfField.FindAllSubmatch(html, -1) {
		if bytes.Contains(m[0], []byte(`type="hidden"`)) || bytes.Contains(m[0], []byte(`type='hidden'`)) {
			if string(m[1]) != "usernamefld" && string(m[1]) != "passwordfld" {
				return string(m[1]), string(m[2]), ""
			}
		}
	}
	if m := csrfHeader.FindSubmatch(html); m != nil {
		return "", "", string(m[1])
	}
	return "", "", ""
}

// WebRestore zet config volledig terug zoals System → Configuration →
// Backups → Restore configuration. Het wachtwoord wordt niet bewaard.
func WebRestore(ctx context.Context, raw string, verifyTLS bool, user, password string, config []byte, reboot bool) (string, error) {
	u, err := ValidOPNURL(raw)
	if err != nil {
		return "", err
	}
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: opnRestoreTimeout, Transport: &http.Transport{Proxy: nil,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: !verifyTLS}, //nolint:gosec // keuze van de beheerder
		IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(req *http.Request) (*http.Response, []byte, error) {
		req.Header.Set("User-Agent", opnUserAgent)
		resp, err := hc.Do(req.WithContext(ctx))
		if err != nil {
			return nil, nil, opnErr("OPNsense onbereikbaar: %s", scrub(err.Error(), password))
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		return resp, b, nil
	}
	base := u.String()
	req, _ := http.NewRequest(http.MethodGet, base+"/", nil)
	resp, page, err := do(req)
	if err != nil {
		return "", err
	}
	if loc := resp.Header.Get("Location"); resp.StatusCode/100 == 3 && strings.HasPrefix(loc, "https://") && u.Scheme == "http" {
		return "", opnErr("OPNsense stuurt door naar %s; gebruik dat adres", loc)
	}
	field, value, header := csrf(page)
	form := url.Values{"usernamefld": {user}, "passwordfld": {password}, "login": {"1"}}
	if field != "" {
		form.Set(field, value)
	}
	req, _ = http.NewRequest(http.MethodPost, base+"/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if header != "" {
		req.Header.Set("X-CSRFToken", header)
	}
	resp, _, err = do(req)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
		return "", opnErr("inloggen op de webinterface van OPNsense mislukt: gebruiker, wachtwoord of code fout")
	}
	req, _ = http.NewRequest(http.MethodGet, base+"/diag_backup.php", nil)
	resp, page, err = do(req)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK || bytes.Contains(page, []byte(`name="usernamefld"`)) {
		return "", opnErr("de gebruiker mist het recht System: Configuration: Backups")
	}
	field, value, header = csrf(page)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreatePart(map[string][]string{
		"Content-Disposition": {`form-data; name="conffile"; filename="config.xml"`},
		"Content-Type":        {"text/xml"},
	})
	_, _ = fw.Write(config)
	_ = mw.WriteField("restore", "Restore configuration")
	if reboot {
		_ = mw.WriteField("rebootafterrestore", "on")
	}
	_ = mw.WriteField("keepconsole", "on")
	if field != "" {
		_ = mw.WriteField(field, value)
	}
	_ = mw.Close()
	req, _ = http.NewRequest(http.MethodPost, base+"/diag_backup.php", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if header != "" {
		req.Header.Set("X-CSRFToken", header)
	}
	resp, page, err = do(req)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", opnErr("OPNsense antwoordt %d op het terugzetten", resp.StatusCode)
	}
	alerts := alertRe.FindAllSubmatch(page, -1)
	text := func(m [][]byte) string {
		return strings.Join(strings.Fields(tagRe.ReplaceAllString(string(m[2]), " ")), " ")
	}
	for _, m := range alerts {
		if string(m[1]) == "danger" {
			return "", opnErr("OPNsense: %s", text(m))
		}
	}
	if len(alerts) > 0 {
		return text(alerts[0]), nil
	}
	return "OPNsense meldde niets; kijk de configuratie na in de webinterface", nil
}

// --- config.xml ---------------------------------------------------------

// OPNInfo zijn de gegevens uit een config.xml.
type OPNInfo struct {
	Hostname     string `json:"hostname"`
	RevisionTime string `json:"revision_time,omitempty"`
	RevisionAt   string `json:"revision_at,omitempty"`
	RevisionUser string `json:"revision_user,omitempty"`
	RevisionDesc string `json:"revision_desc,omitempty"`
}

// ParseOPNConfig kijkt een config.xml na: wortel <opnsense>, geen DOCTYPE
// of ENTITY, niet groter dan 50 MB.
func ParseOPNConfig(data []byte) (OPNInfo, error) {
	var info OPNInfo
	if len(data) > maxOPNConfig {
		return info, opnErr("config.xml is groter dan 50 MB")
	}
	if bytes.Contains(data, []byte("<!DOCTYPE")) || bytes.Contains(data, []byte("<!ENTITY")) {
		return info, opnErr("config.xml met DOCTYPE of ENTITY wordt geweigerd")
	}
	var doc struct {
		XMLName xml.Name `xml:"opnsense"`
		System  struct {
			Hostname string `xml:"hostname"`
			Domain   string `xml:"domain"`
		} `xml:"system"`
		Revision struct {
			Time        string `xml:"time"`
			Username    string `xml:"username"`
			Description string `xml:"description"`
		} `xml:"revision"`
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	if err := d.Decode(&doc); err != nil {
		return info, opnErr("dit is geen config.xml van OPNsense (wortel <opnsense>)")
	}
	info.Hostname = doc.System.Hostname
	if doc.System.Domain != "" && info.Hostname != "" {
		info.Hostname += "." + doc.System.Domain
	}
	info.RevisionTime = strings.TrimSpace(doc.Revision.Time)
	if f, err := strconv.ParseFloat(info.RevisionTime, 64); err == nil && f > 0 {
		info.RevisionAt = time.Unix(int64(f), 0).UTC().Format(time.RFC3339)
	}
	info.RevisionUser = doc.Revision.Username
	info.RevisionDesc = doc.Revision.Description
	return info, nil
}

// --- versleutelde export in het formaat van OPNsense ---------------------

const (
	opnEncBegin = "---- BEGIN config.xml ----"
	opnEncEnd   = "---- END config.xml ----"
	opnIter     = 100000
)

func opnKeyIV(password string, salt []byte) ([]byte, []byte, error) {
	k, err := pbkdf2.Key(sha512.New, password, salt, opnIter, 48)
	if err != nil {
		return nil, nil, err
	}
	return k[:32], k[32:], nil
}

// EncryptOPN maakt een export die OPNsense zelf terugzet met Decrypt
// (gelijk aan openssl enc -aes-256-cbc -md sha512 -pbkdf2 -iter 100000).
func EncryptOPN(plain []byte, password string) ([]byte, error) {
	if len(password) < 8 {
		return nil, &FieldError{"het wachtwoord van de export is minstens 8 tekens"}
	}
	salt := make([]byte, 8)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, iv, err := opnKeyIV(password, salt)
	if err != nil {
		return nil, err
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	buf := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	blk, _ := aes.NewCipher(key)
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(buf, buf)
	raw := append(append([]byte("Salted__"), salt...), buf...)
	enc := base64.StdEncoding.EncodeToString(raw)
	var out strings.Builder
	out.WriteString(opnEncBegin + "\nVersion: OPNsense\nCipher: AES-256-CBC\nPBKDF2: 100000\nHash: SHA512\n\n")
	for len(enc) > 76 {
		out.WriteString(enc[:76] + "\n")
		enc = enc[76:]
	}
	out.WriteString(enc + "\n" + opnEncEnd + "\n")
	return []byte(out.String()), nil
}

// DecryptOPN leest een versleutelde export van OPNsense (21.7 en nieuwer).
func DecryptOPN(data []byte, password string) ([]byte, error) {
	s := string(data)
	i, j := strings.Index(s, opnEncBegin), strings.Index(s, opnEncEnd)
	if i < 0 || j < i {
		return nil, &FieldError{"geen versleutelde export van OPNsense"}
	}
	body := s[i+len(opnEncBegin) : j]
	var b64 strings.Builder
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, ":") {
			continue
		}
		b64.WriteString(line)
	}
	if !strings.Contains(body, "PBKDF2") {
		return nil, &FieldError{"exports van vóór OPNsense 21.7 (zonder PBKDF2) kan ClusterForge niet lezen"}
	}
	raw, err := base64.StdEncoding.DecodeString(b64.String())
	if err != nil || len(raw) < 16+aes.BlockSize || string(raw[:8]) != "Salted__" || (len(raw)-16)%aes.BlockSize != 0 {
		return nil, &FieldError{"versleutelde export is beschadigd"}
	}
	key, iv, err := opnKeyIV(password, raw[8:16])
	if err != nil {
		return nil, err
	}
	buf := bytes.Clone(raw[16:])
	blk, _ := aes.NewCipher(key)
	cipher.NewCBCDecrypter(blk, iv).CryptBlocks(buf, buf)
	pad := int(buf[len(buf)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(buf) || !bytes.Equal(buf[len(buf)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return nil, &FieldError{"verkeerd wachtwoord voor deze export"}
	}
	return buf[:len(buf)-pad], nil
}
