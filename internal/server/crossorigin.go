package server

import (
	"net/http"
	"net/url"
	"strings"
)

// blockCrossOrigin refuses state-changing requests that a browser sends from a
// page on another origin. The session cookie is SameSite=Strict, but a sibling
// subdomain counts as the same site, so the browser attaches it there too.
//
// GET, HEAD and OPTIONS pass, as do requests with neither Sec-Fetch-Site nor
// Origin, which do not come from a current browser. /ws is a GET and checks its
// own Origin.
func (s *Server) blockCrossOrigin(next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := protection.Check(r); err != nil && !s.trustedCrossOrigin(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request refused; to allow this origin, add it to JAMMY_ALLOWED_ORIGINS"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) trustedCrossOrigin(r *http.Request) bool {
	// A page cannot set Authorization on a request to another origin unless a
	// CORS preflight allows it, and Jammy allows none, so an API key was sent
	// on purpose.
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return true
	}
	u, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && u.Host != "" && s.listedOrigin(u)
}
