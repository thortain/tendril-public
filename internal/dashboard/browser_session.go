package dashboard

import (
	"net/http"
	"strconv"
	"time"
)

const operatorIdle = time.Hour
const operatorLifetime = 24 * time.Hour

func (s session) valid(now time.Time) bool {
	return now.Before(s.expires) && now.Before(s.idleUntil)
}

// Cookies share a hostname across ports. Separate the local status, standalone
// management and desktop companions even when all three run in one browser.
func (s *Server) cookieName() string { return "tendril_session_" + s.port }

func (s *Server) signInRequired(w http.ResponseWriter) {
	mode := "launcher"
	if s.signIn != nil {
		mode = "oidc"
	}
	reply(w, http.StatusUnauthorized, map[string]string{"error": "Sign in to Tendril.", "sign_in": mode})
}

func (s *Server) sessionReply(w http.ResponseWriter, current session) {
	s.sessionDeadline(w, current)
	reply(w, http.StatusOK, map[string]string{"csrf_token": current.csrf, "operator": current.operator, "operator_scope": current.actor})
}

// The browser can cover cached information at expiry even when disconnected.
// The server independently checks both deadlines on every protected request.
func (s *Server) sessionDeadline(w http.ResponseWriter, current session) {
	until := current.idleUntil
	if current.expires.Before(until) {
		until = current.expires
	}
	w.Header().Set("X-Tendril-Session-Millis", strconv.FormatInt(max(0, until.Sub(s.now()).Milliseconds()), 10))
}

// Called with mu held. Each authentication rotates both the session ID and
// CSRF token. Browser reloads reuse a valid session without extending it.
func (s *Server) issueSession(w http.ResponseWriter, r *http.Request, verified time.Time, name, actor string) (session, bool) {
	if previous, err := r.Cookie(s.cookieName()); err == nil {
		delete(s.sessions, previous.Value)
	}
	if len(s.sessions) >= 128 {
		failure(w, 429, "Too many browser sessions.")
		return session{}, false
	}
	current := session{csrf: secret(), expires: verified.Add(operatorLifetime), idleUntil: s.now().Add(operatorIdle), operator: name, actor: actor}
	if s.localStatus != nil { // Preserve the read-only endpoint tray contract.
		current.expires = verified.Add(8 * time.Hour)
		current.idleUntil = current.expires
	}
	id := secret()
	s.sessions[id] = current
	cookie := &http.Cookie{Name: s.cookieName(), Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if s.localStatus != nil {
		cookie.MaxAge = int((8 * time.Hour).Seconds())
	}
	http.SetCookie(w, cookie)
	return current, true
}

func (s *Server) browserSessionAction(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != "POST" || (r.URL.Path != "/api/session/activity" && r.URL.Path != "/api/session/logout") {
		return false
	}
	cookie, err := r.Cookie(s.cookieName())
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if err != nil {
		s.signInRequired(w)
		return true
	}
	current, ok := s.sessions[cookie.Value]
	if !ok || !current.valid(now) {
		s.signInRequired(w)
		return true
	}
	if r.URL.Path == "/api/session/logout" {
		delete(s.sessions, cookie.Value)
		http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.(*diagnosticResponse).actor = current.actor
	} else if s.localStatus == nil {
		current.idleUntil = now.Add(operatorIdle)
		s.sessions[cookie.Value] = current
		s.sessionDeadline(w, current)
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}
