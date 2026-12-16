package api

import (
	"net"
	"net/http"
	"net/url"
)

// localOnly answers only this machine's own clients and pages. The API has no
// login and serves a shell, and a loopback listener alone does not protect it:
// any website open in the user's browser can still reach localhost, either
// cross-site (its Origin gives it away) or through a hostname of its own that
// resolves to 127.0.0.1 (its Host does).
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost((&url.URL{Host: r.Host}).Hostname()) {
			jsonErr(w, http.StatusForbidden, "stratus answers only on localhost")
			return
		}
		// Hooks, MCP and other non-browser clients send no Origin.
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !isLoopbackHost(u.Hostname()) {
				jsonErr(w, http.StatusForbidden, "stratus refuses requests from other sites")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
