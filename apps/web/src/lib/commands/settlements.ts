import { apiClient, unwrap } from "@amuniva/api-client";
import {
  paymentsPath,
  type Registration,
  type Command,
} from "../queries/settlements";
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
