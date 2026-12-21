import { apiClient, unwrap } from "@amuniva/api-client";

type Input = {
  id: string;
  household: boolean;
  grantId?: string;
  reason: string;
  expiresAt?: string;
};

export async function changePlan({
  id,
  household,
  grantId,
  reason,
  expiresAt,
}: Input) {
  if (household) {
    const params = { path: { householdId: id } };
    if (grantId)
      await unwrap(
        await apiClient.POST(
          "/console/api/v1/households/{householdId}/revoke-plus",
          { params, body: { reason, grantId } },
        ),
      );
    else
      await unwrap(
        await apiClient.POST(
          "/console/api/v1/households/{householdId}/grant-plus",
          { params, body: { reason, expiresAt } },
        ),
      );
  } else {
    const params = { path: { userId: id } };
    if (grantId)
      await unwrap(
        await apiClient.POST("/console/api/v1/users/{userId}/revoke-plus", {
          params,
          body: { reason, grantId },
        }),
      );
    else
      await unwrap(
        await apiClient.POST("/console/api/v1/users/{userId}/grant-plus", {
          params,
          body: { reason, expiresAt },
        }),
      );
  }
}
