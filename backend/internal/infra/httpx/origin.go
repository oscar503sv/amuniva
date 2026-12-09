package httpx

import "net/http"

// RequireSameOrigin protects unsafe requests using browser fetch metadata
// or an exact match against the configured Origin.
func RequireSameOrigin(origin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			next.ServeHTTP(w, r)
			return
		}
		sites := r.Header.Values("Sec-Fetch-Site")
		origins := r.Header.Values("Origin")
		if (len(sites) == 1 && (sites[0] == "same-origin" || sites[0] == "none")) ||
			(origin != "" && len(origins) == 1 && origins[0] == origin) {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "Origen no permitido.")
	})
}
