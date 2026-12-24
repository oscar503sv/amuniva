import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
export async function login(email: string, password: string) {
  return unwrap(
    await apiClient.POST("/console/api/v1/login", {
      body: { email, password },
    }),
  );
}
export async function verify(code: string) {
  return unwrap(
    await apiClient.POST("/console/api/v1/verify", { body: { code } }),
  );
}
export async function logout() {
  await unwrap(await apiClient.POST("/console/api/v1/logout"));
}
export async function change(input: ApiSchemas["ConsoleGrant"] | string) {
  if (typeof input === "string")
    await unwrap(
      await apiClient.DELETE("/console/api/v1/roles/{userId}", {
        params: { path: { userId: input } },
      }),
    );
  else
    await unwrap(await apiClient.PUT("/console/api/v1/roles", { body: input }));
}

export async function lookup({
  query,
  household,
}: {
  query: string;
  household: boolean;
}) {
  const body = { query };
  if (household)
    return apiClient
      .POST("/console/api/v1/households/search", { body })
      .then((result) => unwrap(result));
  return apiClient
    .POST("/console/api/v1/users/search", { body })
    .then((result) => unwrap(result));
}

export type AccountAction =
  "SUSPEND" | "REACTIVATE" | "REVOKE_SESSIONS" | "RESEND_VERIFICATION";
export async function manageUser({
  userId,
  action,
  reason,
}: {
  userId: string;
  action: AccountAction;
  reason: string;
}) {
  const params = { path: { userId } };
  switch (action) {
    case "SUSPEND":
      await unwrap(
        await apiClient.POST("/console/api/v1/users/{userId}/suspend", {
          params,
          body: { reason },
        }),
      );
      break;
    case "REACTIVATE":
      await unwrap(
        await apiClient.POST("/console/api/v1/users/{userId}/reactivate", {
          params,
          body: { reason },
        }),
      );
      break;
    case "REVOKE_SESSIONS":
      await unwrap(
        await apiClient.POST("/console/api/v1/users/{userId}/revoke-sessions", {
          params,
        }),
      );
      break;
    case "RESEND_VERIFICATION":
      await unwrap(
        await apiClient.POST(
          "/console/api/v1/users/{userId}/resend-verification",
          { params },
        ),
      );
      break;
  }
  return action;
}
