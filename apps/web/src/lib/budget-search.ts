const uuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export function activityId(id: unknown) {
  return typeof id === "string" && uuidPattern.test(id) ? id : undefined;
}

export const budgetSearch = (
  search: Record<string, unknown>,
): { events?: string } => ({
  events:
    search.events === "all" ? "all" : activityId(search.events)?.toLowerCase(),
});
