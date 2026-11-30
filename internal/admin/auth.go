// Package admin guards the private review page: it lives under a secret,
// randomly generated path and needs a password. Logins set a signed,
// HttpOnly cookie scoped to that path; failed logins are rate-limited per IP.
package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/site"
)

const (
	cookieName  = "illion_admin"
	sessionLife = 30 * 24 * time.Hour
	maxFailures = 8                // per IP...
	failWindow  = 15 * time.Minute // ...per window
)

// Auth checks admin logins.
type Auth struct {
	hash   []byte
	key    []byte
	prefix string // "/admin-xyz"
	now    func() time.Time

	mu    sync.Mutex
	fails map[string][]time.Time
}

// New prepares the login check for a site's admin settings.
func New(a site.Admin) (*Auth, error) {
	if a.Path == "" || a.PasswordHash == "" || a.SessionKey == "" {
		return nil, fmt.Errorf("the admin page isn't set up - run `illion setup`")
	}
	key, err := hex.DecodeString(a.SessionKey)
	if err != nil || len(key) < 16 {
		return nil, fmt.Errorf("site.xml: bad admin sessionKey")
	}
	return &Auth{hash: []byte(a.PasswordHash), key: key, prefix: "/" + strings.Trim(a.Path, "/"),
		now: time.Now, fails: map[string][]time.Time{}}, nil
}

// Prefix is the secret path the admin page is mounted at.
func (a *Auth) Prefix() string { return a.prefix }

// Handler serves the login form and only lets signed-in requests through to
// next. Requests reach next with the secret prefix stripped.
func (a *Auth) Handler(next http.Handler) http.Handler {
	inner := http.StripPrefix(a.prefix, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		w.Header().Set("Referrer-Policy", "no-referrer") // don't leak the secret path
		rest := strings.TrimPrefix(r.URL.Path, a.prefix)
		switch {
		case rest == "":
			http.Redirect(w, r, a.prefix+"/", http.StatusFound)
		case rest == "/login" && r.Method == http.MethodPost:
			a.login(w, r)
		case rest == "/logout" && r.Method == http.MethodPost:
			http.SetCookie(w, a.cookie(r, "", -1))
			http.Redirect(w, r, a.prefix+"/", http.StatusSeeOther)
		case a.signedIn(r):
			inner.ServeHTTP(w, r)
		case strings.Contains(rest, "/api/"):
			http.Error(w, `{"error":"sign in again"}`, http.StatusUnauthorized)
		default:
			a.loginPage(w, "")
		}
	})
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.tooMany(ip) {
		w.WriteHeader(http.StatusTooManyRequests)
		a.loginPage(w, "Too many attempts. Wait 15 minutes and try again.")
		return
	}
	if bcrypt.CompareHashAndPassword(a.hash, []byte(r.FormValue("password"))) != nil {
		a.fail(ip)
		w.WriteHeader(http.StatusUnauthorized)
		a.loginPage(w, "That password isn't right.")
		return
	}
	exp := a.now().Add(sessionLife).Unix()
	http.SetCookie(w, a.cookie(r, strconv.FormatInt(exp, 10)+"."+a.sign(exp), int(sessionLife.Seconds())))
	http.Redirect(w, r, a.prefix+"/", http.StatusSeeOther)
}

func (a *Auth) cookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: value, Path: a.prefix + "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	}
}

func (a *Auth) sign(exp int64) string {
	m := hmac.New(sha256.New, a.key)
	fmt.Fprintf(m, "admin:%d", exp)
	return hex.EncodeToString(m.Sum(nil))
}

func (a *Auth) signedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	expStr, mac, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || a.now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(a.sign(exp)))
}

func (a *Auth) tooMany(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cutoff := a.now().Add(-failWindow)
	recent := a.fails[ip][:0]
	for _, t := range a.fails[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	a.fails[ip] = recent
	return len(recent) >= maxFailures
}

func (a *Auth) fail(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.fails[ip] = append(a.fails[ip], a.now())
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

var loginTmpl = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex"><title>Sign in · illion admin</title>
<style>
 :root{--bg:#f5f5f3;--surface:#fff;--text:#1c1c20;--muted:#6a6a74;--border:#e0e0e5;--accent:#3d5afe;--bad:#c93c3c;color-scheme:light dark}
 @media (prefers-color-scheme:dark){:root{--bg:#111114;--surface:#1b1b20;--text:#efeff3;--muted:#9d9daa;--border:#2d2d35;--accent:#8c9eff;--bad:#ff7a7a}}
 body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--text);font:16px/1.5 system-ui,sans-serif}
 form{background:var(--surface);border:1px solid var(--border);border-radius:14px;padding:28px;width:min(360px,calc(100vw - 32px));display:grid;gap:12px}
 h1{margin:0;font-size:1.2rem} p{margin:0;color:var(--muted);font-size:.9rem} .bad{color:var(--bad)}
 input{font:inherit;padding:10px 12px;border-radius:8px;border:1px solid var(--border);background:var(--bg);color:var(--text)}
 button{font:inherit;font-weight:600;padding:10px;border-radius:8px;border:0;background:var(--accent);color:#fff;cursor:pointer}
</style></head><body>
<form method="post" action="login">
 <h1>Illion admin</h1>
 <p>Enter the password <code>illion setup</code> gave you.</p>
 {{if .}}<p class="bad" role="alert">{{.}}</p>{{end}}
 <input type="password" name="password" autocomplete="current-password" aria-label="Password" autofocus required>
 <button>Sign in</button>
</form></body></html>`))

func (a *Auth) loginPage(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	loginTmpl.Execute(w, msg)
}
