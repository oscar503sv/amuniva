package wompi

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

func TestAmountsAndHosts(t *testing.T) {
	for text, want := range map[string]int64{"0": 0, "0.1": 10, "6.9900": 699, "59.99": 5999, "92233720368547758.07": math.MaxInt64} {
		if n, err := Minor(text); err != nil || n != want {
			t.Errorf("parse %s", text)
		}
	}
	for _, bad := range []string{"", "-.1", "-1", "1.", "1.001", "1e1", " NaN", "+9", "01", "92233720368547758.08", "100000000000000000"} {
		if _, err := Minor(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	c := New(config.Billing{}, "")
	for _, bad := range []string{"http://s.wompi.sv/x", "https://s.wompi.sv.evil.test/x", "https://s.wompi.sv@evil.test/x", "https://evil.test@s.wompi.sv/x", "https://s.wompi.sv:8443/x", "https://s.wompi.sv\\@evil.test/x"} {
		if c.ValidURL(bad) {
			t.Error("untrusted host")
		}
	}
}

func TestGateway(t *testing.T) {
	for _, status := range []int{401, 429, 500, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var tokens, posts int
			mux := http.NewServeMux()
			mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
				tokens++
				if r.FormValue("grant_type") != "client_credentials" || r.FormValue("audience") != "wompi_api" {
					t.Error("oauth request")
				}
				_, _ = w.Write([]byte(`{"access_token":"opaque","expires_in":3600}`))
			})
			mux.HandleFunc("POST /EnlacePago", func(w http.ResponseWriter, r *http.Request) {
				posts++
				var body struct {
					Monto     json.RawMessage
					FormaPago map[string]bool
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || string(body.Monto) != "59.99" || !body.FormaPago["permitirTarjetaCreditoDebido"] {
					t.Error("checkout request")
				}
				if posts == 1 {
					w.WriteHeader(status)
					return
				}
				_, _ = w.Write([]byte(`{"idEnlace":1,"urlEnlace":"https://pagos.wompi.sv/fixture","estaProductivo":false}`))
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			client := New(config.Billing{}, "https://app.example.test")
			client.api, client.identity = srv.URL, srv.URL+"/token"
			_, err := client.Create(t.Context(), "fixture", "YEAR", 5999, time.Now())
			if status == 401 {
				if err != nil || tokens != 2 || posts != 2 {
					t.Fatal("token was not renewed")
				}
				client.expiry = time.Time{}
				_, err = client.Create(t.Context(), "fixture", "YEAR", 5999, time.Now())
				if err != nil || tokens != 3 {
					t.Fatal("expired token reused")
				}
			} else if !errors.Is(err, ErrUnavailable) || posts != 1 {
				t.Error("unsafe POST retry")
			}
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Minute))
			defer cancel()
			if _, err = client.Create(ctx, "fixture", "MONTH", 699, time.Now()); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), srv.URL) {
				t.Error("timeout")
			}
		})
	}
}
