package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBilling(t *testing.T) {
	env := map[string]string{}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if b, err := LoadBilling(lookup, ""); err != nil || b.Enabled {
		t.Fatal("default billing")
	}
	invalid := func() {
		t.Helper()
		if _, err := LoadBilling(lookup, "https://web.test"); err == nil {
			t.Fatal("expected invalid configuration")
		}
	}
	env["BILLING_ENABLED"] = "true"
	invalid()
	env["PLAN_LIMITS_ENFORCED"] = "true"
	invalid()
	env["WOMPI_MODE"] = "test"
	invalid()
	for _, k := range []string{"WOMPI_CLIENT_ID_FILE", "WOMPI_SECRET_FILE"} {
		env[k] = filepath.Join(t.TempDir(), "test")
		if err := os.WriteFile(env[k], []byte("test-value"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := LoadBilling(lookup, "https://web.test"); err != nil || b.Live || !b.Enabled {
		t.Fatal(err)
	}
	if _, err := LoadBilling(lookup, "http://localhost:24732"); err == nil {
		t.Fatal("insecure staging origin")
	}
	env["APP_ENV"] = "development"
	if _, err := LoadBilling(lookup, "http://localhost:24732"); err != nil {
		t.Fatal(err)
	}
	env["WOMPI_MODE"] = "production"
	if _, err := LoadBilling(lookup, "http://localhost:24732"); err == nil {
		t.Fatal("production without TLS")
	}
	env["WOMPI_SIMULATOR"] = "true"
	invalid()
	env["APP_ENV"] = "development"
	if _, err := LoadBilling(lookup, "http://localhost:24732"); err == nil {
		t.Fatal("production simulator")
	}
	env["WOMPI_SIMULATOR"] = "false"
	env["PLAN_LIMITS_ENFORCED"] = "false"
	invalid()
}
