import type { ApiSchemas } from "@amuniva/api-client";

export const states: ApiSchemas["TicketStatus"][] = [
  "OPEN",
  "PENDING",
  "RESOLVED",
  "CLOSED",
];
export const invitationStates = [
  "PENDING",
  "ACCEPTED",
  "EXPIRED",
  "CANCELLED",
] as const;
export const uuid =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function ticketFilters({
  status,
  assignee,
  cursor,
}: Record<string, unknown>) {
  return {
    status: states.find((s) => s === status),
    assignee:
      typeof assignee === "string" &&
      /^(mine|unassigned|[a-f0-9]{32})$/.test(assignee)
        ? assignee
        : undefined,
    cursor:
      typeof cursor === "string" && uuid.test(cursor) ? cursor : undefined,
  };
}
export function invitationFilters({ status }: Record<string, unknown>) {
  return { status: invitationStates.find((s) => s === status) };
}
