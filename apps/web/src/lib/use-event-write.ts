import { ApiError } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { eventLabels } from "./catalogs/events";
import { writeEvent, type EventCommand } from "./commands/events";
import { errorMessage } from "./errors";
import { useI18n } from "./i18n";
import { invalidateSpaceFinance } from "./queries/finance";
import { spacePlanKey } from "./queries/plan";
import { useRetryWait } from "./retry-wait";
import { useWriteMutation } from "./use-write-mutation";

export function useEventWrite(spaceId: string, household = false) {
  const client = useQueryClient();
  const { locale, t } = useI18n();
  const labels = eventLabels[locale];
  const retry = useRetryWait();
  const refresh = async () => {
    await Promise.all([
      invalidateSpaceFinance(client, spaceId),
      client.invalidateQueries({ queryKey: spacePlanKey(spaceId) }),
    ]);
  };
  const write = useWriteMutation({
    mutationFn: (command: EventCommand) => writeEvent(client, spaceId, command),
    retry: false,
    onSuccess: async (_, command) => {
      retry.clear();
      if (command.kind !== "delete") await refresh();
    },
    onError: async (error) => {
      retry.block(error);
      if (
        error instanceof ApiError &&
        (error.status === 404 || error.status === 409)
      )
        await refresh();
    },
  });
  const code = write.error instanceof ApiError ? write.error.code : undefined;
  const messages: Record<string, string> = {
    PLAN_LIMIT_REACHED: labels.limit,
    EVENT_BUDGET_ARCHIVED: labels.locked,
    EVENT_EXPENSE_SHARED: labels.shared,
    EVENT_EXPENSE_INELIGIBLE: household
      ? labels.sharedIneligible
      : labels.ineligible,
    BUDGET_VERSION_CONFLICT: labels.conflict,
  };
  return {
    ...write,
    refresh,
    blocked: retry.blocked,
    wait: retry.wait,
    limitReached: code === "PLAN_LIMIT_REACHED",
    conflict: code === "BUDGET_VERSION_CONFLICT",
    message:
      write.error && !retry.wait
        ? (messages[code ?? ""] ?? t[errorMessage(write.error)])
        : undefined,
  };
}
