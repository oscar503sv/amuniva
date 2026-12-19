import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import {
  loanDisbursementsPath,
  loanPath,
  loanPaymentsPath,
  occurrenceLoanPaymentPath,
} from "../../lib/queries/loans";

export async function recordLoanPayment(
  spaceId: string,
  accountId: string,
  body: ApiSchemas["LoanPaymentRequest"],
  key: string,
): Promise<ApiSchemas["Movement"]> {
  return unwrap(
    await apiClient.POST(loanPaymentsPath, {
      params: {
        path: { spaceId, accountId },
        header: { "Idempotency-Key": key },
      },
      body,
    }),
  );
}

export async function payOccurrenceLoan(
  spaceId: string,
  occurrenceId: string,
  body: ApiSchemas["LoanPaymentRequest"],
  key: string,
): Promise<void> {
  await unwrap(
    await apiClient.POST(occurrenceLoanPaymentPath, {
      params: {
        path: { spaceId, occurrenceId },
        header: { "Idempotency-Key": key },
      },
      body,
    }),
  );
}

export async function recordLoanDisbursement(
  spaceId: string,
  accountId: string,
  body: ApiSchemas["LoanDisbursementRequest"],
  key: string,
): Promise<ApiSchemas["Movement"]> {
  return unwrap(
    await apiClient.POST(loanDisbursementsPath, {
      params: {
        path: { spaceId, accountId },
        header: { "Idempotency-Key": key },
      },
      body,
    }),
  );
}

export async function updateLoan(
  spaceId: string,
  accountId: string,
  body: ApiSchemas["PatchLoanRequest"],
): Promise<ApiSchemas["Loan"]> {
  return unwrap(
    await apiClient.PATCH(loanPath, {
      params: { path: { spaceId, accountId } },
      body,
    }),
  );
}

export function invalidateLoanFinance(
  queryClient: QueryClient,
  spaceId: string,
) {
  return invalidateSpaceFinance(queryClient, spaceId);
}
