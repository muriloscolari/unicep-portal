package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
)

const (
	maxBodyBytes   = 16 << 20
	maxSessions    = 4096
	sessionIdleTTL = 2 * time.Hour
)

var (
	// ErrInvalidCredentials indicates the portal rejected username/password/profile.
	ErrInvalidCredentials = errors.New("invalid portal credentials")
	// ErrSessionExpired indicates the portal redirected to session_abandon.asp or login.php.
	ErrSessionExpired = errors.New("portal session expired")
	// ErrFileTooLarge indicates an upstream portal response exceeded the 16 MiB limit.
	ErrFileTooLarge = errors.New("arquivo excede o limite de 16 MB")
)

// CredentialProvider resolves a user's stored password and profile for transparent re-login.
type CredentialProvider func(ra string) (password string, perfil string, err error)

// Manager maintains per-student authenticated HTTP cookie jars and performs portal operations.
type Manager struct {
	baseURL    string
	baseScheme string
	baseHost   string
	mu         sync.RWMutex
	sessions   map[string]*studentSession
	creds      CredentialProvider
}

type studentSession struct {
	mu           sync.Mutex
	client       *http.Client
	jar          *cookiejar.Jar
	info         StudentInfo
	nacOpen      bool
	lastUsedNano atomic.Int64
}

// NewManager creates a portal client manager targeting baseURL.
func NewManager(baseURL string, creds CredentialProvider) *Manager {
	trimmed := strings.TrimRight(baseURL, "/")
	parsed, _ := url.Parse(trimmed)
	scheme, host := "https", ""
	if parsed != nil {
		if parsed.Scheme != "" {
			scheme = strings.ToLower(parsed.Scheme)
		}
		host = parsed.Host
	}
	return &Manager{
		baseURL:    trimmed,
		baseScheme: scheme,
		baseHost:   host,
		sessions:   make(map[string]*studentSession),
		creds:      creds,
	}
}

// EvictSession drops any cached upstream portal session and cookies for ra.
func (m *Manager) EvictSession(ra string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, ra)
}

func (m *Manager) newHTTPClient() (*http.Client, *cookiejar.Jar, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, nil, err
	}
	client := &http.Client{
		Jar:     jar,
		Timeout: 25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if m.baseHost != "" && (!strings.EqualFold(req.URL.Host, m.baseHost) || !strings.EqualFold(req.URL.Scheme, m.baseScheme)) {
				return errors.New("blocked external portal redirect")
			}
			path := strings.ToLower(req.URL.Path)
			if strings.Contains(path, "session_abandon.asp") || strings.Contains(path, "/index/login.php") {
				return ErrSessionExpired
			}
			if len(via) >= 8 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	return client, jar, nil
}

func (m *Manager) getOrCreateSession(ra, perfil string) (*studentSession, error) {
	now := time.Now()
	m.mu.RLock()
	s, ok := m.sessions[ra]
	m.mu.RUnlock()
	if ok {
		s.lastUsedNano.Store(now.UnixNano())
		return s, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok = m.sessions[ra]; ok {
		s.lastUsedNano.Store(now.UnixNano())
		return s, nil
	}

	m.evictSessionsLocked(now)

	client, jar, err := m.newHTTPClient()
	if err != nil {
		return nil, err
	}

	s = &studentSession{
		client: client,
		jar:    jar,
		info: StudentInfo{
			RA:     ra,
			Perfil: perfil,
		},
	}
	s.lastUsedNano.Store(now.UnixNano())
	m.sessions[ra] = s
	return s, nil
}

func (m *Manager) evictSessionsLocked(now time.Time) {
	cutoff := now.Add(-sessionIdleTTL).UnixNano()
	for k, existing := range m.sessions {
		if last := existing.lastUsedNano.Load(); last > 0 && last < cutoff {
			delete(m.sessions, k)
		}
	}
	for len(m.sessions) >= maxSessions {
		var oldestKey string
		var oldestNano int64
		for k, existing := range m.sessions {
			last := existing.lastUsedNano.Load()
			if oldestKey == "" || last < oldestNano {
				oldestKey = k
				oldestNano = last
			}
		}
		if oldestKey == "" {
			break
		}
		delete(m.sessions, oldestKey)
	}
}

// Login authenticates against auth_academico.asp, runs validaEntrada.asp, and initializes the ASP/PHP cookies.
func (m *Manager) Login(ctx context.Context, ra, password, perfil string) (StudentInfo, bool, error) {
	if perfil == "" {
		perfil = "alunograd"
	}

	client, jar, err := m.newHTTPClient()
	if err != nil {
		return StudentInfo{}, false, err
	}
	info, nacOpen, err := m.authenticateClient(ctx, client, jar, ra, password, perfil)
	if err != nil {
		return StudentInfo{}, false, err
	}

	sess, err := m.getOrCreateSession(ra, perfil)
	if err != nil {
		return StudentInfo{}, false, err
	}
	sess.mu.Lock()
	sess.client = client
	sess.jar = jar
	sess.info = info
	sess.nacOpen = nacOpen
	sess.lastUsedNano.Store(time.Now().UnixNano())
	sess.mu.Unlock()
	return info, nacOpen, nil
}

func (m *Manager) authenticateClient(ctx context.Context, client *http.Client, jar *cookiejar.Jar, ra, password, perfil string) (StudentInfo, bool, error) {
	form := url.Values{}
	form.Set("campo", "")
	form.Set("u", "uni")
	form.Set("ambiente", "academico")
	form.Set("usuario", ra)
	form.Set("senha", password)
	form.Set("txttipo", perfil)

	encodedBody, err := encodeFormISO88591(form)
	if err != nil {
		return StudentInfo{}, false, err
	}

	// Do not auto-follow the login 302 so we can inspect where auth_academico.asp redirects.
	noRedirectClient := *client
	noRedirectClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	loginURL := m.baseURL + "/index/auth/auth_academico.asp"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, strings.NewReader(encodedBody))
	if err != nil {
		return StudentInfo{}, false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", m.baseURL+"/index/login.php?amb=academico&u=uni")

	resp, err := noRedirectClient.Do(req)
	if err != nil {
		return StudentInfo{}, false, fmt.Errorf("login request: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()

	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusFound || loc == "" || strings.Contains(strings.ToLower(loc), "login.php") {
		return StudentInfo{}, false, ErrInvalidCredentials
	}

	nacOpen := false
	// Follow preAvaliacaoInstitucionalDis.php if gated by NAC, then run validaEntrada.asp.
	if strings.Contains(strings.ToLower(loc), "preavaliacaoinstitucionaldis.php") {
		preURL := resolveRelative(loginURL, loc)
		if !m.isSameOriginURL(preURL) {
			return StudentInfo{}, false, errors.New("blocked external portal redirect")
		}
		if _, _, err := m.doGetRaw(ctx, client, preURL); err != nil {
			return StudentInfo{}, false, fmt.Errorf("load evaluation gate: %w", err)
		}
		nacOpen = m.checkNacGate(ctx, client)
		if _, _, err := m.doGetRaw(ctx, client, m.baseURL+"/MVCGraduacao/Controller/validaEntrada.asp"); err != nil {
			return StudentInfo{}, false, fmt.Errorf("validaEntrada: %w", err)
		}
	}

	// Load ambiente_estudante.asp to populate usuarioLogado + campus cookies and verify access.
	body, _, err := m.doGetRaw(ctx, client, m.baseURL+"/ambiente_aluno/ambiente_estudante.asp")
	if err != nil {
		if errors.Is(err, ErrSessionExpired) {
			return StudentInfo{}, false, ErrInvalidCredentials
		}
		return StudentInfo{}, false, fmt.Errorf("enter student portal: %w", err)
	}

	if strings.Contains(strings.ToLower(string(body)), "usuário e/ou senha inválidos") {
		return StudentInfo{}, false, ErrInvalidCredentials
	}

	info := m.extractStudentInfo(jar, ra, perfil)
	return info, nacOpen, nil
}

func (m *Manager) isSameOriginURL(rawURL string) bool {
	if m.baseHost == "" {
		return true
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, m.baseHost) && strings.EqualFold(parsed.Scheme, m.baseScheme)
}

func (m *Manager) checkNacGate(ctx context.Context, client *http.Client) bool {
	u := m.baseURL + "/MVCGraduacao/Controller/avaliacaoInstitucionalDis.php?acao=verificaPrazoResposta&destinacao=DI"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var payload struct {
		Retorno string `json:"retorno"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload); err != nil {
		return false
	}
	return strings.EqualFold(payload.Retorno, "obrigatorio")
}

func (m *Manager) extractStudentInfo(jar *cookiejar.Jar, ra, perfil string) StudentInfo {
	u, _ := url.Parse(m.baseURL)
	info := StudentInfo{RA: ra, Perfil: perfil}
	for _, c := range jar.Cookies(u) {
		val, err := url.QueryUnescape(c.Value)
		if err != nil {
			val = c.Value
		}
		switch c.Name {
		case "userName":
			info.Name = strings.TrimSpace(val)
		case "userCampus", "campus":
			if info.Campus == "" {
				info.Campus = strings.TrimSpace(val)
			}
		case "userSemestre":
			info.Semester = strings.TrimSpace(val)
		case "userRA":
			if val != "" {
				info.RA = strings.TrimSpace(val)
			}
		}
	}
	return info
}

// FetchHTML fetches a portal path and decodes windows-1252/UTF-8 automatically, retrying once after re-login on session expiry.
func (m *Manager) FetchHTML(ctx context.Context, ra, relPath string) (string, StudentInfo, bool, error) {
	raw, _, info, nacOpen, err := m.FetchRaw(ctx, ra, relPath)
	if err != nil {
		return "", StudentInfo{}, false, err
	}
	decoded, err := DecodePortalHTML(raw)
	if err != nil {
		return "", StudentInfo{}, false, err
	}
	return decoded, info, nacOpen, nil
}

// PostFormHTML submits an ISO-8859-1 form to a portal path and decodes the HTML response, retrying once on session expiry.
func (m *Manager) PostFormHTML(ctx context.Context, ra, relPath string, values url.Values) (string, StudentInfo, bool, error) {
	sess, err := m.getOrCreateSession(ra, "alunograd")
	if err != nil {
		return "", StudentInfo{}, false, err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()

	targetURL := m.normalizeURL(relPath)
	if sess.info.Name == "" {
		if err := m.reloginLocked(ctx, sess, ra); err != nil {
			return "", StudentInfo{}, false, err
		}
	}

	raw, _, err := m.doPostFormRaw(ctx, sess.client, targetURL, values)
	if errors.Is(err, ErrSessionExpired) {
		if err := m.reloginLocked(ctx, sess, ra); err != nil {
			return "", StudentInfo{}, false, err
		}
		raw, _, err = m.doPostFormRaw(ctx, sess.client, targetURL, values)
	}
	if err != nil {
		return "", StudentInfo{}, false, err
	}
	decoded, err := DecodePortalHTML(raw)
	if err != nil {
		return "", StudentInfo{}, false, err
	}
	return decoded, sess.info, sess.nacOpen, nil
}

// FetchRaw fetches raw bytes and Content-Type for HTML pages or PDFs, transparently refreshing expired sessions.
func (m *Manager) FetchRaw(ctx context.Context, ra, relPath string) ([]byte, string, StudentInfo, bool, error) {
	sess, err := m.getOrCreateSession(ra, "alunograd")
	if err != nil {
		return nil, "", StudentInfo{}, false, err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()

	targetURL := m.normalizeURL(relPath)
	if sess.info.Name == "" {
		if err := m.reloginLocked(ctx, sess, ra); err != nil {
			return nil, "", StudentInfo{}, false, err
		}
	}

	raw, ct, err := m.doGetRaw(ctx, sess.client, targetURL)
	if errors.Is(err, ErrSessionExpired) {
		if err := m.reloginLocked(ctx, sess, ra); err != nil {
			return nil, "", StudentInfo{}, false, err
		}
		raw, ct, err = m.doGetRaw(ctx, sess.client, targetURL)
	}
	if err != nil {
		return nil, "", StudentInfo{}, false, err
	}
	return raw, ct, sess.info, sess.nacOpen, nil
}

func (m *Manager) reloginLocked(ctx context.Context, sess *studentSession, ra string) error {
	if m.creds == nil {
		return ErrSessionExpired
	}
	pass, perfil, err := m.creds(ra)
	if err != nil {
		return err
	}
	if perfil == "" {
		perfil = "alunograd"
	}
	client, jar, err := m.newHTTPClient()
	if err != nil {
		return err
	}
	info, nacOpen, err := m.authenticateClient(ctx, client, jar, ra, pass, perfil)
	if err != nil {
		return err
	}
	sess.client = client
	sess.jar = jar
	sess.info = info
	sess.nacOpen = nacOpen
	return nil
}

func (m *Manager) doGetRaw(ctx context.Context, client *http.Client, targetURL string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", err
	}
	return m.executeBoundedRequest(client, req)
}

func (m *Manager) doPostFormRaw(ctx context.Context, client *http.Client, targetURL string, values url.Values) ([]byte, string, error) {
	encoded, err := encodeFormISO88591(values)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(encoded))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return m.executeBoundedRequest(client, req)
}

func (m *Manager) executeBoundedRequest(client *http.Client, req *http.Request) ([]byte, string, error) {
	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) && errors.Is(urlErr.Err, ErrSessionExpired) {
			return nil, "", ErrSessionExpired
		}
		if errors.Is(err, ErrSessionExpired) {
			return nil, "", ErrSessionExpired
		}
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.ContentLength > maxBodyBytes {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, "", ErrFileTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > maxBodyBytes {
		return nil, "", ErrFileTooLarge
	}
	return body, resp.Header.Get("Content-Type"), nil
}

func (m *Manager) normalizeURL(relPath string) string {
	full := relPath
	if !strings.HasPrefix(relPath, "http://") && !strings.HasPrefix(relPath, "https://") {
		if !strings.HasPrefix(relPath, "/") {
			full = m.baseURL + "/" + relPath
		} else {
			full = m.baseURL + relPath
		}
	}
	if idx := strings.IndexByte(full, '?'); idx >= 0 {
		base := full[:idx]
		rawQuery := full[idx+1:]
		return base + "?" + encodeRawQueryISO88591(rawQuery)
	}
	return full
}

// encodeRawQueryISO88591 encodes parameter values in rawQuery using Windows-1252/ISO-8859-1 percent-encoding
// (e.g. spaces as %20 and accented letters as %E7/%E3) so IIS/Classic ASP accepts raw portal option values.
func encodeRawQueryISO88591(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	enc := charmap.Windows1252.NewEncoder()
	parts := strings.Split(rawQuery, "&")
	for i, part := range parts {
		if part == "" {
			continue
		}
		eq := strings.IndexByte(part, '=')
		if eq < 0 {
			parts[i] = escapeQueryTokenISO88591(enc, part)
			continue
		}
		k := part[:eq]
		v := part[eq+1:]
		parts[i] = escapeQueryTokenISO88591(enc, k) + "=" + escapeQueryTokenISO88591(enc, v)
	}
	return strings.Join(parts, "&")
}

func escapeQueryTokenISO88591(enc *encoding.Encoder, s string) string {
	isoStr, err := enc.String(s)
	if err != nil {
		isoStr = s
	}
	b := []byte(isoStr)
	var buf bytes.Buffer
	for i := 0; i < len(b); i++ {
		c := b[i]
		// Preserve valid existing %XX escapes.
		if c == '%' && i+2 < len(b) && isHexDigit(b[i+1]) && isHexDigit(b[i+2]) {
			buf.WriteByte(c)
			buf.WriteByte(b[i+1])
			buf.WriteByte(b[i+2])
			i += 2
			continue
		}
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' || c == '@' {
			buf.WriteByte(c)
		} else {
			fmt.Fprintf(&buf, "%%%02X", c)
		}
	}
	return buf.String()
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func resolveRelative(baseStr, loc string) string {
	base, err := url.Parse(baseStr)
	if err != nil {
		return loc
	}
	ref, err := url.Parse(loc)
	if err != nil {
		return loc
	}
	return base.ResolveReference(ref).String()
}

func encodeFormISO88591(values url.Values) (string, error) {
	enc := charmap.ISO8859_1.NewEncoder()
	parts := make([]string, 0, len(values))
	for k, list := range values {
		for _, v := range list {
			isoVal, err := enc.String(v)
			if err != nil {
				isoVal = v
			}
			parts = append(parts, url.QueryEscape(k)+"="+escapeISO88591Bytes([]byte(isoVal)))
		}
	}
	return strings.Join(parts, "&"), nil
}

func escapeISO88591Bytes(b []byte) string {
	var buf bytes.Buffer
	for _, c := range b {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			buf.WriteByte(c)
		} else if c == ' ' {
			buf.WriteByte('+')
		} else {
			fmt.Fprintf(&buf, "%%%02X", c)
		}
	}
	return buf.String()
}

// DecodePortalHTML converts windows-1252 HTML responses to UTF-8 unless the document is already valid UTF-8.
func DecodePortalHTML(raw []byte) (string, error) {
	if utf8.Valid(raw) {
		return string(raw), nil
	}
	sample := strings.ToLower(string(raw[:min(len(raw), 1024)]))
	if strings.Contains(sample, `<meta charset="utf-8"`) {
		return string(raw), nil
	}
	decoded, err := charmap.Windows1252.NewDecoder().Bytes(raw)
	if err != nil {
		return string(raw), nil
	}
	return string(decoded), nil
}
