//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

func TestConsoleExperiencePermissions(t *testing.T) {
	for _, role := range []string{"Owner", "Admin", "Support", "Billing", "Viewer"} {
		t.Run(role, func(t *testing.T) {
			f := newSupport(t)
			actor, _, token := f.staff(role)
			creator, _, support := f.staff("Support")
			path := "tickets/" + f.createTicket(support, createBody)
			for _, route := range []string{"ticket-staff", "tickets", path, "operations", betaPath + "?status=PENDING"} {
				f.get(actor.token, route, 401)
				status := 200
				switch route {
				case "ticket-staff":
					if role == "Viewer" || role == "Billing" {
						status = 403
					}
				case "tickets", path:
					if role == "Viewer" {
						status = 403
					}
				case betaPath + "?status=PENDING":
					if role != "Owner" && role != "Admin" {
						status = 403
					}
				}
				w := f.get(token, route, status)
				for _, field := range []string{"balance", "amount", "ledger", "currency", "transactions", "financialAccounts"} {
					if strings.Contains(w.Body.String(), `"`+field+`":`) {
						t.Fatal("unexpected financial data")
					}
				}
			}
			f.exec("DELETE FROM amuniva.console_roles WHERE user_id=$1", creator.user)
			for _, route := range []string{"ticket-staff", "tickets", path, "operations", betaPath + "?status=ACCEPTED"} {
				f.get(support, route, 401)
			}
		})
	}
}

func TestConsoleTicketStaff(t *testing.T) {
	f := newSupport(t)
	_, _, owner := f.staff("Owner")
	_, _, admin := f.staff("Admin")
	_, _, billing := f.staff("Billing")
	agent, email, token := f.staff("Support")
	_, viewer, _ := f.staff("Viewer")
	u := f.register()
	roster := f.get(owner, "ticket-staff", 200)
	members := decodeBudgetFixture[[]map[string]any](t, roster)
	if len(members) != 4 || strings.Contains(roster.Body.String(), viewer) || strings.Contains(roster.Body.String(), u.user) {
		t.Fatal("unexpected roster")
	}
	other := f.get(admin, "ticket-staff", 200).Body.String()
	for _, m := range members {
		supportKeys(t, m, "role", "userId", "email", "filter")
		alias := m["filter"].(string)
		if len(alias) != 32 || strings.Contains(other, alias) {
			t.Fatal("filter must be session scoped")
		}
	}
	path := "tickets/" + f.createTicket(token, fmt.Sprintf(`{"subject":"Case","userId":%q}`, u.user))
	f.post(owner, path+"/assignee", fmt.Sprintf(`{"assignee":%q}`, agent.user), 204)
	d := decodeBudgetFixture[platform.Detail](t, f.get(billing, path, 200))
	if d.AssigneeEmail != email || d.History[0].AssigneeEmail != email || d.History[1].ActorEmail != email {
		t.Fatal("missing attribution")
	}
	page := decodeBudgetFixture[platform.TicketPage](t, f.get(billing, "tickets?assignee="+agent.user, 200))
	if len(page.Items) != 1 || page.Items[0].AssigneeEmail != email {
		t.Fatal("missing list attribution")
	}
	f.exec("DELETE FROM amuniva.console_roles WHERE user_id=$1", agent.user)
	if strings.Contains(f.get(billing, path, 200).Body.String(), email) {
		t.Fatal("former staff identity exposed")
	}
}

func TestConsoleBetaProgress(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Admin")
	read := func() platform.Operations {
		fresh := f
		fresh.handler = newServer(contractConfig(), slog.New(slog.DiscardHandler), f.runtime).Handler
		return decodeBudgetFixture[platform.Operations](t, fresh.get(token, "operations", 200))
	}
	before := read()
	u := f.register()
	f.exec(`INSERT INTO amuniva.beta_invitations(email,locale,created_at,expires_at,cancelled_at)
 SELECT email,'es',now()-interval '1 hour',now()+interval '167 hours',now() FROM amuniva.users WHERE id=$1`, u.user)
	f.exec(`INSERT INTO amuniva.beta_invitations(email,locale,accepted_by,accepted_at,accepted_indirectly)
 SELECT email,'es',id,statement_timestamp(),true FROM amuniva.users WHERE id=$1`, u.user)
	f.exec(`INSERT INTO amuniva.beta_invitations(email,locale,created_at,expires_at)
 SELECT n::text||$1,'es',now()+(n-168)*interval '1 hour',now()+n*interval '1 hour'
 FROM unnest(ARRAY[49,48,0,-600]) n`, betaEmail())
	after := read()
	if after.Expiring != before.Expiring+1 || after.Expired != before.Expired+2 || after.Beta.Sent != before.Beta.Sent+4 || after.Beta.Registered != before.Beta.Registered+1 || after.Beta.Verified != before.Beta.Verified || after.Beta.Active != before.Beta.Active {
		t.Fatal("deadline or beta deduplication")
	}
	accepted := decodeBudgetFixture[platform.BetaPage](t, f.get(token, betaPath+"?status=ACCEPTED", 200))
	if len(accepted.Items) == 0 || accepted.Items[0].UserID != u.user {
		t.Fatal("accepted account missing")
	}
	f.exec("UPDATE amuniva.users SET email_verified_at=now() WHERE id=$1", u.user)
	verified := read()
	if verified.Beta.Active != before.Beta.Active+1 || verified.Beta.Verified != before.Beta.Verified+1 {
		t.Fatal("verified activity")
	}
	f.check(f.send("POST", deletePath, u.token, "close", deleteBody), 202, "")
	closed := read()
	if closed.Beta.Registered != before.Beta.Registered || closed.Beta.Active != before.Beta.Active || closed.Beta.Sent != after.Beta.Sent-1 {
		t.Fatal("closed account still counted")
	}
}

func TestConsoleFilteredBetaCursor(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Owner")
	f.get(token, betaPath+"?status=unknown", 400)
	f.get(token, betaPath+"?status=PENDING&cursor=bad", 400)
	suffix := betaEmail()
	f.exec(`INSERT INTO amuniva.beta_invitations(email,locale,cancelled_at)
 SELECT n::text||$1,'es',CASE WHEN n%2=0 THEN statement_timestamp() END FROM generate_series(1,54) n`, suffix)
	for _, state := range []string{"CANCELLED", "PENDING"} {
		path := betaPath + "?status=" + state
		first := decodeBudgetFixture[platform.BetaPage](t, f.get(token, path, 200))
		if len(first.Items) != 25 || first.Next != first.Items[24].ID {
			t.Fatal("wrong filtered cursor")
		}
		second := decodeBudgetFixture[platform.BetaPage](t, f.get(token, path+"&cursor="+first.Next, 200))
		ids := map[string]bool{}
		for _, item := range append(first.Items, second.Items...) {
			if item.Status != state || ids[item.ID] || item.UserID != "" {
				t.Fatal("invalid filtered page")
			}
			if strings.HasSuffix(item.Email, suffix) {
				ids[item.ID] = true
			}
		}
		if len(ids) != 27 {
			t.Fatal("skipped invitations")
		}
	}
}
