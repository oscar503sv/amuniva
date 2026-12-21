//go:build integration

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
)

func TestOneClickUnsubscribe(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	key := [32]byte{1}
	var logs bytes.Buffer
	h := newServer(config.API{UnsubscribeKey: key, MaxBodyBytes: 8192}, slog.New(slog.NewJSONHandler(&logs, nil)), f.runtime).Handler
	request := func(method, token, content, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/email/unsubscribe?token="+token, strings.NewReader(body))
		req.Header.Set("Content-Type", content)
		req.Header.Set("Cookie", "__Host-amuniva_session="+b.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || (status == 429 && w.Header().Get("Retry-After") == "") {
			t.Fatalf("unexpected response %d", w.Code)
		}
		return w.Body.String()
	}
	const form = "application/x-www-form-urlencoded"
	const click = "List-Unsubscribe=One-Click"
	var id pgtype.UUID
	if err := id.Scan(a.user); err != nil {
		t.Fatal(err)
	}
	token, err := email.UnsubscribeToken(key, id, email.Notification)
	if err != nil {
		t.Fatal(err)
	}
	check := func(user string, household, marketing bool) {
		t.Helper()
		var hh, m bool
		if err := f.runtime.QueryRow(t.Context(), `SELECT household_emails,marketing_emails FROM amuniva.users WHERE id=$1`, user).Scan(&hh, &m); err != nil || hh != household || m != marketing {
			t.Fatalf("incorrect preferences: %v", err)
		}
	}
	f.check(f.send("PATCH", "/api/v1/me/profile", a.token, "", `{"marketingEmails":true}`), 200, "")
	if !strings.Contains(request("GET", token, "", "", 200), `method="post"`) {
		t.Fatal("missing confirmation")
	}
	request("POST", token, form, click+"&"+click, 400)
	request("POST", token, "application/json", click, 400)
	request("POST", token, form, "List-Unsubscribe=wrong", 400)
	request("POST", token, form, strings.Repeat("x", 4097), 400)
	bad := request("POST", strings.Replace(token, "notification", "marketing", 1), form, click, 200)
	request("POST", strings.Replace(token, a.user, b.user, 1), form, click, 200)
	check(a.user, true, true)
	for range 2 {
		if request("POST", token, form, click, 200) != bad {
			t.Fatal("token validity disclosed")
		}
	}
	check(a.user, false, true)
	check(b.user, true, false)
	marketing, err := email.UnsubscribeToken(key, id, email.Marketing)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("List-Unsubscribe", "One-Click"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		request("POST", marketing, mw.FormDataContentType(), body.String(), 200)
	}
	check(a.user, false, false)
	var count int
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.marketing_consent_events WHERE user_id=$1 AND NOT granted AND source='unsubscribe'`, a.user).Scan(&count); err != nil || count != 1 {
		t.Fatal("withdrawal must be idempotent")
	}
	unknown, err := email.UnsubscribeToken(key, pgtype.UUID{Valid: true, Bytes: [16]byte{1}}, email.Notification)
	if err != nil || request("POST", unknown, form, click, 200) != bad {
		t.Fatal("account existence disclosed")
	}
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), marketing) || strings.Contains(logs.String(), a.user) {
		t.Fatal("unsubscribe data leaked")
	}
	for range 8 {
		request("POST", "bad", form, click, 200)
	}
	request("POST", token, form, click, 429)
}

func TestHouseholdNoticeRecipients(t *testing.T) {
	f := newBudgetFixture(t)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	admin := verifiedInvitationUser(t, f, "", true)
	address := "notify-" + strings.ToLower(rand.Text()) + "@example.test"
	member := verifiedInvitationUser(t, f, address, true)
	muted := verifiedInvitationUser(t, f, "", true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, muted.user, "MEMBER")
	f.exec(`UPDATE amuniva.users SET household_emails=false WHERE id=$1`, muted.user)
	f.exec(`UPDATE amuniva.users SET display_name='Alex' WHERE id=$1`, member.user)
	check := func(action string) {
		t.Helper()
		var count int
		var personal, peer string
		err := f.owner.QueryRow(t.Context(), `SELECT count(*),min(e.event_id::text) FILTER(WHERE payload->>'recipient_id'=$1),
 min(e.event_id::text) FILTER(WHERE payload->>'recipient_id'=$2)
 FROM amuniva.outbox_events e JOIN amuniva.space_membership_events m ON m.notice_id=(payload->>'notice_id')::uuid
 WHERE e.aggregate_public_id=$3 AND m.user_id::text=$1 AND m.event_type=$4 AND e.event_type='household.membership.notice'`, member.user, admin.user, home.ID, action).Scan(&count, &personal, &peer)
		if err != nil || count != 2 {
			t.Fatalf("%s recipients %d: %v", action, count, err)
		}
		allowed := func(event, space string, self, expected bool) {
			t.Helper()
			var ok bool
			if err := worker.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM amuniva.household_email($1,$2) WHERE household_name='Casa' AND member_name='Alex' AND personal=$3 AND action=$4 AND enabled)`, event, space, self, action).Scan(&ok); err != nil || ok != expected {
				t.Fatalf("delivery authorization %s: %v", action, err)
			}
		}
		allowed(personal, home.ID, true, false)
		f.exec(`UPDATE amuniva.outbox_events SET claim_token=uuidv7(),claimed_until=now()+interval '5 minutes' WHERE event_id IN ($1,$2)`, personal, peer)
		allowed(personal, home.ID, true, true)
		allowed(peer, home.ID, false, true)
		allowed(peer, member.space, false, false)
		f.exec(`UPDATE amuniva.users SET household_emails=false WHERE id=$1`, admin.user)
		allowed(peer, home.ID, false, false)
		f.exec(`UPDATE amuniva.users SET household_emails=true WHERE id=$1`, admin.user)
	}
	accept := func() {
		token := newInvitationToken()
		hash := sha256.Sum256([]byte(token))
		insertAgedInvitation(t, f, home.ID, admin.user, address, "2 minutes", "7 days", hash[:])
		body := fmt.Sprintf(`{"token":%q}`, token)
		f.check(f.send("POST", "/api/v1/household-invitations/accept", member.token, "", body), 204, "")
		f.check(f.send("POST", "/api/v1/household-invitations/accept", member.token, "", body), 404, "NOT_FOUND")
	}
	accept()
	check("JOINED")
	root := "/api/v1/spaces/" + home.ID
	f.check(f.send("DELETE", root+"/membership", member.token, "", ""), 204, "")
	check("LEFT")
	accept()
	check("REJOINED")
	f.check(f.send("DELETE", root+"/members/"+member.user, admin.token, "", ""), 204, "")
	check("REMOVED")
}
