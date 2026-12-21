import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";

import { idempotentWrite } from "../idempotent-write";
import { sessionIdentityQuery } from "../profile";

export type FactorAction = "setup" | "confirm" | "regenerate" | "disable";
export async function manageFactor(
  client: QueryClient,
  action: FactorAction,
  data: FormData,
) {
  const { userId } = await client.fetchQuery(sessionIdentityQuery);
  const currentPassword = String(data.get("currentPassword") ?? "");
  const code = String(data.get("code") ?? "").trim();
  const body =
    action === "setup"
      ? { currentPassword }
      : action === "confirm"
        ? { code }
        : { currentPassword, code };
  return idempotentWrite<
    ApiSchemas["TotpSecret"] | ApiSchemas["RecoveryCodes"] | undefined
  >(
    client,
    userId + "/security",
    "totp/" + action,
    body,
    async (key) => {
      const params = { header: { "Idempotency-Key": key } };
      switch (action) {
        case "setup":
          return unwrap(
            await apiClient.POST("/api/v1/me/totp/setup", {
              params,
              body: { currentPassword },
            }),
          );
        case "confirm":
          return unwrap(
            await apiClient.POST("/api/v1/me/totp/confirm", {
              params,
              body: { code },
            }),
          );
        case "regenerate":
          return unwrap(
            await apiClient.POST("/api/v1/me/totp/regenerate", {
              params,
              body: { currentPassword, code },
            }),
          );
        case "disable":
          await unwrap(
            await apiClient.POST("/api/v1/me/totp/disable", {
              params,
              body: { currentPassword, code },
            }),
          );
          return undefined;
      }
    },
    "memory",
  );
}
