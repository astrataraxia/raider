package web

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	recapCookieName      = "raider-recap"
	csrfCookieName       = "raider-csrf"
	oauthStateCookieName = "raider-oauth-state"
	recapMaxAge          = 30 * 24 * time.Hour
)

type RecapSession struct {
	ChannelID   string `json:"cid"`
	ChannelName string `json:"name"`
	ExpiresAt   int64  `json:"exp"`
}

type Security struct {
	key []byte
	now func() time.Time
}

func NewSecurity(dataDir string, now func() time.Time) *Security {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Security{
		key: loadOrCreateKey(dataDir),
		now: now,
	}
}

func loadOrCreateKey(dataDir string) []byte {
	if strings.TrimSpace(dataDir) != "" {
		keyDir := filepath.Join(dataDir, "dp-keys")
		keyPath := filepath.Join(keyDir, "raider-go.key")
		if raw, err := os.ReadFile(keyPath); err == nil && len(raw) == 32 {
			return raw
		}
		if err := os.MkdirAll(keyDir, 0o700); err == nil {
			buf := make([]byte, 32)
			if _, err := rand.Read(buf); err == nil {
				if err := os.WriteFile(keyPath, buf, 0o600); err == nil {
					return buf
				}
			}
		}
	}
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	return buf
}

func (s *Security) EnsureCSRFToken(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookieName); err == nil && s.verifyCSRFToken(c.Value) {
		return c.Value
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := s.sign(payload)
	token := payload + "." + sig
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	return token
}

func (s *Security) ValidateCSRF(r *http.Request) bool {
	c, err := r.Cookie(csrfCookieName)
	if err != nil || !s.verifyCSRFToken(c.Value) {
		return false
	}
	provided := strings.TrimSpace(r.Header.Get("RequestVerificationToken"))
	if provided == "" {
		provided = strings.TrimSpace(r.FormValue("__RequestVerificationToken"))
	}
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(provided)) == 1
}

func (s *Security) verifyCSRFToken(token string) bool {
	payload, sig, ok := strings.Cut(token, ".")
	if !ok || payload == "" || sig == "" {
		return false
	}
	expected := s.sign(payload)
	return hmac.Equal([]byte(sig), []byte(expected))
}

func (s *Security) sign(payload string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Security) SetRecapSession(w http.ResponseWriter, r *http.Request, channelID, channelName string) error {
	sess := RecapSession{
		ChannelID:   channelID,
		ChannelName: channelName,
		ExpiresAt:   s.now().Add(recapMaxAge).Unix(),
	}
	plain, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nonce, nonce, plain, nil)
	http.SetCookie(w, &http.Cookie{
		Name:     recapCookieName,
		Value:    base64.RawURLEncoding.EncodeToString(sealed),
		Path:     "/",
		MaxAge:   int(recapMaxAge.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	return nil
}

func (s *Security) ClearRecapSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     recapCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

func (s *Security) ReadRecapSession(w http.ResponseWriter, r *http.Request) (*RecapSession, bool) {
	c, err := r.Cookie(recapCookieName)
	if err != nil || c.Value == "" {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil, false
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, false
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return nil, false
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return nil, false
	}
	var sess RecapSession
	if err := json.Unmarshal(plain, &sess); err != nil {
		return nil, false
	}
	now := s.now()
	if sess.ChannelID == "" || now.Unix() > sess.ExpiresAt {
		return nil, false
	}
	// Sliding expiration if past half lifetime
	if time.Unix(sess.ExpiresAt, 0).Sub(now) < recapMaxAge/2 && w != nil {
		_ = s.SetRecapSession(w, r, sess.ChannelID, sess.ChannelName)
	}
	return &sess, true
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if !strings.EqualFold(proto, "https") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("RAIDER_TRUST_PROXY")), "true") {
		return true
	}
	if addrPort, err := netip.ParseAddrPort(strings.TrimSpace(r.RemoteAddr)); err == nil {
		addr := addrPort.Addr()
		return addr.IsLoopback() || addr.IsPrivate()
	}
	if addr, err := netip.ParseAddr(strings.TrimSpace(r.RemoteAddr)); err == nil {
		return addr.IsLoopback() || addr.IsPrivate()
	}
	return false
}
