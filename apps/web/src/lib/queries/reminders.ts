import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useInfiniteQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";

export type Reminder = ApiSchemas["Reminder"];
export type ReminderList = ApiSchemas["ReminderList"];

export const remindersPath = "/api/v1/spaces/{spaceId}/reminders";

export const reminderKeys = {
  all: (spaceId: string) => ["finance", spaceId, "reminders"] as const,
};

export function isReminderCursorError(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status === 400 &&
    error.code === "VALIDATION_FAILED" &&
    Array.isArray(error.details.fields) &&
    error.details.fields.includes("cursor")
  );
}

export function useReminders(
  spaceId: string | undefined,
  enabled = true,
  onCursorReset?: () => void,
) {
  const queryClient = useQueryClient();
  const queryKey = reminderKeys.all(spaceId ?? "");
  const query = useInfiniteQuery({
    queryKey,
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
  const handledError = useRef<unknown>(undefined);
  useEffect(() => {
    if (!isReminderCursorError(query.error)) return;
    if (handledError.current === query.error) return;
    handledError.current = query.error;
    void queryClient.resetQueries({ queryKey });
    onCursorReset?.();
  }, [query.error, queryClient, queryKey, onCursorReset]);
  return query;
}
