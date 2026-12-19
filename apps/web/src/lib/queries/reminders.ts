import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useInfiniteQuery } from "@tanstack/react-query";

export type Reminder = ApiSchemas["Reminder"];
export type ReminderList = ApiSchemas["ReminderList"];

export const remindersPath = "/api/v1/spaces/{spaceId}/reminders";

export const reminderKeys = {
  all: (spaceId: string) => ["finance", spaceId, "reminders"] as const,
};

export function useReminders(spaceId: string | undefined, enabled = true) {
  return useInfiniteQuery({
    queryKey: reminderKeys.all(spaceId ?? ""),
    enabled: Boolean(spaceId) && enabled,
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ signal, pageParam }) =>
      unwrap(
        await apiClient.GET(remindersPath, {
          signal,
          params: {
            path: { spaceId: spaceId! },
            query: { cursor: pageParam },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    staleTime: 60_000,
    refetchInterval: 5 * 60_000,
    refetchOnWindowFocus: true,
    retry: false,
  });
}
