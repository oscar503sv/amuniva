import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export type Payment = ApiSchemas["HouseholdReimbursement"];
export type Position = ApiSchemas["HouseholdPairBalance"];
export type Registration = ApiSchemas["ReimbursementRegistration"];
export type Command = ApiSchemas["ReimbursementCommand"];

export const personalBalancesKey = ["personal-household-balances"] as const;
export const settlementKey = (spaceId: string) =>
  ["household-settlements", spaceId] as const;
const balancesPath = "/api/v1/spaces/{spaceId}/shared-expenses/balances";
const paymentsPath = "/api/v1/spaces/{spaceId}/reimbursements";
const personalPath = "/api/v1/me/household-balances";

export function usePersonalBalances() {
  return useQuery({
    queryKey: personalBalancesKey,
    queryFn: async ({ signal }) =>
      unwrap(await apiClient.GET(personalPath, { signal })),
    retry: false,
  });
}

export function useSettlementIdentity(enabled = true) {
  return useQuery({
    queryKey: ["session", "settlement-identity"],
    enabled,
    queryFn: async ({ signal }) =>
      unwrap(await apiClient.GET("/api/v1/auth/session", { signal })),
    select: (session) => session.userId,
    staleTime: Infinity,
    retry: false,
  });
}

export function useHouseholdBalances(spaceId: string) {
  return useQuery({
    queryKey: [...settlementKey(spaceId), "balances"],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(balancesPath, {
          signal,
          params: { path: { spaceId } },
        }),
      ),
    retry: false,
  });
}

export function useHouseholdPayments(spaceId: string) {
  return useQuery({
    queryKey: [...settlementKey(spaceId), "payments"],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(paymentsPath, {
          signal,
          params: { path: { spaceId } },
        }),
      ),
    retry: false,
  });
}

export async function writePayment(
  householdId: string,
  personal: boolean,
  key: string,
  request: { body: Registration } | { id: string; body: Command },
) {
  const header = { "Idempotency-Key": key };
  if ("id" in request) {
    const reimbursementId = request.id;
    return unwrap(
      personal
        ? await apiClient.POST(
            "/api/v1/me/household-balances/{householdId}/reimbursements/{reimbursementId}/commands",
            {
              params: { path: { householdId, reimbursementId }, header },
              body: request.body,
            },
          )
        : await apiClient.POST(
            "/api/v1/spaces/{spaceId}/reimbursements/{reimbursementId}/commands",
            {
              params: {
                path: { spaceId: householdId, reimbursementId },
                header,
              },
              body: request.body,
            },
          ),
    );
  }
  return unwrap(
    personal
      ? await apiClient.POST(
          "/api/v1/me/household-balances/{householdId}/reimbursements",
          {
            params: { path: { householdId }, header },
            body: request.body,
          },
        )
      : await apiClient.POST(paymentsPath, {
          params: { path: { spaceId: householdId }, header },
          body: request.body,
        }),
  );
}
