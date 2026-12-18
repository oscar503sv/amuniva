package main

import (
	"log/slog"
	"net/http"
	"os"
	"slices"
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

func TestOpenAPIContractMatchesRegisteredRoutes(t *testing.T) {
	mux := &recordingRouter{ServeMux: http.NewServeMux()}
	registerRoutes(mux, config.API{}, slog.New(slog.DiscardHandler), &fakePool{}, time.Now)

	specRoutes := readOpenAPIRoutes(t)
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
}

func readOpenAPIRoutes(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("read api/openapi.yaml: %v", err)
	}
	var document struct {
		OpenAPI string               `yaml:"openapi"`
		Paths   map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("parse api/openapi.yaml: %v", err)
	}
	if !strings.HasPrefix(document.OpenAPI, "3.1.") {
		t.Fatalf("api/openapi.yaml must use OpenAPI 3.1, got %q", document.OpenAPI)
	}
	if len(document.Paths) == 0 {
		t.Fatal("api/openapi.yaml defines no paths")
	}
	operationIds := map[string]string{}
	var routes []string
	for path, node := range document.Paths {
		if !strings.HasPrefix(path, "/") || node.Kind != yaml.MappingNode {
			t.Fatalf("invalid path item %q", path)
		}
		if !strings.HasPrefix(path, "/api/v1/") && !strings.HasPrefix(path, "/health/") {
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
