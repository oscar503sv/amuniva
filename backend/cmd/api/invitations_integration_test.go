//go:build integration

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

func newInvitationToken() string {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func verifiedInvitationUser(t *testing.T, f budgetFixture, email string, verified bool) budgetUser {
	t.Helper()
	if email == "" {
		email = "invite-" + strings.ToLower(rand.Text()) + "@example.test"
	}
	sessions := identity.New(f.runtime, 0)
	const password = "invitation-long-test-passphrase"
	if err := sessions.Register(t.Context(), email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	session, err := sessions.Login(t.Context(), email, password)
	if err != nil {
		t.Fatal(err)
	}
	result := budgetUser{token: session.Token}
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT u.id::text, s.id::text FROM amuniva.users AS u
		JOIN amuniva.spaces AS s ON s.personal_owner_user_id = u.id WHERE u.email = $1`, email).
		Scan(&result.user, &result.space); err != nil {
		t.Fatal(err)
	}
	f.exec("UPDATE amuniva.users SET time_zone = 'America/El_Salvador' WHERE id = $1", result.user)
	if verified {
		f.exec("UPDATE amuniva.users SET email_verified_at = now() WHERE id = $1", result.user)
	}
	return result
}

func issueInvitationToken(t *testing.T, owner, worker *pgxpool.Pool, invitationID, token string) {
	t.Helper()
	hash := sha256.Sum256([]byte(token))
	var eventID string
	if err := owner.QueryRow(t.Context(), `
		UPDATE amuniva.outbox_events
		SET claim_token = uuidv7(), claimed_until = now() + interval '5 minutes'
		WHERE event_id = (
			SELECT event_id FROM amuniva.outbox_events
			WHERE event_type = 'household.invitation.requested'
			  AND aggregate_type = 'household_invitation'
			  AND aggregate_public_id = $1
			  AND processed_at IS NULL AND dead_at IS NULL
			ORDER BY id DESC LIMIT 1
		)
		RETURNING event_id::text`, invitationID).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	var recipient string
	var shouldSend bool
	if err := worker.QueryRow(t.Context(), `
		SELECT coalesce(recipient, ''), should_send
		FROM amuniva.issue_household_invitation($1, $2, $3)`,
		eventID, invitationID, hash[:]).Scan(&recipient, &shouldSend); err != nil {
		t.Fatal(err)
	}
	if !shouldSend || recipient == "" {
		t.Fatalf("invitation token issuance skipped: recipient=%q", recipient)
	}
}

func invitationPath(homeID string) string {
	return "/api/v1/spaces/" + homeID + "/invitations"
}

func createInvitationFixture(t *testing.T, f budgetFixture, admin budgetUser, homeID, key, email string) map[string]any {
	t.Helper()
	w := f.send("POST", invitationPath(homeID), admin.token, key, fmt.Sprintf(`{"email":%q}`, email))
	f.check(w, 201, "")
	return decodeBudgetFixture[map[string]any](t, w)
}

func inviteAndIssue(t *testing.T, f budgetFixture, worker *pgxpool.Pool, admin budgetUser, homeID, key, email string) (string, string) {
	t.Helper()
	row := createInvitationFixture(t, f, admin, homeID, key, email)
	id, _ := row["id"].(string)
	token := newInvitationToken()
	issueInvitationToken(t, f.owner, worker, id, token)
	return id, token
}

func insertAgedInvitation(t *testing.T, f budgetFixture, homeID, actorID, email, createdAgo, expiresAfter string, tokenHash []byte) string {
	t.Helper()
	var id string
	if err := f.owner.QueryRow(t.Context(), `
		INSERT INTO amuniva.household_invitations
			(household_space_id, email, invited_by_user_id, token_hash, created_at, expires_at)
		VALUES ($1, $2, $3, $4, now() - $5::interval, now() - $5::interval + $6::interval)
		RETURNING id::text`, homeID, email, actorID, tokenHash, createdAgo, expiresAfter).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHouseholdInvitationTokenAndAcceptance(t *testing.T) {
	f := newBudgetFixture(t)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	admin := verifiedInvitationUser(t, f, "", true)
	f.exec("UPDATE amuniva.users SET display_name = 'Alex Admin' WHERE id = $1", admin.user)
	inviteeEmail := "invited-" + strings.ToLower(rand.Text()) + "@example.test"
	invitee := verifiedInvitationUser(t, f, inviteeEmail, true)
	other := verifiedInvitationUser(t, f, "", true)
	member := verifiedInvitationUser(t, f, "", true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa Invitaciones"}`)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")

	// Goal text is rejected and keyless requests fail before creating state.
	f.check(f.send("POST", invitationPath(home.ID), admin.token, "", `{"email":"a@example.test"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", invitationPath(home.ID), admin.token, "bad-email", `{"email":"not-an-email"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", invitationPath(home.ID), member.token, "member-invite", `{"email":"b@example.test"}`), 403, "FORBIDDEN")
	f.check(f.send("GET", invitationPath(home.ID), member.token, "", ""), 403, "FORBIDDEN")
	f.check(f.send("POST", invitationPath(home.ID), other.token, "other-invite", `{"email":"b@example.test"}`), 404, "NOT_FOUND")
	f.check(f.send("GET", invitationPath(home.ID), other.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("POST", "/api/v1/spaces/"+other.space+"/invitations", admin.token, "personal-invite", `{"email":"b@example.test"}`), 404, "NOT_FOUND")

	const inviteKey = "invite-primary"
	invitation := createInvitationFixture(t, f, admin, home.ID, inviteKey, "  "+strings.ToUpper(inviteeEmail)+"  ")
	if invitation["email"] != inviteeEmail || invitation["createdAt"] == nil || invitation["expiresAt"] == nil {
		t.Fatalf("unexpected invitation response: %v", invitation)
	}
	if _, hasToken := invitation["token"]; hasToken {
		t.Fatal("invitation response exposed a token")
	}
	replayed := createInvitationFixture(t, f, admin, home.ID, inviteKey, inviteeEmail)
	if replayed["id"] != invitation["id"] {
		t.Fatalf("idempotent replay changed invitation: %v vs %v", replayed, invitation)
	}
	f.check(f.send("POST", invitationPath(home.ID), admin.token, inviteKey, `{"email":"different@example.test"}`), 409, "IDEMPOTENCY_KEY_REUSED")

	id := invitation["id"].(string)
	var tokenHash []byte
	var status string
	if err := f.owner.QueryRow(t.Context(), `SELECT token_hash, status FROM amuniva.household_invitations WHERE id = $1`, id).
		Scan(&tokenHash, &status); err != nil || tokenHash != nil || status != "PENDING" {
		t.Fatalf("new invitation must not persist a token hash: hash=%v status=%s err=%v", tokenHash, status, err)
	}
	var eventCount int
	var eventPayload, invitationJSON string
	if err := f.owner.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM amuniva.outbox_events WHERE event_type='household.invitation.requested' AND aggregate_public_id=$1),
		       (SELECT payload::text FROM amuniva.outbox_events WHERE event_type='household.invitation.requested' AND aggregate_public_id=$1),
		       (SELECT to_jsonb(i)::text FROM amuniva.household_invitations AS i WHERE i.id=$1)`, id).
		Scan(&eventCount, &eventPayload, &invitationJSON); err != nil || eventCount != 1 {
		t.Fatalf("expected one outbox event, got %d: %v", eventCount, err)
	}
	if eventPayload != fmt.Sprintf(`{"invitation_id": %q}`, id) {
		t.Fatalf("unexpected outbox payload: %s", eventPayload)
	}
	f.check(f.send("POST", "/api/v1/household-invitations/preview", invitee.token, "", `{"token":"bad"}`), 404, "NOT_FOUND")
	// Invitee email differs from the invitation: uniform 404.
	f.check(f.send("POST", "/api/v1/household-invitations/preview", other.token, "", fmt.Sprintf(`{"token":%q}`, newInvitationToken())), 404, "NOT_FOUND")

	token := newInvitationToken()
	issueInvitationToken(t, f.owner, worker, id, token)
	hash := sha256.Sum256([]byte(token))
	if err := f.owner.QueryRow(t.Context(), `SELECT token_hash FROM amuniva.household_invitations WHERE id=$1`, id).Scan(&tokenHash); err != nil || !bytes.Equal(tokenHash, hash[:]) {
		t.Fatalf("stored token hash does not match worker token: %v", err)
	}
	var rowBlob, outboxBlob string
	if err := f.owner.QueryRow(t.Context(), `
		SELECT (SELECT to_jsonb(i)::text FROM amuniva.household_invitations AS i WHERE i.id=$1),
		       coalesce((SELECT string_agg(to_jsonb(e)::text, '') FROM amuniva.outbox_events AS e WHERE e.aggregate_public_id=$1), '')`, id).
		Scan(&rowBlob, &outboxBlob); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rowBlob, token) || strings.Contains(outboxBlob, token) || strings.Contains(outboxBlob, inviteeEmail) {
		t.Fatal("plaintext token or email leaked into persisted invitation rows")
	}
	if inv := invitationJSON; strings.Contains(inv, token) {
		t.Fatal("plaintext token leaked into invitation row")
	}

	preview := f.send("POST", "/api/v1/household-invitations/preview", invitee.token, "", fmt.Sprintf(`{"token":%q}`, token))
	f.check(preview, 200, "")
	view := decodeBudgetFixture[map[string]any](t, preview)
	if view["householdName"] != "Casa Invitaciones" || view["inviterName"] != "Alex Admin" {
		t.Fatalf("unexpected preview: %v", view)
	}
	f.check(f.send("POST", "/api/v1/household-invitations/preview", other.token, "", fmt.Sprintf(`{"token":%q}`, token)), 404, "NOT_FOUND")
	list := f.send("GET", "/api/v1/household-invitations", invitee.token, "", "")
	f.check(list, 200, "")
	items := decodeBudgetFixture[[]map[string]any](t, list)
	if len(items) != 1 || items[0]["id"] != id || items[0]["householdName"] != "Casa Invitaciones" {
		t.Fatalf("unexpected invitee list: %v", items)
	}
	adminList := f.send("GET", invitationPath(home.ID), admin.token, "", "")
	f.check(adminList, 200, "")
	adminItems := decodeBudgetFixture[[]map[string]any](t, adminList)
	if len(adminItems) != 1 || adminItems[0]["email"] != inviteeEmail {
		t.Fatalf("unexpected admin list: %v", adminItems)
	}

	accept := f.send("POST", "/api/v1/household-invitations/accept", invitee.token, "", fmt.Sprintf(`{"token":%q}`, token))
	f.check(accept, 204, "")
	// A used token behaves exactly like an invalid token.
	invalid := f.send("POST", "/api/v1/household-invitations/accept", invitee.token, "", fmt.Sprintf(`{"token":%q}`, token))
	invalidToken := f.send("POST", "/api/v1/household-invitations/accept", invitee.token, "", fmt.Sprintf(`{"token":%q}`, newInvitationToken()))
	f.check(invalid, 404, "NOT_FOUND")
	if invalid.Body.String() != invalidToken.Body.String() {
		t.Fatal("used token response differs from invalid token response")
	}
	var membershipRole, membershipStatus string
	var events int
	if err := f.owner.QueryRow(t.Context(), `
		SELECT m.role, m.status,
		       (SELECT count(*) FROM amuniva.space_membership_events AS e
		        WHERE e.space_id=$1 AND e.user_id=$2 AND e.event_type='JOINED')
		FROM amuniva.space_memberships AS m
		WHERE m.space_id=$1 AND m.space_kind='HOUSEHOLD' AND m.user_id=$2`, home.ID, invitee.user).
		Scan(&membershipRole, &membershipStatus, &events); err != nil || membershipRole != "MEMBER" || membershipStatus != "ACTIVE" || events != 1 {
		t.Fatalf("invitation acceptance did not create membership: role=%s status=%s events=%d err=%v", membershipRole, membershipStatus, events, err)
	}
	var responded bool
	if err := f.owner.QueryRow(t.Context(), `SELECT status, responded_at IS NOT NULL FROM amuniva.household_invitations WHERE id=$1`, id).
		Scan(&status, &responded); err != nil || status != "ACCEPTED" || !responded {
		t.Fatalf("invitation not accepted: %s %t %v", status, responded, err)
	}

	declineEmail := "decline-" + strings.ToLower(rand.Text()) + "@example.test"
	decliner := verifiedInvitationUser(t, f, declineEmail, true)
	declineID, declineToken := inviteAndIssue(t, f, worker, admin, home.ID, "invite-decline", declineEmail)
	f.check(f.send("POST", "/api/v1/household-invitations/decline", decliner.token, "", fmt.Sprintf(`{"token":%q}`, declineToken)), 204, "")
	if err := f.owner.QueryRow(t.Context(), `SELECT status, responded_at IS NOT NULL FROM amuniva.household_invitations WHERE id=$1`, declineID).
		Scan(&status, &responded); err != nil || status != "DECLINED" || !responded {
		t.Fatalf("invitation not declined: %s %t %v", status, responded, err)
	}
	f.check(f.send("POST", "/api/v1/household-invitations/accept", decliner.token, "", fmt.Sprintf(`{"token":%q}`, declineToken)), 404, "NOT_FOUND")

	revokeID, revokeToken := inviteAndIssue(t, f, worker, admin, home.ID, "invite-revoke", "revoke-"+strings.ToLower(rand.Text())+"@example.test")
	f.check(f.send("DELETE", invitationPath(home.ID)+"/"+revokeID, member.token, "", ""), 403, "FORBIDDEN")
	f.check(f.send("DELETE", invitationPath(home.ID)+"/"+revokeID, other.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("DELETE", invitationPath(home.ID)+"/"+revokeID, admin.token, "", ""), 204, "")
	if err := f.owner.QueryRow(t.Context(), `SELECT status, responded_at IS NOT NULL FROM amuniva.household_invitations WHERE id=$1`, revokeID).
		Scan(&status, &responded); err != nil || status != "REVOKED" || !responded {
		t.Fatalf("invitation not revoked: %s %t %v", status, responded, err)
	}
	f.check(f.send("DELETE", invitationPath(home.ID)+"/"+revokeID, admin.token, "", ""), 409, "INVITATION_STATE_CONFLICT")
	f.check(f.send("POST", "/api/v1/household-invitations/preview", admin.token, "", fmt.Sprintf(`{"token":%q}`, revokeToken)), 404, "NOT_FOUND")

	var auditCount int
	var auditJSON string
	if err := f.owner.QueryRow(t.Context(), `
		SELECT count(*), jsonb_agg(to_jsonb(a))::text FROM amuniva.audit_events AS a
		WHERE a.space_id=$1 AND a.resource_type='HOUSEHOLD_INVITATION'`, home.ID).
		Scan(&auditCount, &auditJSON); err != nil || auditCount != 6 {
		t.Fatalf("expected six invitation audit events, got %d: %v", auditCount, err)
	}
	for _, private := range []string{inviteeEmail, declineEmail, token, declineToken, revokeToken, "Casa Invitaciones", "Alex Admin"} {
		if strings.Contains(auditJSON, private) {
			t.Fatal("invitation audit contains private data")
		}
	}
}

func TestHouseholdInvitationUnverifiedAndUniformNotFound(t *testing.T) {
	f := newBudgetFixture(t)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	admin := verifiedInvitationUser(t, f, "", true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa privada"}`)
	inviteeEmail := "unverified-" + strings.ToLower(rand.Text()) + "@example.test"
	unverified := verifiedInvitationUser(t, f, inviteeEmail, false)
	other := verifiedInvitationUser(t, f, "", true)
	_, token := inviteAndIssue(t, f, worker, admin, home.ID, "invite-unverified", inviteeEmail)

	f.check(f.send("GET", "/api/v1/household-invitations", unverified.token, "", ""), 403, "EMAIL_NOT_VERIFIED")
	f.check(f.send("POST", "/api/v1/household-invitations/preview", unverified.token, "", fmt.Sprintf(`{"token":%q}`, token)), 403, "EMAIL_NOT_VERIFIED")
	f.check(f.send("POST", "/api/v1/household-invitations/accept", unverified.token, "", fmt.Sprintf(`{"token":%q}`, token)), 403, "EMAIL_NOT_VERIFIED")
	f.check(f.send("POST", "/api/v1/household-invitations/decline", unverified.token, "", fmt.Sprintf(`{"token":%q}`, token)), 403, "EMAIL_NOT_VERIFIED")

	// Expired, foreign-email and unknown tokens share one 404 response.
	missing := f.send("POST", "/api/v1/household-invitations/preview", other.token, "", fmt.Sprintf(`{"token":%q}`, token))
	unknown := f.send("POST", "/api/v1/household-invitations/preview", other.token, "", fmt.Sprintf(`{"token":%q}`, newInvitationToken()))
	f.check(missing, 404, "NOT_FOUND")
	if missing.Body.String() != unknown.Body.String() {
		t.Fatal("foreign token response differs from unknown token response")
	}
	expiredEmail := "expired-" + strings.ToLower(rand.Text()) + "@example.test"
	expiredUser := verifiedInvitationUser(t, f, expiredEmail, true)
	expiredToken := newInvitationToken()
	expiredHash := sha256.Sum256([]byte(expiredToken))
	expiredID := insertAgedInvitation(t, f, home.ID, admin.user, expiredEmail, "2 minutes", "1 minute", expiredHash[:])
	expired := f.send("POST", "/api/v1/household-invitations/preview", expiredUser.token, "", fmt.Sprintf(`{"token":%q}`, expiredToken))
	f.check(expired, 404, "NOT_FOUND")
	if expired.Body.String() != unknown.Body.String() {
		t.Fatal("expired token response differs from unknown token response")
	}
	var status string
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.household_invitations WHERE id=$1`, expiredID).Scan(&status); err != nil || status != "PENDING" {
		t.Fatalf("lazy expiry must not rewrite status: %s %v", status, err)
	}
	resend := f.send("POST", invitationPath(home.ID)+"/"+expiredID+"/resend", admin.token, "", "")
	f.check(resend, 201, "")
	var respondedNull bool
	if err := f.owner.QueryRow(t.Context(), `SELECT status, responded_at IS NULL FROM amuniva.household_invitations WHERE id=$1`, expiredID).Scan(&status, &respondedNull); err != nil || status != "EXPIRED" || !respondedNull {
		t.Fatalf("expired resend did not mark old invitation EXPIRED: %s null=%t err=%v", status, respondedNull, err)
	}
}

func TestHouseholdInvitationResendCooldownAndLimits(t *testing.T) {
	f := newBudgetFixture(t)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	admin := verifiedInvitationUser(t, f, "", true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa limites"}`)
	email := "resend-" + strings.ToLower(rand.Text()) + "@example.test"

	id, _ := inviteAndIssue(t, f, worker, admin, home.ID, "invite-resend", email)
	// Immediate resend is throttled by the 60-second per-email cooldown.
	throttled := f.send("POST", invitationPath(home.ID)+"/"+id+"/resend", admin.token, "", "")
	f.check(throttled, 429, "RATE_LIMITED")
	if throttled.Header().Get("Retry-After") == "" {
		t.Fatal("cooldown 429 missing Retry-After")
	}
	var status string
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.household_invitations WHERE id=$1`, id).Scan(&status); err != nil || status != "PENDING" {
		t.Fatalf("throttled resend modified invitation: %s %v", status, err)
	}
	// A separate aged pending invitation lets the clock move past the cooldown
	// without mutating immutable timestamps.
	agedEmail := "aged-" + strings.ToLower(rand.Text()) + "@example.test"
	agedHash := sha256.Sum256([]byte(agedEmail))
	oldID := insertAgedInvitation(t, f, home.ID, admin.user, agedEmail, "2 minutes", "7 days", agedHash[:])
	resendResponse := f.send("POST", invitationPath(home.ID)+"/"+oldID+"/resend", admin.token, "", "")
	f.check(resendResponse, 201, "")
	newInvitation := decodeBudgetFixture[map[string]any](t, resendResponse)
	newID := newInvitation["id"].(string)
	if newID == oldID || newInvitation["email"] != agedEmail {
		t.Fatalf("unexpected resent invitation: %v", newInvitation)
	}
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.household_invitations WHERE id=$1`, oldID).Scan(&status); err != nil || status != "REVOKED" {
		t.Fatalf("resend did not revoke previous invitation: %s %v", status, err)
	}
	var newHash []byte
	if err := f.owner.QueryRow(t.Context(), `SELECT token_hash FROM amuniva.household_invitations WHERE id=$1`, newID).Scan(&newHash); err != nil || newHash != nil {
		t.Fatalf("resent invitation should have a new pending token hash: %v", err)
	}
	var events int
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.outbox_events WHERE event_type='household.invitation.requested' AND aggregate_public_id=$1`, newID).Scan(&events); err != nil || events != 1 {
		t.Fatalf("expected one outbox event for the resent invitation, got %d: %v", events, err)
	}
	f.check(f.send("POST", invitationPath(home.ID)+"/"+newID+"/resend", admin.token, "", ""), 429, "RATE_LIMITED")

	// Five sends in one hour for a household are allowed; the sixth is throttled.
	for i := range 2 {
		createInvitationFixture(t, f, admin, home.ID, fmt.Sprintf("extra-%d", i), fmt.Sprintf("extra-%d-%s@example.test", i, strings.ToLower(rand.Text())))
	}
	// Recent sends are: the original invite, the pair for the aged resend and the
	// two extras. Pending invitations leave capacity available for the sixth send.
	sixth := f.send("POST", invitationPath(home.ID), admin.token, "sixth", fmt.Sprintf(`{"email":"sixth-%s@example.test"}`, strings.ToLower(rand.Text())))
	f.check(sixth, 429, "RATE_LIMITED")
	if sixth.Header().Get("Retry-After") == "" {
		t.Fatal("hourly limit 429 missing Retry-After")
	}
}

func TestHouseholdInvitationCapacityAndAcceptanceRules(t *testing.T) {
	f := newBudgetFixture(t)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	admin := verifiedInvitationUser(t, f, "", true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa capacidad"}`)
	targetEmail := "capacity-" + strings.ToLower(rand.Text()) + "@example.test"
	target := verifiedInvitationUser(t, f, targetEmail, true)
	id, token := inviteAndIssue(t, f, worker, admin, home.ID, "invite-capacity", targetEmail)

	// Fill the household to six active members after the invitation exists.
	for range 5 {
		f.exec(`WITH fixture AS (
			INSERT INTO amuniva.users (email) VALUES (uuidv7()::text || '@example.test') RETURNING id
		) INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		  SELECT $1, 'HOUSEHOLD', id, 'MEMBER' FROM fixture`, home.ID)
	}
	f.check(f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, token)), 409, "HOUSEHOLD_FULL")
	var status string
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.household_invitations WHERE id=$1`, id).Scan(&status); err != nil || status != "PENDING" {
		t.Fatalf("rejected acceptance changed invitation: %s %v", status, err)
	}
	// Free one slot and accept through the pending list identifier.
	f.exec(`UPDATE amuniva.space_memberships SET status='REMOVED', left_at=now()
		WHERE id = (SELECT min(id) FROM amuniva.space_memberships WHERE space_id=$1 AND role='MEMBER')`, home.ID)
	f.check(f.send("GET", "/api/v1/household-invitations", target.token, "", ""), 200, "")
	f.check(f.send("POST", "/api/v1/household-invitations/"+id+"/accept", target.token, "", ""), 204, "")
	var active int
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.space_memberships WHERE space_id=$1 AND space_kind='HOUSEHOLD' AND status='ACTIVE'`, home.ID).Scan(&active); err != nil || active != 6 {
		t.Fatalf("expected six active members after acceptance, got %d: %v", active, err)
	}

	// A second active household blocks acceptance.
	otherAdmin := verifiedInvitationUser(t, f, "", true)
	otherHome := createHouseholdFixture(t, f, otherAdmin, "other", `{"name":"Otro hogar"}`)
	// Remove one member so capacity is not the reason the next invitation is rejected.
	f.exec(`UPDATE amuniva.space_memberships SET status='REMOVED', left_at=now()
		WHERE id = (SELECT min(id) FROM amuniva.space_memberships WHERE space_id=$1 AND role='MEMBER' AND status='ACTIVE')`, home.ID)
	blockedEmail := "blocked-" + strings.ToLower(rand.Text()) + "@example.test"
	blocked := verifiedInvitationUser(t, f, blockedEmail, true)
	blockedID, blockedToken := inviteAndIssue(t, f, worker, admin, home.ID, "invite-blocked", blockedEmail)
	addHouseholdFixtureMember(f, otherHome.ID, blocked.user, "MEMBER")
	f.check(f.send("POST", "/api/v1/household-invitations/accept", blocked.token, "", fmt.Sprintf(`{"token":%q}`, blockedToken)), 409, "HOUSEHOLD_LIMIT_REACHED")
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.household_invitations WHERE id=$1`, blockedID).Scan(&status); err != nil || status != "PENDING" {
		t.Fatalf("household-limit rejection changed invitation: %s %v", status, err)
	}

	// Pending invitations count toward the invitation capacity.
	fullAdmin := verifiedInvitationUser(t, f, "", true)
	fullHome := createHouseholdFixture(t, f, fullAdmin, "full", `{"name":"Casa llena"}`)
	for i := range 5 {
		createInvitationFixture(t, f, fullAdmin, fullHome.ID, fmt.Sprintf("pending-%d", i), fmt.Sprintf("pending-%d-%s@example.test", i, strings.ToLower(rand.Text())))
	}
	blockedInvite := f.send("POST", invitationPath(fullHome.ID), fullAdmin.token, "pending-overflow", fmt.Sprintf(`{"email":"overflow-%s@example.test"}`, strings.ToLower(rand.Text())))
	f.check(blockedInvite, 409, "HOUSEHOLD_FULL")
}

func TestHouseholdInvitationReactivationAndEmailMemberConflict(t *testing.T) {
	f := newBudgetFixture(t)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	admin := verifiedInvitationUser(t, f, "", true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa reingreso"}`)
	email := "rejoin-" + strings.ToLower(rand.Text()) + "@example.test"
	target := verifiedInvitationUser(t, f, email, true)

	f.check(f.send("POST", invitationPath(home.ID), admin.token, "member-conflict", fmt.Sprintf(`{"email":%q}`, "member-"+strings.ToLower(rand.Text())+"@example.test")), 201, "")
	// Inviting an email that already belongs to an active member is rejected.
	createInvitationFixture(t, f, admin, home.ID, "invite-member-email", "someone-"+strings.ToLower(rand.Text())+"@example.test")
	// Add an active member whose email is fixed via direct database update.
	member := verifiedInvitationUser(t, f, "", true)
	memberEmail := "changed-" + strings.ToLower(rand.Text()) + "@example.test"
	f.exec("UPDATE amuniva.users SET email = $1 WHERE id = $2", memberEmail, member.user)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	f.check(f.send("POST", invitationPath(home.ID), admin.token, "member-email-conflict", fmt.Sprintf(`{"email":%q}`, memberEmail)), 409, "HOUSEHOLD_MEMBER_EXISTS")

	id, token := inviteAndIssue(t, f, worker, admin, home.ID, "invite-rejoin", email)
	var membershipID int64
	if err := f.owner.QueryRow(t.Context(), `
		INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role, status, left_at)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN', 'REMOVED', now())
		RETURNING id`, home.ID, target.user).Scan(&membershipID); err != nil {
		t.Fatal(err)
	}
	f.check(f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, token)), 204, "")
	var role, status string
	var leftAtNull bool
	var rejoinEvents int
	if err := f.owner.QueryRow(t.Context(), `
		SELECT m.role, m.status, m.left_at IS NULL,
		       (SELECT count(*) FROM amuniva.space_membership_events AS e
		        WHERE e.membership_id=m.id AND e.event_type='REJOINED' AND e.actor_user_id=$2)
		FROM amuniva.space_memberships AS m WHERE m.id=$1`, membershipID, target.user).
		Scan(&role, &status, &leftAtNull, &rejoinEvents); err != nil || role != "MEMBER" || status != "ACTIVE" || !leftAtNull || rejoinEvents != 1 {
		t.Fatalf("reactivation failed: role=%s status=%s leftNull=%t events=%d err=%v", role, status, leftAtNull, rejoinEvents, err)
	}
	var invitationStatus string
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.household_invitations WHERE id=$1`, id).Scan(&invitationStatus); err != nil || invitationStatus != "ACCEPTED" {
		t.Fatalf("invitation not accepted after reactivation: %s %v", invitationStatus, err)
	}
}

func TestHouseholdInvitationConcurrency(t *testing.T) {
	t.Run("double accept", func(t *testing.T) {
		f := newBudgetFixture(t)
		worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
		admin := verifiedInvitationUser(t, f, "", true)
		home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa concurrencia"}`)
		email := "double-" + strings.ToLower(rand.Text()) + "@example.test"
		target := verifiedInvitationUser(t, f, email, true)
		id, token := inviteAndIssue(t, f, worker, admin, home.ID, "invite-double", email)
		start := make(chan struct{})
		results := make(chan int, 2)
		for range 2 {
			go func() {
				<-start
				results <- f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, token)).Code
			}()
		}
		close(start)
		a, b := <-results, <-results
		firstWon := a == 204 && b == 404
		secondWon := b == 204 && a == 404
		if !firstWon && !secondWon {
			t.Fatalf("double accept returned %d and %d", a, b)
		}
		var events, memberships int
		var status string
		if err := f.owner.QueryRow(t.Context(), `
			SELECT (SELECT count(*) FROM amuniva.space_membership_events e WHERE e.space_id=$1 AND e.user_id=$2),
			       (SELECT count(*) FROM amuniva.space_memberships m WHERE m.space_id=$1 AND m.user_id=$2),
			       (SELECT status FROM amuniva.household_invitations WHERE id=$3)`, home.ID, target.user, id).
			Scan(&events, &memberships, &status); err != nil || events != 1 || memberships != 1 || status != "ACCEPTED" {
			t.Fatalf("inconsistent double accept: events=%d memberships=%d status=%s err=%v", events, memberships, status, err)
		}
	})

	t.Run("accept versus revoke", func(t *testing.T) {
		f := newBudgetFixture(t)
		worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
		admin := verifiedInvitationUser(t, f, "", true)
		home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa carrera"}`)
		email := "race-" + strings.ToLower(rand.Text()) + "@example.test"
		target := verifiedInvitationUser(t, f, email, true)
		id, token := inviteAndIssue(t, f, worker, admin, home.ID, "invite-race", email)
		start := make(chan struct{})
		acceptStatus := make(chan int, 1)
		revokeStatus := make(chan int, 1)
		go func() {
			<-start
			acceptStatus <- f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, token)).Code
		}()
		go func() {
			<-start
			revokeStatus <- f.send("DELETE", invitationPath(home.ID)+"/"+id, admin.token, "", "").Code
		}()
		close(start)
		a, r := <-acceptStatus, <-revokeStatus
		acceptWon := a == 204 && r == 409
		revokeWon := r == 204 && a == 404
		if !acceptWon && !revokeWon {
			t.Fatalf("accept=%d revoke=%d do not describe a single winner", a, r)
		}
		var status string
		var active int
		if err := f.owner.QueryRow(t.Context(), `
			SELECT (SELECT status FROM amuniva.household_invitations WHERE id=$1),
			       (SELECT count(*) FROM amuniva.space_memberships m WHERE m.space_id=$2 AND m.user_id=$3 AND m.status='ACTIVE')`,
			id, home.ID, target.user).Scan(&status, &active); err != nil {
			t.Fatal(err)
		}
		if (a == 204 && (status != "ACCEPTED" || active != 1)) || (r == 204 && (status != "REVOKED" || active != 0)) {
			t.Fatalf("winner mismatch: accept=%d status=%s active=%d", a, status, active)
		}
	})

	t.Run("last slot", func(t *testing.T) {
		f := newBudgetFixture(t)
		worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
		admin := verifiedInvitationUser(t, f, "", true)
		home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa ultimo cupo"}`)
		for range 3 {
			f.exec(`WITH fixture AS (
				INSERT INTO amuniva.users (email) VALUES (uuidv7()::text || '@example.test') RETURNING id
			) INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
			  SELECT $1, 'HOUSEHOLD', id, 'MEMBER' FROM fixture`, home.ID)
		}
		emailA := "slot-a-" + strings.ToLower(rand.Text()) + "@example.test"
		emailB := "slot-b-" + strings.ToLower(rand.Text()) + "@example.test"
		a := verifiedInvitationUser(t, f, emailA, true)
		b := verifiedInvitationUser(t, f, emailB, true)
		idA, tokenA := inviteAndIssue(t, f, worker, admin, home.ID, "invite-slot-a", emailA)
		idB, tokenB := inviteAndIssue(t, f, worker, admin, home.ID, "invite-slot-b", emailB)
		// Active 4 + 2 pending = 6. Add one direct member so only one slot remains.
		f.exec(`WITH fixture AS (
			INSERT INTO amuniva.users (email) VALUES (uuidv7()::text || '@example.test') RETURNING id
		) INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		  SELECT $1, 'HOUSEHOLD', id, 'MEMBER' FROM fixture`, home.ID)
		start := make(chan struct{})
		type result struct {
			status int
			code   string
		}
		results := make(chan result, 2)
		for _, pair := range []struct{ token, body string }{{a.token, fmt.Sprintf(`{"token":%q}`, tokenA)}, {b.token, fmt.Sprintf(`{"token":%q}`, tokenB)}} {
			go func() {
				<-start
				w := f.send("POST", "/api/v1/household-invitations/accept", pair.token, "", pair.body)
				code := ""
				if w.Code == 409 {
					code = "HOUSEHOLD_FULL"
				}
				results <- result{w.Code, code}
			}()
		}
		close(start)
		first, second := <-results, <-results
		if first.status+second.status != 204+409 || (first.status == 204 && second.code != "HOUSEHOLD_FULL") || (second.status == 204 && first.code != "HOUSEHOLD_FULL") {
			t.Fatalf("last slot race returned %+v and %+v", first, second)
		}
		var active, accepted int
		if err := f.owner.QueryRow(t.Context(), `
			SELECT (SELECT count(*) FROM amuniva.space_memberships WHERE space_id=$1 AND space_kind='HOUSEHOLD' AND status='ACTIVE'),
			       (SELECT count(*) FROM amuniva.household_invitations WHERE id IN ($2,$3) AND status='ACCEPTED')`,
			home.ID, idA, idB).Scan(&active, &accepted); err != nil || active != 6 || accepted != 1 {
			t.Fatalf("last slot final state active=%d accepted=%d err=%v", active, accepted, err)
		}
		var auditJSON string
		if err := f.owner.QueryRow(t.Context(), `SELECT coalesce(jsonb_agg(to_jsonb(a))::text, '[]') FROM amuniva.audit_events AS a WHERE a.space_id=$1`, home.ID).Scan(&auditJSON); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{emailA, emailB, tokenA, tokenB, "Casa ultimo cupo"} {
			if strings.Contains(auditJSON, private) {
				t.Fatal("audit contains invitation private data")
			}
		}
	})
}

func TestHouseholdInvitationIdempotencyAcrossHouseholds(t *testing.T) {
	f := newBudgetFixture(t)
	admin := verifiedInvitationUser(t, f, "", true)
	first := createHouseholdFixture(t, f, admin, "home-one", `{"name":"Casa uno"}`)
	email := "multi-" + strings.ToLower(rand.Text()) + "@example.test"
	createInvitationFixture(t, f, admin, first.ID, "shared-key", email)
	// The actor leaves the first household so the one-active-household index
	// allows creating a second one.
	f.exec(`UPDATE amuniva.space_memberships
		SET status = 'REMOVED', left_at = now(), updated_at = now()
		WHERE space_id = $1 AND space_kind = 'HOUSEHOLD' AND user_id = $2`, first.ID, admin.user)
	second := createHouseholdFixture(t, f, admin, "home-two", `{"name":"Casa dos"}`)
	w := f.send("POST", invitationPath(second.ID), admin.token, "shared-key", fmt.Sprintf(`{"email":%q}`, email))
	f.check(w, 409, "IDEMPOTENCY_KEY_REUSED")
	var count int32
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.household_invitations WHERE household_space_id = $1`, second.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("reused key created an invitation in the second household: count=%d err=%v", count, err)
	}
}

func TestHouseholdRemovingMemberRevokesPendingInvitation(t *testing.T) {
	f := newBudgetFixture(t)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	admin := verifiedInvitationUser(t, f, "", true)
	email := "removed-invite-" + strings.ToLower(rand.Text()) + "@example.test"
	target := verifiedInvitationUser(t, f, email, true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa retiro"}`)
	invitationID, token := inviteAndIssue(t, f, worker, admin, home.ID, "invite-removed", email)
	addHouseholdFixtureMember(f, home.ID, target.user, "MEMBER")

	f.check(f.send("DELETE", "/api/v1/spaces/"+home.ID+"/members/"+target.user, admin.token, "", ""), 204, "")
	var status string
	var responded bool
	if err := f.owner.QueryRow(t.Context(), `SELECT status, responded_at IS NOT NULL FROM amuniva.household_invitations WHERE id=$1`, invitationID).
		Scan(&status, &responded); err != nil || status != "REVOKED" || !responded {
		t.Fatalf("removing member did not revoke pending invitation: status=%s responded=%t err=%v", status, responded, err)
	}
	var auditRevoked int
	if err := f.owner.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND resource_type = 'HOUSEHOLD_INVITATION' AND resource_id = $2
		  AND action = 'HOUSEHOLD_INVITATION_REVOKED' AND actor_user_id = $3`, home.ID, invitationID, admin.user).
		Scan(&auditRevoked); err != nil || auditRevoked != 1 {
		t.Fatalf("missing invitation revocation audit: count=%d err=%v", auditRevoked, err)
	}
	// The old invitation cannot be accepted to rejoin without a new invitation.
	f.check(f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, token)), 404, "NOT_FOUND")
	var active int32
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.space_memberships WHERE space_id=$1 AND user_id=$2 AND status='ACTIVE'`, home.ID, target.user).Scan(&active); err != nil || active != 0 {
		t.Fatalf("removed member rejoined through a revoked invitation: active=%d err=%v", active, err)
	}
}

func TestHouseholdInvitationIDResponsesAreUniform(t *testing.T) {
	f := newBudgetFixture(t)
	admin := verifiedInvitationUser(t, f, "", true)
	other := verifiedInvitationUser(t, f, "", true)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa uniforme"}`)
	intendedEmail := "intended-" + strings.ToLower(rand.Text()) + "@example.test"
	row := createInvitationFixture(t, f, admin, home.ID, "invite-id-uniform", intendedEmail)
	invitationID := row["id"].(string)
	const missingID = "0193d88a-9e4b-7ade-9856-a9c7ba23e6ff"
	for _, action := range []string{"accept", "decline"} {
		path := "/api/v1/household-invitations/"
		foreign := f.send("POST", path+invitationID+"/"+action, other.token, "", "")
		missing := f.send("POST", path+missingID+"/"+action, other.token, "", "")
		f.check(foreign, 404, "NOT_FOUND")
		if foreign.Body.String() != missing.Body.String() {
			t.Fatalf("%s foreign-email body differs from missing ID: %q vs %q", action, foreign.Body.String(), missing.Body.String())
		}
	}
	var status string
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.household_invitations WHERE id=$1`, invitationID).Scan(&status); err != nil || status != "PENDING" {
		t.Fatalf("foreign response changed invitation: %s %v", status, err)
	}
}

func TestHouseholdInvitationLogsExcludePrivateData(t *testing.T) {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	owner := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	cfg := config.API{MaxBodyBytes: 1 << 20, AllowedOrigin: budgetOrigin}
	f := budgetFixture{t: t, owner: owner, runtime: runtime,
		handler: newServer(cfg, logger, runtime).Handler}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	admin := verifiedInvitationUser(t, f, "", true)
	f.exec("UPDATE amuniva.users SET display_name = 'Private Inviter' WHERE id = $1", admin.user)
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Private Household Name"}`)
	email := "private-invitee-" + strings.ToLower(rand.Text()) + "@example.test"
	target := verifiedInvitationUser(t, f, email, true)
	id, token := inviteAndIssue(t, f, worker, admin, home.ID, "invite-logs", email)
	f.check(f.send("POST", "/api/v1/household-invitations/preview", target.token, "", fmt.Sprintf(`{"token":%q}`, token)), 200, "")
	f.check(f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, token)), 204, "")
	f.check(f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, token)), 404, "NOT_FOUND")
	output := logs.String()
	for _, private := range []string{email, token, "Private Household Name", "Private Inviter", id} {
		if strings.Contains(output, private) {
			t.Fatalf("logs leaked invitation private data %q", private)
		}
	}
}

func TestHouseholdInvitationRecipientLimits(t *testing.T) {
	f := newBudgetFixture(t)
	var admins [6]budgetUser
	var homes [6]string
	for i := range homes {
		admins[i] = verifiedInvitationUser(t, f, "", true)
		homes[i] = createHouseholdFixture(t, f, admins[i], "home", `{"name":"Casa"}`).ID
	}
	// Compete for the last slot using different households and different
	// spellings of the same destination. A replay must bypass the quota.
	race := func(email, key string) {
		t.Helper()
		start := make(chan struct{})
		type result struct {
			index    int
			response *httptest.ResponseRecorder
		}
		results := make(chan result, 2)
		for i := 4; i < 6; i++ {
			address := email
			if i == 5 {
				address = " " + strings.ToUpper(email) + " "
			}
			go func() {
				<-start
				results <- result{i, f.send("POST", invitationPath(homes[i]), admins[i].token, key, fmt.Sprintf(`{"email":%q}`, address))}
			}()
		}
		close(start)
		winner, loser := <-results, <-results
		if winner.response.Code == 429 {
			winner, loser = loser, winner
		}
		if winner.response.Code != 201 || loser.response.Code != 429 {
			t.Fatalf("recipient limit %s: got %d and %d", key, winner.response.Code, loser.response.Code)
		}
		f.check(loser.response, 429, "RATE_LIMITED")
		i := winner.index
		saved := decodeBudgetFixture[map[string]any](t, winner.response)
		replay := createInvitationFixture(t, f, admins[i], homes[i], key, email)
		if replay["id"] != saved["id"] {
			t.Fatal("unexpected replay")
		}
		// Compare with the existing local cooldown response.
		cooldown := f.send("POST", invitationPath(homes[i])+"/"+saved["id"].(string)+"/resend", admins[i].token, "", "")
		f.check(cooldown, 429, "RATE_LIMITED")
		if loser.response.Header().Get("Retry-After") != "60" || loser.response.Body.String() != cooldown.Body.String() {
			t.Fatal("recipient quota exposed a different error")
		}
	}
	pending := "pending-" + strings.ToLower(rand.Text()) + "@example.test"
	var old string
	for i := range 4 {
		old = insertAgedInvitation(t, f, homes[i], admins[i].user, pending, "25 hours", "7 days", nil)
	}
	race(pending, "pending")
	// At five pending, replacing one still leaves five.
	f.check(f.send("POST", invitationPath(homes[3])+"/"+old+"/resend", admins[3].token, "", ""), 201, "")

	daily := "daily-" + strings.ToLower(rand.Text()) + "@example.test"
	verifiedInvitationUser(t, f, daily, true)
	// Eight revoked, one pending and one expired outside the rolling window.
	for range 8 {
		id := insertAgedInvitation(t, f, homes[0], admins[0].user, daily, "23 hours", "7 days", nil)
		f.exec("UPDATE amuniva.household_invitations SET status='REVOKED', responded_at=now() WHERE id=$1", id)
	}
	insertAgedInvitation(t, f, homes[1], admins[1].user, daily, "25 hours", "1 hour", nil)
	old = insertAgedInvitation(t, f, homes[2], admins[2].user, daily, "2 hours", "7 days", nil)
	race(daily, "daily")
	f.check(f.send("POST", invitationPath(homes[2])+"/"+old+"/resend", admins[2].token, "", ""), 429, "RATE_LIMITED")
	var active bool
	if err := f.owner.QueryRow(t.Context(), "SELECT status='PENDING' FROM amuniva.household_invitations WHERE id=$1", old).Scan(&active); err != nil || !active {
		t.Fatalf("rejected resend changed original: %v", err)
	}
}
