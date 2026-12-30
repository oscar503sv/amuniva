package wompi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/billing"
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

type simulatedTransport func(*http.Request) (*http.Response, error)

func (f simulatedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGatewayContract(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		testGatewayContract(t, 5800*time.Millisecond)
	})
}

func testGatewayContract(t *testing.T, latency time.Duration) {
	c := New(config.Billing{}, "https://app.example.test")
	c.token = "local"
	c.expiry = time.Now().Add(time.Hour)
	const link = `{"idEnlace":10,"nombreEnlace":"ref","urlEnlace":"https://s.wompi.sv/test","estaProductivo":false,"transacciones":[{"idTransaccion":"a"}],"transaccionCompra":{"idTransaccion":"b"}}`
	response := link
	product := "Amuniva Plus - 1 mes"
	calls := 0
	status := 200
	c.http.Transport = simulatedTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if status == 302 && calls > 1 {
			return nil, errors.New("unexpected redirect")
		}
		if r.Method == "POST" {
			deadline, ok := r.Context().Deadline()
			if !ok || time.Until(deadline) < latency {
				t.Error("insufficient creation budget")
			}
			select {
			case <-time.After(latency): // synctest advances virtual time
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			var b struct {
				NombreProducto string
				FormaPago      map[string]bool
				Configuracion  struct{ NotificarTransaccionCliente bool }
			}
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				t.Error(err)
			}
			nequi, present := b.FormaPago["permitePagoNequi"]
			if !present || nequi || !b.Configuracion.NotificarTransaccionCliente || b.NombreProducto != product {
				t.Error("checkout options")
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response)), Header: http.Header{"Location": {"https://unexpected.example.test"}}}, nil
	})
	if _, err := c.Create(t.Context(), "ref", "MONTH", 699, time.Now()); err != nil {
		t.Fatal(err)
	}
	product = "Amuniva Plus - 12 meses"
	if _, err := c.Create(t.Context(), "ref", "YEAR", 5999, time.Now()); err != nil {
		t.Fatal(err)
	}
	response = `{"paginaActual":1,"totalPaginas":1,"cantidadPorPagina":10,"totalDeElementos":1,"resultado":[` + link + `]}`
	if _, err := c.Recover(t.Context(), "ref"); err != nil {
		t.Error(err)
	}
	if _, err := c.Recover(t.Context(), "other"); err == nil {
		t.Error("foreign link")
	}
	response = strings.Replace(response, "false", "true", 1)
	if _, err := c.Recover(t.Context(), "ref"); err == nil {
		t.Error("live link in test")
	}
	response = link + strings.Repeat(" ", 512<<10)
	if err := c.call(t.Context(), "GET", "/check", nil, &struct{}{}); err == nil {
		t.Error("oversized response")
	}
	status = 302
	calls = 0
	if err := c.call(t.Context(), "GET", "/check", nil, &struct{}{}); err == nil || calls != 1 {
		t.Error("redirect followed")
	}
}

func TestVerificationFields(t *testing.T) {
	c := New(config.Billing{}, "https://app.example.test")
	c.token = "local"
	c.expiry = time.Now().Add(time.Hour)
	id := fmt.Sprintf("%08x-0000-4000-8000-%012x", 1, 1)
	id2 := fmt.Sprintf("%08x-0000-4000-8000-%012x", 2, 2)
	var response string
	c.http.Transport = simulatedTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	for _, tc := range []struct {
		approved, real           bool
		result, method           string
		wantApproved, wantMethod bool
	}{
		{false, false, "ExitosaAprobada", "PagoNormal", false, false},
		{true, false, "Denegada", "PagoNormal", false, false},
		{true, true, "ExitosaAprobada", "PagoNormal", true, true},
		{true, false, "ExitosaAprobada", "Other", true, false},
	} {
		response = fmt.Sprintf(`{"esAprobada":%t,"resultadoTransaccion":%q,"esReal":%t,"formaPago":%q,"monto":6.99,"datosAdicionales":{"orden":"own"}}`, tc.approved, tc.result, tc.real, tc.method)
		got, err := c.Lookup(t.Context(), id)
		if err != nil || got.Approved != tc.wantApproved || got.Supported != tc.wantMethod || got.Live != tc.real {
			t.Fatal("wrong verification result")
		}
	}
	response = fmt.Sprintf(`{"nombreEnlace":"ref","idEnlace":8,"urlEnlace":"https://s.wompi.sv/test","estaProductivo":false,"transacciones":[{"idTransaccion":%q}],"transaccionCompra":{"idTransaccion":%q}}`, id, id2)
	if _, err := c.Inspect(t.Context(), "8", "other"); err == nil {
		t.Fatal("foreign link inspected")
	}
	got, err := c.Inspect(t.Context(), "8", "ref")
	if err != nil || len(got.Transactions) != 2 || got.Transactions[0] != id || got.Transactions[1] != id2 {
		t.Fatal("missing transactions")
	}
}

func TestCreateRetryEvidence(t *testing.T) {
	for _, tc := range []struct {
		name            string
		status          int
		connected, safe bool
	}{
		{"dial", 0, false, true}, {"timeout after connect", 0, true, false},
		{"bad request", 400, true, true}, {"expired credentials", 401, true, true},
		{"timeout response", 408, true, false}, {"throttled", 429, true, true},
		{"unavailable", 503, true, false}, {"malformed success", 200, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New(config.Billing{}, "https://app.example.test")
			c.token, c.expiry = "cached", time.Now().Add(time.Hour)
			posts := 0
			c.http.Transport = simulatedTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/connect/token" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"access_token":"fresh","expires_in":3600}`))}, nil
				}
				posts++
				if tc.connected {
					httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{})
				}
				if tc.status == 0 {
					return nil, context.DeadlineExceeded
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("invalid"))}, nil
			})
			_, err := c.Create(t.Context(), "fixture", "MONTH", 699, time.Now())
			if !errors.Is(err, ErrUnavailable) || errors.Is(err, billing.ErrNotSent) != tc.safe {
				t.Fatal("incorrect POST retry classification")
			}
			wantPosts := 1
			if tc.status == http.StatusUnauthorized {
				wantPosts = 2
			}
			if posts != wantPosts {
				t.Fatal("unexpected automatic retry")
			}
		})
	}
}
