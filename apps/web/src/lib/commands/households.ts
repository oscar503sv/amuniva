import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
export type Command =
  | { kind: "create"; name: string; key: string }
  | { kind: "rename"; spaceId: string; name: string }
  | {
      kind: "role";
      spaceId: string;
      memberId: string;
      role: ApiSchemas["HouseholdMember"]["role"];
    }
  | { kind: "remove"; spaceId: string; memberId: string };

const memberPath = "/api/v1/spaces/{spaceId}/members/{memberId}";

export async function saveHousehold(command: Command) {
  switch (command.kind) {
    case "create":
      await unwrap(
        await apiClient.POST("/api/v1/households", {
          params: { header: { "Idempotency-Key": command.key } },
          body: { name: command.name },
        }),
      );
      return;
    case "rename":
      await unwrap(
        await apiClient.PATCH("/api/v1/spaces/{spaceId}", {
          params: { path: { spaceId: command.spaceId } },
          body: { name: command.name },
        }),
      );
      return;
    case "role":
      await unwrap(
        await apiClient.PATCH(memberPath, {
          params: {
            path: { spaceId: command.spaceId, memberId: command.memberId },
          },
          body: { role: command.role },
        }),
      );
      return;
    case "remove":
      await unwrap(
        await apiClient.DELETE(memberPath, {
          params: {
            path: { spaceId: command.spaceId, memberId: command.memberId },
          },
        }),
      );
  }
}

export async function resendInvitation(spaceId: string, invitationId: string) {
  return unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/invitations/{invitationId}/resend",
      {
        params: {
          path: { spaceId, invitationId },
        },
        body: {},
      },
    ),
  );
}

export async function cancelInvitation(spaceId: string, invitationId: string) {
  return unwrap(
    await apiClient.DELETE(
      "/api/v1/spaces/{spaceId}/invitations/{invitationId}",
      {
        params: {
          path: { spaceId, invitationId },
        },
      },
    ),
  );
}

export async function inviteMember(
  spaceId: string,
  email: string,
  key: string,
) {
  if (!key) throw new Error("Missing invitation key");
  return unwrap(
    await apiClient.POST("/api/v1/spaces/{spaceId}/invitations", {
      params: {
        path: { spaceId },
        header: { "Idempotency-Key": key },
      },
      body: { email },
    }),
  );
}

export async function respondToInvitation(
  invitationId: string,
  accept: boolean,
) {
  return unwrap(
    await apiClient.POST(
      accept
        ? "/api/v1/household-invitations/{invitationId}/accept"
        : "/api/v1/household-invitations/{invitationId}/decline",
      {
        params: { path: { invitationId } },
        body: {},
      },
    ),
  );
}

export async function previewInvitation(token: string) {
  return unwrap(
    await apiClient.POST("/api/v1/household-invitations/preview", {
      body: { token },
    }),
  );
}

export async function respondWithToken(token: string, accept: boolean) {
  return unwrap(
    await apiClient.POST(
      accept
        ? "/api/v1/household-invitations/accept"
        : "/api/v1/household-invitations/decline",
      { body: { token } },
    ),
  );
}

export async function leaveHousehold(spaceId: string) {
  return unwrap(
    await apiClient.DELETE("/api/v1/spaces/{spaceId}/membership", {
      params: { path: { spaceId } },
    }),
  );
}
