import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export type Reminder = ApiSchemas["Reminder"];
export type ReminderList = ApiSchemas["ReminderList"];

export const remindersPath = "/api/v1/spaces/{spaceId}/reminders";

export const reminderKeys = {
  all: (spaceId: string) => ["finance", spaceId, "reminders"] as const,
};

export function useReminders(spaceId: string | undefined, enabled = true) {
  return useQuery({
    queryKey: reminderKeys.all(spaceId ?? ""),
    enabled: Boolean(spaceId) && enabled,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(remindersPath, {
          signal,
          params: { path: { spaceId: spaceId! } },
        }),
      ),
    staleTime: 60_000,
    refetchInterval: 5 * 60_000,
    refetchOnWindowFocus: true,
    retry: false,
  });
}
