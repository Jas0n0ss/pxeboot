package httpsrv

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const sessionCookie = "pxb_ses"
const sessionTTL = 7 * 24 * time.Hour

// authEnabled reports whether the console asks for a login.
func (s *Server) authEnabled() bool {
	return s.Cfg.Auth.Enabled && s.Cfg.Auth.Password != ""
}

func (s *Server) authKey() []byte {
	sum := sha256.Sum256([]byte("pxeboot-session\x00" + s.Cfg.Auth.Username + "\x00" + s.Cfg.Auth.Password))
	return sum[:]
}

func (s *Server) sessionValue(expiry time.Time) string {
	ts := strconv.FormatInt(expiry.Unix(), 10)
	mac := hmac.New(sha256.New, s.authKey())
	mac.Write([]byte(ts))
	return ts + "." + hex.EncodeToString(mac.Sum(nil))[:32]
}

func (s *Server) sessionValid(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	want := s.sessionValue(time.Unix(exp, 0))
	return hmac.Equal([]byte(want), []byte(c.Value))
}

// publicPXE lists paths a diskless client must reach without credentials.
func publicPXE(path string) bool {
	switch {
	case strings.HasPrefix(path, "/boot/"),
		strings.HasPrefix(path, "/assets/"),
		path == "/wimboot",
		path == "/login",
		path == "/logout",
		path == "/api/progress",
		path == "/healthz":
		return true
	}
	return false
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// wrapAuth keeps PXE traffic open and everything else behind the login when
// auth is enabled. CSRF protection is same-origin checking on writes.
func (s *Server) wrapAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authEnabled() {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			w.WriteHeader(http.StatusForbidden)
			writeJSON(w, map[string]any{"error": "cross-origin write refused"})
			return
		}
		if publicPXE(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if s.sessionValid(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]any{"error": "login required"})
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	})
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if s.sessionValid(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	errBlock := ""
	if r.URL.Query().Get("bad") == "1" {
		errBlock = `<div class="bad">Wrong operator or password.</div>`
	}
	fmt.Fprintf(w, loginHTML, s.Cfg.Title, s.Cfg.Title, r.URL.Query().Get("next"), errBlock)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := r.PostFormValue("username")
	pass := r.PostFormValue("password")
	okUser := subtle.ConstantTimeCompare([]byte(user), []byte(s.Cfg.Auth.Username)) == 1
	okPass := subtle.ConstantTimeCompare([]byte(pass), []byte(s.Cfg.Auth.Password)) == 1
	if !okUser || !okPass {
		s.Audit.Add(auditEntry("anonymous", "login-failed", user, r, ""))
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.PostFormValue("next"))+"&bad=1", http.StatusSeeOther)
		return
	}
	exp := time.Now().Add(sessionTTL)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    s.sessionValue(exp),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  exp,
	})
	s.Audit.Add(auditEntry(user, "login", "", r, ""))
	next := r.PostFormValue("next")
	if next == "" || !strings.HasPrefix(next, "/") {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

const loginHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s · sign in</title>
<style>
:root { color-scheme: dark; }
* { box-sizing: border-box; }
body { margin:0; min-height:100vh; display:grid; place-items:center; background:#0a0b0d; color:#e6e8ec;
  font:14px/1.5 Inter, system-ui, -apple-system, "Helvetica Neue", sans-serif; }
.card { width: min(380px, 92vw); padding: 26px 26px 22px; border-radius: 16px; border: 1px solid #23262c;
  background: linear-gradient(180deg, rgba(22,24,29,.95), rgba(13,14,17,.95)); box-shadow: 0 24px 60px rgba(0,0,0,.55); }
.brand { display:flex; align-items:center; gap:10px; margin-bottom:20px; }
.logo { width:32px; height:32px; border-radius:9px; display:grid; place-items:center; font-weight:700;
  background: linear-gradient(135deg,#22d3ee,#0891b2); color:#04141a; }
.brand b { font-size:14px; letter-spacing:.02em; }
.brand span { display:block; font-size:10px; letter-spacing:.16em; text-transform:uppercase; color:#7c8593; }
label { display:block; font-size:11px; letter-spacing:.08em; text-transform:uppercase; color:#8b94a2; margin:12px 0 6px; }
input { width:100%%; padding:9px 11px; border-radius:9px; border:1px solid #2a2e35; background:#111318; color:#e6e8ec; font:inherit; }
input:focus { outline:none; border-color:#22d3ee; }
button { width:100%%; margin-top:18px; padding:10px; border-radius:10px; border:1px solid #22d3ee;
  background:rgba(34,211,238,.14); color:#a5f3fc; font:inherit; font-weight:600; cursor:pointer; }
button:hover { background:rgba(34,211,238,.22); }
.bad { margin-top:12px; font-size:11.5px; color:#fca5a5; }
.foot { margin-top:16px; font-size:10.5px; color:#6b7280; line-height:1.6; }
</style></head><body>
<form class="card" method="post" action="/login">
  <div class="brand"><div class="logo">P</div><div><b>%s</b><span>control plane</span></div></div>
  <input type="hidden" name="next" value="%s">
  <label for="u">Operator</label>
  <input id="u" name="username" autocomplete="username" autofocus required>
  <label for="p">Password</label>
  <input id="p" name="password" type="password" autocomplete="current-password" required>
  <button type="submit">Sign in</button>
  %s
  <div class="foot">Sessions last 7 days. PXE clients on the network never see this page.</div>
</form></body></html>`
