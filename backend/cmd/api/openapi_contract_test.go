package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"gopkg.in/yaml.v3"
)

type recordingRouter struct {
	*http.ServeMux
	patterns []string
}

func (r *recordingRouter) Handle(pattern string, handler http.Handler) {
	r.patterns = append(r.patterns, pattern)
	r.ServeMux.Handle(pattern, handler)
}

func (r *recordingRouter) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
	r.ServeMux.HandleFunc(pattern, handler)
}

func contractConfig() config.API {
	return config.API{
		Addr:                         "127.0.0.1:8080",
		ConsoleOrigin:                "https://console.amuniva.test",
		AllowedOrigin:                "https://app.amuniva.test",
		ReadHeaderTimeout:            5 * time.Second,
		ReadTimeout:                  15 * time.Second,
		WriteTimeout:                 30 * time.Second,
		IdleTimeout:                  60 * time.Second,
		ShutdownTimeout:              10 * time.Second,
		DBConnectTimeout:             5 * time.Second,
		ReadyTimeout:                 time.Second,
		RegisterMinDuration:          250 * time.Millisecond,
		RegisterGlobalLimit:          100,
		PasswordResetGlobalLimit:     100,
		EmailVerificationGlobalLimit: 100,
		MaxBodyBytes:                 1 << 20,
	}
}

func registeredRouter() *recordingRouter {
	cfg := contractConfig()
	mux := &recordingRouter{ServeMux: http.NewServeMux()}
	registerRoutes(mux, cfg, slog.New(slog.DiscardHandler), &fakePool{}, time.Now)
	return mux
}

func TestOpenAPIContractMatchesRegisteredRoutes(t *testing.T) {
	mux := registeredRouter()
	for _, pattern := range mux.patterns {
		requireNoTailWildcard(t, "registered route", pattern)
	}

	document := readOpenAPI(t)
	specRoutes := document.routes(t)
	actual := slices.Clone(mux.patterns)
	slices.Sort(actual)
	slices.Sort(specRoutes)

	if !slices.Equal(actual, specRoutes) {
		var missing, extra []string
		for _, route := range actual {
			if !slices.Contains(specRoutes, route) {
				missing = append(missing, route)
			}
		}
		for _, route := range specRoutes {
			if !slices.Contains(actual, route) {
				extra = append(extra, route)
			}
		}
		t.Fatalf("api/openapi.yaml is out of sync with registered routes\nregistered but missing in spec: %v\ndocumented but not registered: %v", missing, extra)
	}

	handler := newServer(contractConfig(), slog.New(slog.DiscardHandler), &fakePool{
		ping: func(context.Context) error { return nil },
	}).Handler
	parameter := regexp.MustCompile(`\{[^}]+\}`)
	for _, route := range specRoutes {
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			item := document.Paths[path]
			operation := yamlChild(&item, strings.ToLower(method))
			responses := yamlChild(operation, "responses")
			if !document.declaresNoStore(t, path, responses) {
				return
			}

			// Exercise the real HTTP stack without credentials or database writes.
			req := httptest.NewRequest(method, parameter.ReplaceAllString(path, privacyMissingID), nil)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			if strings.HasPrefix(path, "/console/") {
				req.Host = "console.amuniva.test"
				req.Header.Set("Origin", "https://console.amuniva.test")
			}
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			res := rec.Result()
			_ = res.Body.Close()
			if res.StatusCode >= 500 || yamlChild(responses, strconv.Itoa(res.StatusCode)) == nil {
				t.Fatalf("unexpected HTTP %d", res.StatusCode)
			}
			if got := res.Header.Values("Cache-Control"); !slices.Equal(got, []string{"no-store"}) {
				t.Errorf("HTTP %d: Cache-Control = %q, want no-store", res.StatusCode, got)
			}
		})
	}
}

func (document openAPIDocument) declaresNoStore(t *testing.T, path string, responses *yaml.Node) bool {
	t.Helper()
	if responses == nil || responses.Kind != yaml.MappingNode || len(responses.Content) == 0 {
		t.Fatal("missing responses")
	}
	declared := false
	for i := 0; i < len(responses.Content); i += 2 {
		response := responses.Content[i+1]
		if ref := yamlScalar(response, "$ref"); ref != "" {
			response = yamlChild(&document.Components.Responses, strings.TrimPrefix(ref, "#/components/responses/"))
			if response == nil {
				t.Fatalf("unresolved response %s", ref)
			}
		}
		header := yamlChild(yamlChild(response, "headers"), "Cache-Control")
		if header != nil && yamlScalar(header, "$ref") == "#/components/headers/CacheControlNoStore" {
			declared = true
		} else if strings.HasPrefix(path, "/api/v1/") || strings.HasPrefix(path, "/console/api/v1/") {
			t.Errorf("response %s must declare CacheControlNoStore", responses.Content[i].Value)
		}
	}
	return declared
}

// requireNoTailWildcard keeps the contract limited to named single-segment
// wildcards ({spaceId}, {accountId}, ...). Catch-all patterns ({x...}) and
// end-of-path anchors ({$}) cannot be expressed portably in OpenAPI path items.
func requireNoTailWildcard(t *testing.T, source, pattern string) {
	t.Helper()
	if segment, found := tailWildcard(pattern); found {
		t.Fatalf("%s %q uses a tail wildcard (%s); only named single-segment wildcards like {id} are allowed", source, pattern, segment)
	}
}

func tailWildcard(pattern string) (string, bool) {
	for _, segment := range strings.Split(pattern, "/") {
		if !strings.HasPrefix(segment, "{") || !strings.HasSuffix(segment, "}") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(segment, "{"), "}")
		if name == "$" || strings.HasSuffix(name, "...") {
			return segment, true
		}
	}
	return "", false
}

func TestTailWildcardRejectsCatchAllAndAnchor(t *testing.T) {
	for _, pattern := range []string{
		"GET /api/v1/files/{path...}",
		"GET /api/v1/files/{$}",
		"/api/v1/files/{path...}",
		"/api/v1/files/{$}",
	} {
		if segment, found := tailWildcard(pattern); !found {
			t.Errorf("pattern %q was not rejected", pattern)
		} else if segment == "" {
			t.Errorf("pattern %q produced an empty wildcard segment", pattern)
		}
	}
	for _, pattern := range []string{"GET /api/v1/spaces/{spaceId}", "/api/v1/spaces/{spaceId}/accounts/{accountId}"} {
		if _, found := tailWildcard(pattern); found {
			t.Errorf("valid pattern %q was rejected", pattern)
		}
	}
}

type openAPIDocument struct {
	OpenAPI    string               `yaml:"openapi"`
	Paths      map[string]yaml.Node `yaml:"paths"`
	Components struct {
		Responses yaml.Node `yaml:"responses"`
	} `yaml:"components"`
}

func readOpenAPI(t testing.TB) openAPIDocument {
	t.Helper()
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("read api/openapi.yaml: %v", err)
	}
	var document openAPIDocument
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("parse api/openapi.yaml: %v", err)
	}
	if !strings.HasPrefix(document.OpenAPI, "3.1.") {
		t.Fatalf("api/openapi.yaml must use OpenAPI 3.1, got %q", document.OpenAPI)
	}
	if len(document.Paths) == 0 {
		t.Fatal("api/openapi.yaml defines no paths")
	}
	return document
}

func readOpenAPIRoutes(t *testing.T) []string {
	t.Helper()
	return readOpenAPI(t).routes(t)
}

func (document openAPIDocument) routes(t *testing.T) []string {
	t.Helper()
	operationIds := map[string]string{}
	var routes []string
	for path, node := range document.Paths {
		requireNoTailWildcard(t, "OpenAPI path", path)
		if !strings.HasPrefix(path, "/") || node.Kind != yaml.MappingNode {
			t.Fatalf("invalid path item %q", path)
		}
		if !strings.HasPrefix(path, "/api/v1/") && !strings.HasPrefix(path, "/console/api/v1/") && !strings.HasPrefix(path, "/health/") && path != "/email/unsubscribe" && path != "/monitoring/admit" {
			t.Fatalf("unexpected path prefix %q", path)
		}
		methods := 0
		for i := 0; i+1 < len(node.Content); i += 2 {
			method := strings.ToUpper(node.Content[i].Value)
			switch method {
			case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
				http.MethodDelete, http.MethodHead, http.MethodOptions, http.MethodTrace:
			default:
				continue
			}
			methods++
			operation := node.Content[i+1]
			route := method + " " + path
			scope, ok := routeScope(route)
			if !ok || operationUsesSession(operation) != (scope != publicRoute && scope != consoleRoute) || operationUsesCookie(operation, "consoleCookie") != (scope == consoleRoute) {
				t.Errorf("%s: missing privacy classification or inconsistent sessionCookie security", route)
			}
			operationId := yamlScalar(operation, "operationId")
			if operationId == "" {
				t.Fatalf("%s %s has no operationId", method, path)
			}
			if previous, duplicate := operationIds[operationId]; duplicate {
				t.Fatalf("operationId %q duplicated by %s and %s %s", operationId, previous, method, path)
			}
			operationIds[operationId] = method + " " + path
			routes = append(routes, method+" "+path)
		}
		if methods == 0 {
			t.Fatalf("path %q defines no operations", path)
		}
	}
	return routes
}

func yamlScalar(node *yaml.Node, key string) string {
	if node.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1].Value
		}
	}
	return ""
}

type openAPISessionMutation struct {
	Method string
	Path   string
}

func yamlChild(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func operationUsesSession(operation *yaml.Node) bool {
	return operationUsesCookie(operation, "sessionCookie")
}

func operationUsesCookie(operation *yaml.Node, cookie string) bool {
	security := yamlChild(operation, "security")
	if security == nil || security.Kind != yaml.SequenceNode {
		return false
	}
	for _, entry := range security.Content {
		if yamlChild(entry, cookie) != nil {
			return true
		}
	}
	return false
}

// readOpenAPISessionMutations returns every POST/PUT/PATCH/DELETE operation
// that requires the session cookie and verifies it declares 429 when asked.
func readOpenAPISessionMutations(t testing.TB, requireRateLimit bool) []openAPISessionMutation {
	t.Helper()
	document := readOpenAPI(t)
	var routes []openAPISessionMutation
	var missing []string
	for path, pathItem := range document.Paths {
		if pathItem.Kind != yaml.MappingNode {
			t.Fatalf("invalid path item %q", path)
		}
		for i := 0; i+1 < len(pathItem.Content); i += 2 {
			method := strings.ToLower(pathItem.Content[i].Value)
			switch method {
			case "post", "put", "patch", "delete":
			default:
				continue
			}
			operation := pathItem.Content[i+1]
			if !operationUsesSession(operation) {
				continue
			}
			routes = append(routes, openAPISessionMutation{Method: strings.ToUpper(method), Path: path})
			responses := yamlChild(operation, "responses")
			if requireRateLimit && yamlChild(responses, "429") == nil {
				missing = append(missing, strings.ToUpper(method)+" "+path)
			}
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		t.Fatalf("authenticated mutations without 429 in api/openapi.yaml: %v", missing)
	}
	slices.SortFunc(routes, func(a, b openAPISessionMutation) int {
		if a.Path == b.Path {
			return strings.Compare(a.Method, b.Method)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return routes
}

func TestAuthenticatedMutationsDeclareRateLimit(t *testing.T) {
	routes := readOpenAPISessionMutations(t, true)
	if len(routes) == 0 {
		t.Fatal("expected authenticated mutation routes in the contract")
	}
}
