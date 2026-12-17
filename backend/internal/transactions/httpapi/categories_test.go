package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestCategoryFilter(t *testing.T) {
	for _, tc := range []struct {
		query string
		kind  transactions.CategoryKind
		valid bool
	}{
		{"", "", true},
		{"kind=EXPENSE", transactions.CategoryExpense, true},
		{"kind=INCOME", transactions.CategoryIncome, true},
		{"kind=", "", false},
		{"kind=income", "", false},
		{"kind=INCOME&kind=INCOME", "", false},
		{"kind=%GG", "", false},
	} {
		kind, valid := categoryFilter(tc.query)
		if valid != tc.valid || (valid && kind != tc.kind) {
			t.Errorf("categoryFilter(%q) = %q, %v", tc.query, kind, valid)
		}
	}
}

func TestCategoriesRequireSessionBeforeLookup(t *testing.T) {
	mux := http.NewServeMux()
	RegisterCategories(mux, nil, nil, nil, slog.New(slog.DiscardHandler))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/spaces/invalid/categories?kind=invalid", nil))
	if w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), `"code":"UNAUTHENTICATED"`) {
		t.Fatalf("unexpected response: %d %s", w.Code, w.Body)
	}
}
