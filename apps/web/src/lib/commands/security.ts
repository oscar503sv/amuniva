import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { idempotentWrite } from "../idempotent-write";
import { sessionIdentityQuery } from "../profile";

type Change =
  ApiSchemas["ChangePasswordRequest"] | ApiSchemas["ChangeEmailRequest"];

export async function changeSecurity(client: QueryClient, body: Change) {
  const { userId } = await client.fetchQuery(sessionIdentityQuery);
  const target = "newPassword" in body ? "password" : "email-change";
  // A retry fingerprint over passwords must never be written to browser storage.
  await idempotentWrite(
    client,
    userId + "/security",
    target,
    body,
    async (key) => {
      const params = { header: { "Idempotency-Key": key } };
      if ("newPassword" in body)
        await unwrap(
          await apiClient.POST("/api/v1/me/password", { params, body }),
        );
      else
        await unwrap(
          await apiClient.POST("/api/v1/me/email-change", { params, body }),
        );
    },
    "memory",
  );
}

export async function confirmEmailChange(token: string) {
  await unwrap(
    await apiClient.POST("/api/v1/me/email-change/confirm", {
      body: { token },
    }),
  );
}

export async function revokeSession(sessionId: string) {
  if (sessionId === "others")
    await unwrap(await apiClient.POST("/api/v1/me/sessions/revoke-others"));
  else
    await unwrap(
      await apiClient.DELETE("/api/v1/me/sessions/{sessionId}", {
        params: { path: { sessionId } },
      }),
    );
}

export async function requestDeletion(
  client: QueryClient,
  body: ApiSchemas["AccountDeletionRequest"],
) {
  const { userId } = await client.fetchQuery(sessionIdentityQuery);
  await idempotentWrite(
    client,
    userId + "/security",
    "delete-account",
    body,
    async (key) => {
      await unwrap(
        await apiClient.POST("/api/v1/me/deletion", {
          params: { header: { "Idempotency-Key": key } },
          body,
        }),
      );
    },
    "memory",
  );
}

export async function acceptLegal(
  acceptedLegalVersion: ApiSchemas["LegalVersion"],
) {
  await unwrap(
    await apiClient.POST("/api/v1/me/legal-acceptance", {
      body: { acceptedLegalVersion },
    }),
  );
}
