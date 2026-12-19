import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export type Loan = ApiSchemas["Loan"];
export type LoanSuggestion = ApiSchemas["LoanSuggestion"];
export type LoanSchedule = ApiSchemas["LoanSchedule"];

export const loanPath = "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan";
export const loanSuggestionPath =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan/suggestion";
export const loanSchedulePath =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan/schedule";
export const loanPaymentsPath =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan/payments";
export const loanDisbursementsPath =
  "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan/disbursements";
export const occurrenceLoanPaymentPath =
  "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/loan-payment";

export const loanKeys = {
  all: (spaceId: string, accountId: string) =>
    ["finance", spaceId, "loans", accountId] as const,
  detail: (spaceId: string, accountId: string) =>
    [...loanKeys.all(spaceId, accountId), "detail"] as const,
  suggestion: (spaceId: string, accountId: string, date: string) =>
    [...loanKeys.all(spaceId, accountId), "suggestion", date] as const,
  schedule: (spaceId: string, accountId: string) =>
    [...loanKeys.all(spaceId, accountId), "schedule"] as const,
};

export function useLoan(spaceId: string, accountId: string, enabled = true) {
  return useQuery({
    queryKey: loanKeys.detail(spaceId, accountId),
    enabled: Boolean(spaceId && accountId) && enabled,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(loanPath, {
          signal,
          params: { path: { spaceId, accountId } },
        }),
      ),
    retry: false,
  });
}

export function useLoanSuggestion(
  spaceId: string,
  accountId: string,
  date: string,
  enabled = true,
) {
  return useQuery({
    queryKey: loanKeys.suggestion(spaceId, accountId, date),
    enabled: Boolean(spaceId && accountId && date) && enabled,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(loanSuggestionPath, {
          signal,
          params: { path: { spaceId, accountId }, query: { date } },
        }),
      ),
    retry: false,
  });
}

export function useLoanSchedule(
  spaceId: string,
  accountId: string,
  enabled = false,
) {
  return useQuery({
    queryKey: loanKeys.schedule(spaceId, accountId),
    enabled: Boolean(spaceId && accountId) && enabled,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(loanSchedulePath, {
          signal,
          params: { path: { spaceId, accountId } },
        }),
      ),
    retry: false,
  });
}
