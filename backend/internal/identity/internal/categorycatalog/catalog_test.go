package categorycatalog

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestDefaultCatalog(t *testing.T) {
	migration, err := os.ReadFile("../../../../db/migrations/00014_backfill_default_categories.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"es", "en"} {
		names := make(map[string]bool)
		counts := make(map[Kind]int)
		for _, category := range Defaults {
			name := category.Name(locale)
			key := string(category.Kind) + ":" + strings.ToLower(name)
			if name == "" || names[key] {
				t.Fatalf("empty or duplicate category for %s: %q", locale, key)
			}
			names[key] = true
			counts[category.Kind]++
			tuple := fmt.Sprintf("('%s', '%s', '%s')", category.Kind, category.ES, category.EN)
			if !strings.Contains(string(migration), tuple) {
				t.Fatalf("missing migration snapshot row: %s", tuple)
			}
		}
		if counts[Expense] != 10 || counts[Income] != 4 || len(counts) != 2 {
			t.Fatalf("unexpected catalog counts for %s: %v", locale, counts)
		}
	}
}
