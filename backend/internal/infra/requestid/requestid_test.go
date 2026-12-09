package requestid

import (
	"context"
	"strings"
	"testing"
)

func TestValid(t *testing.T) {
	for _, id := range []string{"a", "valid_123-ID", strings.Repeat("x", 64)} {
		if !Valid(id) {
			t.Errorf("Valid(%q) = false, want true", id)
		}
	}
	for _, id := range []string{"", "-leading", "unsafe id", "con espacio", strings.Repeat("x", 65)} {
		if Valid(id) {
			t.Errorf("Valid(%q) = true, want false", id)
		}
	}
}

func TestContextRoundTrip(t *testing.T) {
	if got := FromContext(context.Background()); got != "" {
		t.Fatalf("FromContext(background) = %q, want empty", got)
	}
	ctx := With(context.Background(), "audit_123")
	if got := FromContext(ctx); got != "audit_123" {
		t.Fatalf("FromContext = %q, want audit_123", got)
	}
}
