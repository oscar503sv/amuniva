//go:build integration

package db_test

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/split"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestSharedExpensePercentageRoundingMatchesGo(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	funding := createMovementFixture(t, runtime)
	payer := funding.params.ActorUserID
	addTestMembership(t, q, funding.params.SpaceID, payer, "PERSONAL", "OWNER")
	category := createMovementCategory(t, q, funding.params.SpaceID, "EXPENSE", "Compra")
	left := createTestUser(t, q).ID
	right := createTestUser(t, q).ID
	home := createTestHousehold(t, runtime, payer)
	addTestMembership(t, q, home, payer, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, home, left, "HOUSEHOLD", "MEMBER")
	addTestMembership(t, q, home, right, "HOUSEHOLD", "MEMBER")
	members, err := q.ListSharedExpenseMemberOrder(t.Context(), dbgen.ListSharedExpenseMemberOrderParams{
		SpaceID: home, MemberIds: []pgtype.UUID{payer, left, right},
	})
	if err != nil || len(members) != 3 {
		t.Fatalf("load member order: %v, %v", members, err)
	}
	payerIndex := slices.Index(members, payer)
	const register = `
		SELECT amuniva.command_shared_expense($1, $2, NULL, 'REGISTER', $7, $8,
		  $2, 'Compra', DATE '2026-11-30', $3, 'PERCENT', $4::uuid[], $5::bigint[], $6::bigint[])`

	for _, tc := range []struct {
		total   int64
		weights []int64
	}{
		{1, []int64{0, 5000, 5000}},
		{101, []int64{5000, 0, 5000}},
		{105, []int64{1, 6666, 3333}},
		{100_000_000_000_000, []int64{9999, 1, 0}},
	} {
		shares, err := split.Allocate(tc.total, split.Percent, tc.weights, payerIndex)
		if err != nil {
			t.Fatal(err)
		}
		// A payer with a personal share categorizes it; a payer without one cannot.
		var shareCategory any
		if shares[payerIndex] > 0 {
			shareCategory = category
		}
		id := scalar[pgtype.UUID](t, runtime, register, home, payer, tc.total, members, tc.weights, shares, funding.card, shareCategory)
		stored := scalar[[]int64](t, runtime, `
			SELECT array_agg(a.amount_minor ORDER BY a.member_order)
			FROM amuniva.shared_expense_allocations AS a
			JOIN amuniva.shared_expenses AS e ON e.id = a.expense_id
			WHERE e.public_id = $1`, id)
		if !slices.Equal(stored, shares) {
			t.Fatalf("stored shares %v, Go shares %v", stored, shares)
		}
	}

	weights := make([]int64, 3)
	for index := range weights {
		if index != payerIndex {
			weights[index] = 5000
		}
	}
	oldRounding := make([]int64, 3)
	oldRounding[payerIndex] = 1
	requireSQLState(t, runtime, register, checkViolation, home, payer, int64(1), members, weights, oldRounding, funding.card, category)
}
