package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hoshinoneko/probe/internal/crypto"
	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/store/pg"
	"github.com/pquerna/otp/totp"
)

const (
	SessionCookieName = "probe_session"
	CSRFCookieName    = "probe_csrf"
	CSRFHeaderName    = "X-CSRF-Token"
	sessionTTL        = 7 * 24 * time.Hour
)

type Principal struct {
	User      *model.User
	Token     *model.APIToken
	CSRFToken string
	IsAdmin   bool
}

type ipRateEntry struct {
	count   int
	resetAt time.Time
}

// Precomputed dummy Argon2id hash to equalize timing when username does not exist.
const dummyPasswordHash = "$argon2id$v=19$m=65536,t=2,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type Service struct {
	pg           *pg.Store
	box          *crypto.Box
	secureCookie bool
	trustProxy   bool

	rlMu sync.Mutex
	rl   map[string]*ipRateEntry
}

func NewService(pgStore *pg.Store, box *crypto.Box, secureCookie, trustProxy bool) *Service {
	return &Service{
		pg:           pgStore,
		box:          box,
		secureCookie: secureCookie,
		trustProxy:   trustProxy,
		rl:           make(map[string]*ipRateEntry),
	}
}

func (s *Service) AllowLoginAttempt(ip string) bool {
	now := time.Now()
	s.rlMu.Lock()
	defer s.rlMu.Unlock()
	// Evict expired entries when map grows to prevent memory exhaustion DoS
	if len(s.rl) > 1000 {
		for k, v := range s.rl {
			if now.After(v.resetAt) {
				delete(s.rl, k)
			}
		}
		if len(s.rl) > 10000 {
			return false
		}
	}
	ent := s.rl[ip]
	if ent == nil || now.After(ent.resetAt) {
		s.rl[ip] = &ipRateEntry{count: 1, resetAt: now.Add(5 * time.Minute)}
		return true
	}
	ent.count++
	return ent.count <= 15
}

func (s *Service) Login(ctx context.Context, username, password, totpCode, ip, ua string) (*model.User, *pg.Session, error) {
	if !s.AllowLoginAttempt(ip) {
		return nil, nil, errors.New("登录尝试过于频繁，请 5 分钟后再试")
	}
	user, err := s.pg.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, nil, err
	}
	if user == nil {
		// Equalize response timing to mitigate username enumeration
		_ = crypto.VerifyPassword(password, dummyPasswordHash)
		return nil, nil, errors.New("用户名或密码错误")
	}
	if user.LockedUntil != nil && time.Now().Before(*user.LockedUntil) {
		return nil, nil, errors.New("账号已暂时锁定，请稍后再试")
	}
	if !crypto.VerifyPassword(password, user.PasswordHash) {
		_ = s.pg.RecordLoginFailure(ctx, user.ID, 5, 15*time.Minute)
		return nil, nil, errors.New("用户名或密码错误")
	}
	if user.TOTPEnabled {
		if strings.TrimSpace(totpCode) == "" {
			return nil, nil, ErrTOTPRequired
		}
		secret, err := s.box.Decrypt(user.TOTPSecretEnc)
		if err != nil || !totp.Validate(strings.TrimSpace(totpCode), secret) {
			_ = s.pg.RecordLoginFailure(ctx, user.ID, 5, 15*time.Minute)
			return nil, nil, errors.New("二步验证码错误")
		}
	}

	_ = s.pg.ClearLoginFailures(ctx, user.ID)
	sessID, err := crypto.RandomHex(32)
	if err != nil {
		return nil, nil, err
	}
	csrfTok, err := crypto.RandomHex(24)
	if err != nil {
		return nil, nil, err
	}
	sess := pg.Session{
		ID:        sessID,
		UserID:    user.ID,
		CSRFToken: csrfTok,
		IP:        ip,
		UserAgent: ua,
		ExpiresAt: time.Now().Add(sessionTTL),
	}
	if err := s.pg.CreateSession(ctx, sess); err != nil {
		return nil, nil, err
	}
	_ = s.pg.AddAuditLog(ctx, user.Username, "login", "", "管理员登录成功", ip)
	return user, &sess, nil
}

var ErrTOTPRequired = errors.New("totp_required")

func (s *Service) SetSessionCookies(w http.ResponseWriter, sess *pg.Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sess.ID,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    sess.CSRFToken,
		Path:     "/",
		HttpOnly: false,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

func (s *Service) ClearSessionCookies(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: false,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// Resolve inspects the request cookies or Bearer token and returns a Principal (or nil if guest).
func (s *Service) Resolve(r *http.Request) *Principal {
	ctx := r.Context()

	// 1. Bearer API token
	if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		raw := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		if raw != "" {
			tok, err := s.pg.VerifyAPIToken(ctx, crypto.HashToken(raw))
			if err == nil && tok != nil {
				return &Principal{
					Token:   tok,
					IsAdmin: tok.Scope == "admin",
				}
			}
		}
	}

	// 2. Session cookie
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	sess, err := s.pg.GetSession(ctx, cookie.Value)
	if err != nil || sess == nil {
		return nil
	}
	user, err := s.pg.GetUserByID(ctx, sess.UserID)
	if err != nil || user == nil {
		return nil
	}
	return &Principal{
		User:      user,
		CSRFToken: sess.CSRFToken,
		IsAdmin:   user.Role == "admin",
	}
}

func (s *Service) VerifyCSRF(r *http.Request, p *Principal) bool {
	if p == nil {
		return false
	}
	// Bearer token requests are not vulnerable to CSRF
	if p.Token != nil {
		return true
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	got := r.Header.Get(CSRFHeaderName)
	if got == "" || p.CSRFToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(p.CSRFToken)) == 1
}

func (s *Service) GenerateTOTP(username, issuer string) (secret, otpauthURL string, err error) {
	if issuer == "" {
		issuer = "Probe"
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      issuer,
		AccountName: username,
	})
	if err != nil {
		return "", "", err
	}
	return key.Secret(), key.URL(), nil
}

func (s *Service) EnableTOTP(ctx context.Context, userID int64, secret, code string) error {
	if !totp.Validate(strings.TrimSpace(code), secret) {
		return errors.New("验证码无效，请核对手机时间或重新扫描")
	}
	enc, err := s.box.Encrypt(secret)
	if err != nil {
		return err
	}
	return s.pg.SaveUserTOTP(ctx, userID, enc, true)
}

func (s *Service) ClientIP(r *http.Request) string {
	remoteHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remoteHost = r.RemoteAddr
	}
	// Only trust proxy headers when explicitly running in proxy mode and connection comes from a local/private proxy
	if s.trustProxy && isLocalOrPrivateIP(remoteHost) {
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" && net.ParseIP(xri) != nil {
			return xri
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if cand := strings.TrimSpace(parts[0]); net.ParseIP(cand) != nil {
				return cand
			}
		}
	}
	return remoteHost
}

func isLocalOrPrivateIP(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}
