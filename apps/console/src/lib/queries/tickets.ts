import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";

export type Filters = {
  status?: ApiSchemas["TicketStatus"];
  assignee?: string;
  cursor?: string;
};
export function tickets(query: Filters) {
  return queryOptions({
    queryKey: ["console", "tickets", query],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/console/api/v1/tickets", {
          params: { query },
          signal,
        }),
      ),
    gcTime: 0,
    retry: false,
  });
}
export function ticket(ticketId: string, cursor?: string) {
  return queryOptions({
    queryKey: ["console", "ticket", ticketId, cursor],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/console/api/v1/tickets/{ticketId}", {
          params: { path: { ticketId }, query: { cursor } },
          signal,
        }),
      ),
    gcTime: 0,
    retry: false,
  });
}

export function team(userId: string, enabled: boolean) {
  return queryOptions({
    queryKey: ["console", "ticket-staff", userId],
    queryFn: async ({ signal }) =>
      unwrap(await apiClient.GET("/console/api/v1/ticket-staff", { signal })),
    enabled,
    retry: false,
    gcTime: 0,
  });
}
