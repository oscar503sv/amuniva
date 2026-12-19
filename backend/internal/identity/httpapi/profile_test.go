package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeProfilePatch(t *testing.T) {
	for _, tt := range []struct {
		label, body, invalid string
		hasName, nullName    bool
	}{
		{label: "omitted", body: `{"preferredLocale":"en"}`},
		{label: "explicit null", body: `{"displayName":null}`, hasName: true, nullName: true},
		{label: "name", body: `{"displayName":"Ana"}`, hasName: true},
		{label: "empty", body: `{}`, invalid: "body"},
		{label: "unknown", body: `{"userId":"x"}`, invalid: "body"},
		{label: "duplicate", body: `{"displayName":null,"displayName":"Ana"}`, invalid: "body"},
		{label: "case variant", body: `{"displayName":null,"DisplayName":"Ana"}`, invalid: "body"},
		{label: "wrong type", body: `{"displayName":10}`, invalid: "displayName"},
		{label: "null locale", body: `{"preferredLocale":null}`, invalid: "preferredLocale"},
		{label: "null zone", body: `{"timeZone":null}`, invalid: "timeZone"},
		{label: "trailing JSON", body: `{"displayName":null}{}`, invalid: "body"},
		{label: "lone surrogate", body: `{"displayName":"\uD800"}`, invalid: "body"},
		{label: "reminders disabled", body: `{"remindersEnabled":false}`},
		{label: "null reminders", body: `{"remindersEnabled":null}`, invalid: "remindersEnabled"},
		{label: "duplicate icon", body: `{"avatarIcon":null,"avatarIcon":"owl"}`, invalid: "body"},
		{label: "unknown casing", body: `{"avatarcolor":"sage"}`, invalid: "body"},
		{label: "null week", body: `{"weekStart":null}`, invalid: "weekStart"},
		{label: "null hide", body: `{"hideAmountsByDefault":null}`, invalid: "hideAmountsByDefault"},
		{label: "invalid color type", body: `{"avatarColor":0}`, invalid: "avatarColor"},
		{label: "wrong reminders type", body: `{"remindersEnabled":1}`, invalid: "remindersEnabled"},
	} {
		t.Run(tt.label, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPatch, "/api/v1/me/profile", strings.NewReader(tt.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			decoder := readJSONBody(w, r)
			if decoder == nil {
				if tt.invalid != "body" || w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"fields":["body"]`) {
					t.Fatalf("unexpected rejection: %s", w.Body.String())
				}
				return
			}
			patch, invalid := decodeProfilePatch(decoder)
			if invalid != tt.invalid {
				t.Fatalf("invalid field = %q, want %q", invalid, tt.invalid)
			}
			if invalid == "" && (patch.SetDisplayName != tt.hasName ||
				(patch.DisplayName == nil) != (!tt.hasName || tt.nullName)) {
				t.Fatal("incorrect displayName presence or null value")
			}
		})
	}
}

func TestDecodeAvatarReset(t *testing.T) {
	for _, test := range []struct {
		body string
		set  bool
	}{
		{`{"weekStart":"MONDAY"}`, false},
		{`{"avatarIcon":null,"avatarColor":null}`, true},
	} {
		r := httptest.NewRequest(http.MethodPatch, "/api/v1/me/profile", strings.NewReader(test.body))
		r.Header.Set("Content-Type", "application/json")
		decoder := readJSONBody(httptest.NewRecorder(), r)
		if decoder == nil {
			t.Fatal("expected a JSON decoder")
		}
		patch, invalid := decodeProfilePatch(decoder)
		if invalid != "" || patch.SetAvatarIcon != test.set || patch.SetAvatarColor != test.set ||
			patch.AvatarIcon != nil || patch.AvatarColor != nil {
			t.Fatalf("incorrect avatar reset flags for %s", test.body)
		}
	}
}
