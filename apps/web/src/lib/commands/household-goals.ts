import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { personalWrite } from "../idempotent-write";
import {
  homeGoalsPath,
  homeGoalPath,
  homeDepositPath,
  homeUsePath,
} from "../queries/household-goals";
export type HomeCommand =
  | { kind: "create"; body: ApiSchemas["HouseholdGoalInput"] }
  | {
      kind: "edit";
      goalId: string;
      body: ApiSchemas["HouseholdGoalInput"] & {
        status: ApiSchemas["GoalStatus"];
      };
    }
  | {
      kind: "fund";
      goalId: string;
      body: ApiSchemas["HouseholdGoalContribution"];
    }
  | { kind: "pay"; goalId: string; body: ApiSchemas["HouseholdGoalUse"] };

export async function writeHomeGoal(
  client: QueryClient,
  spaceId: string,
  command: HomeCommand,
) {
  if (command.kind === "edit")
    return unwrap(
      await apiClient.PUT(homeGoalPath, {
        params: { path: { spaceId, goalId: command.goalId } },
        body: command.body,
      }),
    );
  const goalId = command.kind === "create" ? "" : command.goalId;
  return personalWrite(
    client,
    spaceId,
    `household-goal-${command.kind}:${goalId}`,
    command.body,
    async (key) => {
      const header = { "Idempotency-Key": key };
      const params = { path: { spaceId, goalId }, header };
      switch (command.kind) {
        case "create":
          return unwrap(
            await apiClient.POST(homeGoalsPath, {
              params: { path: { spaceId }, header },
              body: command.body,
            }),
          );
        case "fund":
          return unwrap(
            await apiClient.POST(homeDepositPath, {
              params,
              body: command.body,
            }),
          );
        case "pay":
          return unwrap(
            await apiClient.POST(homeUsePath, { params, body: command.body }),
          );
      }
    },
  );
}
