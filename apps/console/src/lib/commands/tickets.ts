import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";

export async function createTicket(body: ApiSchemas["NewTicket"]) {
  return unwrap(await apiClient.POST("/console/api/v1/tickets", { body }));
}

export type Update =
  | ApiSchemas["TicketNote"]
  | ApiSchemas["TicketAssignment"]
  | ApiSchemas["TicketStatusChange"];
export async function updateTicket(ticketId: string, body: Update) {
  const params = { path: { ticketId } };
  if ("note" in body)
    await unwrap(
      await apiClient.POST("/console/api/v1/tickets/{ticketId}/note", {
        params,
        body,
      }),
    );
  else if ("status" in body)
    await unwrap(
      await apiClient.POST("/console/api/v1/tickets/{ticketId}/status", {
        params,
        body,
      }),
    );
  else
    await unwrap(
      await apiClient.POST("/console/api/v1/tickets/{ticketId}/assignee", {
        params,
        body,
      }),
    );
}
