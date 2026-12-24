import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { personalWrite } from "../idempotent-write";
import {
  eventLinkPath,
  eventPath,
  eventsPath,
  type EventBudget,
} from "../queries/events";

export type EventCommand =
  | { kind: "create"; body: ApiSchemas["EventBudgetInput"] }
  | {
      kind: "update";
      event: EventBudget;
      body: ApiSchemas["EventBudgetUpdate"];
    }
  | { kind: "delete"; event: EventBudget }
  | { kind: "assign" | "remove"; budgetId: string; transactionId: string };

export async function writeEvent(
  client: QueryClient,
  spaceId: string,
  command: EventCommand,
) {
  switch (command.kind) {
    case "create": {
      const { body } = command;
      return personalWrite(client, spaceId, "event-budget", body, async (key) =>
        unwrap(
          await apiClient.POST(eventsPath, {
            params: { path: { spaceId }, header: { "Idempotency-Key": key } },
            body,
          }),
        ),
      );
    }
    case "update":
    case "delete": {
      const params = {
        path: { spaceId, budgetId: command.event.id },
        header: { "Budget-Version": command.event.version },
      };
      if (command.kind === "delete")
        await unwrap(await apiClient.DELETE(eventPath, { params }));
      else
        await unwrap(
          await apiClient.PUT(eventPath, { params, body: command.body }),
        );
      break;
    }
    case "assign":
    case "remove": {
      const params = {
        path: {
          spaceId,
          budgetId: command.budgetId,
          transactionId: command.transactionId,
        },
      };
      if (command.kind === "assign")
        await unwrap(await apiClient.PUT(eventLinkPath, { params }));
      else await unwrap(await apiClient.DELETE(eventLinkPath, { params }));
      break;
    }
  }
}
