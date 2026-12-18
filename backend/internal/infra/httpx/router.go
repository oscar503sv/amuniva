package httpx

import "net/http"

// Router is the subset of http.ServeMux used by route registration, so tests
// can record patterns while still registering them on a real ServeMux.
type Router interface {
	Handle(pattern string, handler http.Handler)
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}
