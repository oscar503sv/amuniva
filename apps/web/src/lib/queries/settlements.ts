import { sessionIdentityQuery } from "../profile";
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
export const paymentsPath = "/api/v1/spaces/{spaceId}/reimbursements";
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
    ...sessionIdentityQuery,
    enabled,
    select: (session) => session.userId,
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
