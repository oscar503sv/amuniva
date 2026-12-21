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
