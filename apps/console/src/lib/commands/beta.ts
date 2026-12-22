import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";

type Change =
  | { action: "invite"; body: ApiSchemas["BetaInput"] }
  | { action: "resend" | "cancel"; invitationId: string };
export async function changeInvitation(change: Change) {
  if (change.action === "invite") {
    await unwrap(
      await apiClient.POST("/console/api/v1/beta-invitations", {
        body: change.body,
      }),
    );
  } else {
    const params = { path: { invitationId: change.invitationId } };
    if (change.action === "resend")
      await unwrap(
        await apiClient.POST(
          "/console/api/v1/beta-invitations/{invitationId}/resend",
          { params },
        ),
      );
    else
      await unwrap(
        await apiClient.POST(
          "/console/api/v1/beta-invitations/{invitationId}/cancel",
          { params },
        ),
      );
  }
  return change.action;
}
