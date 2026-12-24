//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

const betaPath = "beta-invitations"

func betaEmail() string            { return "beta-" + strings.ToLower(rand.Text()) + "@example.test" }
func betaBody(email string) string { return fmt.Sprintf(`{"email":%q,"locale":"en"}`, email) }

func (f supportFixture) issueBeta(email string) (string, string) {
	f.t.Helper()
	ctx := f.t.Context()
	worker := spaceTestPool(f.t, "DB_TEST_WORKER_URL")
	var id, event string
	if err := f.owner.QueryRow(ctx, `UPDATE amuniva.outbox_events e SET claim_token=uuidv7(),claimed_until=now()+interval '5 minutes'
 FROM amuniva.beta_invitations i WHERE i.email=$1 AND i.cancelled_at IS NULL AND e.aggregate_public_id=i.id
 AND e.event_type='beta.invitation.requested' AND e.payload=jsonb_build_object('invitation_id',i.id::text)
 RETURNING i.id::text,e.event_id::text`, email).Scan(&id, &event); err != nil {
		f.t.Fatal(err)
	}
	token := newInvitationToken()
	digest := sha256.Sum256([]byte(token))
	var issued bool
	if err := worker.QueryRow(ctx, `SELECT recipient=$4 AND locale='en' FROM amuniva.issue_beta_invitation($1,$2,$3)`, event, id, digest[:], email).Scan(&issued); err != nil || !issued {
		f.t.Fatal("worker issuance failed", err)
	}
	return id, token
}

func (f supportFixture) registerBeta(email, token string) *httptest.ResponseRecorder {
	extra := ""
	if token != "" {
		extra = fmt.Sprintf(`,"invitationToken":%q`, token)
	}
	body := fmt.Sprintf(`{"email":%q,"password":"budget-long-test-passphrase","acceptedLegalVersion":%q%s}`, email, identity.LegalVersion, extra)
	return f.send("POST", "/api/v1/auth/register", "", "", body)
}

func uniformBeta(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != 202 || w.Body.Len() != 0 || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("registration leaked state, status %d", w.Code)
	}
}

func TestBetaRegistration(t *testing.T) {
	f := newSupport(t)
	_, _, admin := f.staff("Owner")
	email, other := betaEmail(), betaEmail()
	f.post(admin, betaPath, betaBody(email), 204)
	f.post(admin, betaPath, betaBody(email), 204)
	id, token := f.issueBeta(email)
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 FROM amuniva.beta_invitations WHERE email=$1`, email)
	uniformBeta(t, f.registerBeta(email, ""))
	uniformBeta(t, f.registerBeta(other, token))
	uniformBeta(t, f.registerBeta(email, newInvitationToken()))
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email IN ($1,$2))", email, other)
	f.post(admin, betaPath+"/"+id+"/resend", "", 429)
	f.exec("UPDATE amuniva.beta_invitations SET created_at=created_at-interval '2 minutes',expires_at=expires_at-interval '2 minutes' WHERE id=$1", id)
	for range 2 {
		f.post(admin, betaPath+"/"+id+"/resend", "", 204)
	}
	next, valid := f.issueBeta(email)
	uniformBeta(t, f.registerBeta(email, token))
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email=$1)", email)
	result := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { result <- f.registerBeta(strings.ToUpper(email), valid) }()
	}
	for range 2 {
		uniformBeta(t, <-result)
	}
	uniformBeta(t, f.registerBeta(email, valid))
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 FROM amuniva.users u JOIN amuniva.beta_invitations i ON i.accepted_by=u.id
 JOIN amuniva.outbox_events e ON e.aggregate_public_id=u.id AND e.event_type='identity.email_verification.requested'
 WHERE i.id=$1 AND u.email=$2 AND u.email_verified_at IS NULL AND i.xmin=u.xmin AND NOT i.accepted_indirectly`, next, email)
	f.post(admin, betaPath, betaBody(email), 204)
	deletionAssert(t, f.budgetFixture, "SELECT count(*)=2 FROM amuniva.beta_invitations WHERE email=$1", email)
	// Even if the address becomes available again, the old token is spent.
	f.exec("UPDATE amuniva.users SET email=$2 WHERE email=$1", email, other)
	uniformBeta(t, f.registerBeta(email, valid))
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email=$1)", email)
	// The same address may later belong to a different account.
	replacement := verifiedInvitationUser(t, f.budgetFixture, email, true)
	f.check(f.send("POST", deletePath, replacement.token, "delete", strings.Replace(deleteBody, "budget-", "invitation-", 1)), 202, "")
	deletionAssert(t, f.budgetFixture, "SELECT EXISTS(SELECT FROM amuniva.beta_invitations WHERE id=$1)", next)
	session, err := f.auth.Login(t.Context(), other, "budget-long-test-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	f.check(f.send("POST", deletePath, session.Token, "delete", deleteBody), 202, "")
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.beta_invitations WHERE id=$1)", next)
}

func TestBetaPermissions(t *testing.T) {
	for _, role := range []string{"Owner", "Admin", "Support", "Viewer", "Billing"} {
		t.Run(role, func(t *testing.T) {
			f := newSupport(t)
			actor, email, session := f.staff(role)
			body := betaBody(betaEmail())
			f.post(actor.token, betaPath, body, 401)
			f.get(actor.token, betaPath, 401)
			if f.request(session, betaPath, body, budgetOrigin).Code != 403 {
				t.Fatal("cross-origin write")
			}
			if role != "Owner" && role != "Admin" {
				f.get(session, betaPath, 403)
				f.post(session, betaPath, body, 403)
				for _, suffix := range []string{"cancel", "resend"} {
					f.post(session, betaPath+"/"+actor.user+"/"+suffix, "", 403)
				}
				deletionAssert(t, f.budgetFixture, "SELECT count(*)=3 FROM amuniva.console_events WHERE actor_id=$1 AND action LIKE 'BETA_%' AND NOT success AND reason IS NULL", actor.user)
				return
			}
			f.post(session, betaPath, betaBody(email), 204)
			deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.beta_invitations WHERE email=$1)", email)
			f.post(session, betaPath, body, 204)
			f.get(session, betaPath+"?cursor=bad", 400)
			f.get(session, betaPath, 200)
			deletionAssert(t, f.budgetFixture, "SELECT count(*)=3 FROM amuniva.console_events WHERE actor_id=$1 AND action LIKE 'BETA_%' AND success AND reason IS NULL", actor.user)
		})
	}
}

func TestBetaExpiryCancellationAndRetention(t *testing.T) {
	f := newSupport(t)
	_, _, admin := f.staff("Admin")
	expired, cancelled := betaEmail(), betaEmail()
	f.post(admin, betaPath, betaBody(expired), 204)
	id, token := f.issueBeta(expired)
	f.exec("UPDATE amuniva.beta_invitations SET created_at=created_at-interval '20 days',expires_at=expires_at-interval '20 days' WHERE id=$1", id)
	f.post(admin, betaPath, betaBody(cancelled), 204)
	id2, token2 := f.issueBeta(cancelled)
	for range 2 {
		f.post(admin, betaPath+"/"+id2+"/cancel", "", 204)
	}
	uniformBeta(t, f.registerBeta(expired, token))
	uniformBeta(t, f.registerBeta(cancelled, token2))
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email IN ($1,$2))", expired, cancelled)
	f.exec(`INSERT INTO amuniva.beta_invitations(email,locale) SELECT n::text||$1,'es' FROM generate_series(1,25) n`, betaEmail())
	page := decodeBudgetFixture[platform.BetaPage](t, f.get(admin, betaPath, 200))
	if len(page.Items) != 25 || page.Next == "" {
		t.Fatal("missing pagination")
	}
	page = decodeBudgetFixture[platform.BetaPage](t, f.get(admin, betaPath+"?cursor="+page.Next, 200))
	if len(page.Items) < 2 || page.Items[0].ID != id2 || page.Items[0].Status != "CANCELLED" || page.Items[1].ID != id || page.Items[1].Status != "EXPIRED" {
		t.Fatal("unexpected second page")
	}
	// Dispatchers in parallel packages also purge, so cross the threshold only now.
	f.exec("UPDATE amuniva.beta_invitations SET created_at=created_at-interval '11 days',expires_at=expires_at-interval '11 days' WHERE id=$1", id)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	if _, err := worker.Exec(t.Context(), "SELECT amuniva.purge_beta_invitations()"); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.beta_invitations WHERE id=$1) AND EXISTS(SELECT FROM amuniva.beta_invitations WHERE id=$2)", id, id2)
}

func TestBetaHouseholdProof(t *testing.T) {
	f := newSupport(t)
	admin := verifiedInvitationUser(t, f.budgetFixture, "", true)
	home := createHouseholdFixture(t, f.budgetFixture, admin, "home", `{"name":"Casa"}`)
	email, other := betaEmail(), betaEmail()
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	id, token := inviteAndIssue(t, f.budgetFixture, worker, admin, home.ID, "invited", email)
	revoked, bad := inviteAndIssue(t, f.budgetFixture, worker, admin, home.ID, "revoked", other)
	f.exec("UPDATE amuniva.household_invitations SET status='REVOKED',responded_at=now() WHERE id=$1", revoked)
	uniformBeta(t, f.registerBeta(other, bad))
	uniformBeta(t, f.registerBeta(email, ""))
	uniformBeta(t, f.registerBeta(other, token))
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email IN ($1,$2))", email, other)
	uniformBeta(t, f.registerBeta(email, token))
	deletionAssert(t, f.budgetFixture, `SELECT i.status='PENDING' AND i.registered_at IS NOT NULL AND u.email_verified_at IS NULL
 AND NOT EXISTS(SELECT FROM amuniva.space_memberships WHERE user_id=u.id AND space_id=i.household_space_id)
 FROM amuniva.household_invitations i JOIN amuniva.users u ON u.email=i.email WHERE i.id=$1`, id)
	f.exec("UPDATE amuniva.users SET email=$2 WHERE email=$1", email, betaEmail())
	uniformBeta(t, f.registerBeta(email, token))
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email=$1)", email)
}

func TestBetaQuotas(t *testing.T) {
	f := newSupport(t)
	actor, _, session := f.staff("Admin")
	email := betaEmail()
	f.exec(`INSERT INTO amuniva.beta_invitations(email,locale,created_at,expires_at,cancelled_at)
 SELECT $1,'es',statement_timestamp()-n*interval '1 hour',statement_timestamp()+interval '168 hours'-n*interval '1 hour',statement_timestamp()
 FROM generate_series(1,5) n`, email)
	w := f.post(session, betaPath, betaBody(email), 429)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing recipient retry")
	}
	f.exec(`INSERT INTO amuniva.console_events(actor_id,target_id,action,success)
 SELECT $1,$1,'BETA_LIST',true FROM generate_series(1,60)`, actor.user)
	if f.get(session, betaPath, 429).Header().Get("Retry-After") == "" {
		t.Fatal("missing actor retry")
	}
	f.post(session, betaPath, betaBody(betaEmail()), 429)
	deletionAssert(t, f.budgetFixture, "SELECT count(*)=5 FROM amuniva.beta_invitations WHERE email=$1", email)
}

func TestBetaHouseholdSponsor(t *testing.T) {
	for _, state := range []string{"suspended", "left", "archived"} {
		t.Run(state, func(t *testing.T) {
			f := newSupport(t)
			admin := verifiedInvitationUser(t, f.budgetFixture, "", true)
			home := createHouseholdFixture(t, f.budgetFixture, admin, "home", `{"name":"Casa"}`)
			email := betaEmail()
			id, token := inviteAndIssue(t, f.budgetFixture, spaceTestPool(t, "DB_TEST_WORKER_URL"), admin, home.ID, "invite", email)
			switch state {
			case "suspended":
				f.exec("UPDATE amuniva.users SET status='SUSPENDED' WHERE id=$1", admin.user)
			case "left":
				f.exec("UPDATE amuniva.space_memberships SET status='LEFT',left_at=now() WHERE space_id=$1 AND user_id=$2", home.ID, admin.user)
			case "archived":
				f.exec("UPDATE amuniva.households SET archived_at=now() WHERE space_id=$1", home.ID)
			}
			uniformBeta(t, f.registerBeta(email, token))
			deletionAssert(t, f.budgetFixture, `SELECT registered_at IS NULL AND status='PENDING'
 AND NOT EXISTS(SELECT FROM amuniva.users WHERE email=$2) FROM amuniva.household_invitations WHERE id=$1`, id, email)
		})
	}
}

func TestBetaOtherRegistration(t *testing.T) {
	f := newSupport(t)
	_, _, operator := f.staff("Admin")
	admin := verifiedInvitationUser(t, f.budgetFixture, "", true)
	home := createHouseholdFixture(t, f.budgetFixture, admin, "home", `{"name":"Casa"}`)
	email := betaEmail()
	f.post(operator, betaPath, betaBody(email), 204)
	id, betaToken := f.issueBeta(email)
	_, householdToken := inviteAndIssue(t, f.budgetFixture, spaceTestPool(t, "DB_TEST_WORKER_URL"), admin, home.ID, "invite", email)
	uniformBeta(t, f.registerBeta(email, householdToken))
	deletionAssert(t, f.budgetFixture, `SELECT EXISTS(SELECT FROM amuniva.beta_invitations i JOIN amuniva.users u ON i.accepted_by=u.id
 WHERE i.id=$1 AND u.email=$2 AND i.xmin=u.xmin AND i.accepted_indirectly AND i.accepted_at IS NOT NULL)`, id, email)
	f.post(operator, betaPath+"/"+id+"/resend", "", 404)
	f.exec("UPDATE amuniva.users SET email=$2 WHERE email=$1", email, betaEmail())
	uniformBeta(t, f.registerBeta(email, betaToken))
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email=$1)", email)
}

func TestBetaOpenRegistration(t *testing.T) {
	f := newSupport(t)
	_, _, operator := f.staff("Admin")
	email := betaEmail()
	f.post(operator, betaPath, betaBody(email), 204)
	// The worker hasn't issued a hash yet. Registration must also stop this delivery.
	if err := f.auth.Register(t.Context(), email, "budget-long-test-passphrase", identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f.budgetFixture, `SELECT EXISTS(SELECT FROM amuniva.beta_invitations i JOIN amuniva.users u ON u.id=i.accepted_by
 WHERE i.email=$1 AND i.token_hash IS NULL AND i.accepted_indirectly AND i.accepted_at IS NOT NULL AND i.xmin=u.xmin)`, email)
}

func TestBetaRegistrationRaces(t *testing.T) {
	for _, action := range []string{"cancel", "resend"} {
		for _, first := range []string{"register", "console"} {
			t.Run(action+"/"+first+"-first", func(t *testing.T) {
				f := newSupport(t)
				_, _, operator := f.staff("Admin")
				email := betaEmail()
				f.post(operator, betaPath, betaBody(email), 204)
				id, _ := f.issueBeta(email)
				f.exec("UPDATE amuniva.beta_invitations SET created_at=created_at-interval '2 minutes',expires_at=expires_at-interval '2 minutes' WHERE id=$1", id)

				// Queue both operations on the recipient lock in a known order.
				tx, err := f.owner.Begin(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var wg sync.WaitGroup
				defer func() {
					_ = tx.Rollback(context.Background())
					wg.Wait()
				}()
				if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtextextended('beta:' || $1::text,0))", email); err != nil {
					t.Fatal(err)
				}
				var registrationErr error
				var response *httptest.ResponseRecorder
				firstOp := func() {
					registrationErr = f.auth.Register(t.Context(), email, "budget-long-test-passphrase", identity.LegalVersion, identity.RegistrationAccess{Open: true})
				}
				secondOp := func() {
					response = f.request(operator, betaPath+"/"+id+"/"+action, "", f.origin)
				}
				wantStatus := 404
				if first == "console" {
					firstOp, secondOp = secondOp, firstOp
					wantStatus = 204
				}
				wg.Go(firstOp)
				waitForEarmarkBlockers(t, tx, 1)
				wg.Go(secondOp)
				waitForEarmarkBlockers(t, tx, 2)
				if err := tx.Commit(t.Context()); err != nil {
					t.Fatal(err)
				}
				wg.Wait()
				if registrationErr != nil || response.Code != wantStatus {
					t.Fatalf("registration failed or unexpected console response: %v, %d", registrationErr, response.Code)
				}
				wantAccepted := action == "resend" || first == "register"
				deletionAssert(t, f.budgetFixture, `SELECT bool_and(i.cancelled_at IS NOT NULL OR i.accepted_by IS NOT DISTINCT FROM u.id)
 AND (count(i.accepted_at)=1)=$2 FROM amuniva.beta_invitations i JOIN amuniva.users u ON u.email=i.email WHERE i.email=$1`, email, wantAccepted)
			})
		}
	}
}
