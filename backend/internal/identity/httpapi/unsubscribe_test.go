package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	formType     = "application/x-www-form-urlencoded"
	oneClickBody = "List-Unsubscribe=One-Click"
)

func TestOneClickBody(t *testing.T) {
	for _, tc := range []struct {
		name, media, body string
		ok                bool
	}{
		{"form", formType, oneClickBody, true},
		{"extra", formType, oneClickBody + "&x=y", false},
		{"repeated", formType, oneClickBody + "&" + oneClickBody, false},
		{"json", "application/json", `{"List-Unsubscribe":"One-Click"}`, false},
		{"wrong value", formType, "List-Unsubscribe=Off", false},
		{"missing boundary", "multipart/form-data", oneClickBody, false},
		{"oversized", formType, oneClickBody + strings.Repeat("&", 4096), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/email/unsubscribe", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.media)
			r.ContentLength = -1
			if oneClick(r) != tc.ok {
				t.Fatal("unexpected form validation result")
			}
		})
	}
	for _, variant := range []string{"valid", "repeated", "file", "oversized"} {
		t.Run("multipart/"+variant, func(t *testing.T) {
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			if variant == "file" {
				part, err := mw.CreateFormFile("List-Unsubscribe", "upload.txt")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := part.Write([]byte("One-Click")); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := mw.WriteField("List-Unsubscribe", "One-Click"); err != nil {
					t.Fatal(err)
				}
				if variant == "repeated" {
					if err := mw.WriteField("List-Unsubscribe", "One-Click"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := mw.Close(); err != nil {
				t.Fatal(err)
			}
			if variant == "oversized" {
				body.WriteString(strings.Repeat("x", 4096))
			}
			r := httptest.NewRequest(http.MethodPost, "/email/unsubscribe", &body)
			r.Header.Set("Content-Type", mw.FormDataContentType())
			r.ContentLength = -1
			if oneClick(r) != (variant == "valid") {
				t.Fatal("unexpected multipart validation result")
			}
		})
	}
}

type unsubscribeRecorder struct{ calls int }

func (s *unsubscribeRecorder) Unsubscribe(context.Context, [32]byte, string) error {
	s.calls++
	return nil
}

func TestUnsubscribeMethodLimits(t *testing.T) {
	mux := http.NewServeMux()
	service := &unsubscribeRecorder{}
	RegisterUnsubscribe(mux, service, [32]byte{1}, nil, slog.New(slog.DiscardHandler))
	send := func(method string, n int, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/email/unsubscribe?token=fixture", strings.NewReader(oneClickBody))
		req.RemoteAddr = fmt.Sprintf("192.0.%d.%d:1234", n/250, n%250+1)
		req.Header.Set("Content-Type", formType)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want || (want == 429 && w.Header().Get("Retry-After") == "") {
			t.Fatalf("%s got %d, want %d", method, w.Code, want)
		}
		return w
	}
	page := send("GET", 0, 200)
	if !strings.Contains(page.Body.String(), `method="post"`) {
		t.Fatal("confirmation form missing")
	}
	send("HEAD", 1, 200)
	for i := 2; i < 1000; i++ {
		send("GET", i, 200)
	}
	send("GET", 1000, 429)
	if service.calls != 0 {
		t.Fatal("scanner changed preferences")
	}
	post := send("POST", 1000, 200)
	if post.Header().Get("Content-Security-Policy") != page.Header().Get("Content-Security-Policy") {
		t.Fatal("missing policy on confirmation response")
	}
	if service.calls != 1 {
		t.Fatal("POST did not dispatch")
	}
	send("PUT", 1000, 405)
	if service.calls != 1 {
		t.Fatal("unsupported method dispatched")
	}
	csp := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "form-action 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Fatal("missing restrictive confirmation policy")
	}
}
