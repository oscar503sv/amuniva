import { errorMessage } from "../../lib/errors";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { personalWrite } from "../../lib/idempotent-write";
import type { Message } from "../../lib/messages";
import {
  goalContributionsPath,
  goalPath,
  goalsPath,
  goalUsesPath,
  voidGoalContributionPath,
} from "../../lib/queries/goals";

export type UseGoalCommand = {
  kind: "use";
  goalId: string;
  body: ApiSchemas["CreateGoalUseRequest"];
};

export type GoalCommand =
  | UseGoalCommand
  | { kind: "create"; body: ApiSchemas["CreateGoalRequest"] }
  | { kind: "update"; goalId: string; body: ApiSchemas["UpdateGoalRequest"] }
  | {
      kind: "contribute";
      goalId: string;
      body: ApiSchemas["CreateGoalContributionRequest"];
    }
  | { kind: "void"; goalId: string; contributionId: string };

export async function writeGoal(
  client: QueryClient,
  spaceId: string,
  command: GoalCommand,
) {
  switch (command.kind) {
    case "create":
      await personalWrite(
        client,
        spaceId,
        "goal-create",
        command.body,
        async (key) =>
          unwrap(
            await apiClient.POST(goalsPath, {
              params: { path: { spaceId }, header: { "Idempotency-Key": key } },
              body: command.body,
            }),
          ),
      );
      break;
    case "update":
      await unwrap(
        await apiClient.PATCH(goalPath, {
          params: { path: { spaceId, goalId: command.goalId } },
          body: command.body,
        }),
      );
      break;
    case "contribute":
      await personalWrite(
        client,
        spaceId,
        `goal-contribute:${command.goalId}`,
        command.body,
        async (key) =>
          unwrap(
            await apiClient.POST(goalContributionsPath, {
              params: {
                path: { spaceId, goalId: command.goalId },
                header: { "Idempotency-Key": key },
              },
              body: command.body,
            }),
          ),
      );
      break;
    case "use":
      await personalWrite(
        client,
        spaceId,
        `goal-use:${command.goalId}`,
        command.body,
        async (key) =>
          unwrap(
            await apiClient.POST(goalUsesPath, {
              params: {
                path: { spaceId, goalId: command.goalId },
                header: { "Idempotency-Key": key },
              },
              body: command.body,
            }),
          ),
      );
      break;
    case "void":
      await unwrap(
        await apiClient.POST(voidGoalContributionPath, {
          params: {
            path: {
              spaceId,
              goalId: command.goalId,
              contributionId: command.contributionId,
            },
          },
        }),
      );
      break;
  }
}

export function goalError(error: Error): Message {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "ACCOUNT_ARCHIVED":
        return "goalAccountArchived";
      case "INSUFFICIENT_AVAILABLE":
        return "goalInsufficientAvailable";
      case "INSUFFICIENT_EARMARK":
        return "goalInsufficientEarmark";
      case "GOAL_HAS_EARMARKS":
        return "goalHasEarmarks";
      case "GOAL_PROGRESS_NEGATIVE":
        return "goalNegative";
      case "GOAL_PROGRESS_OVERFLOW":
        return "goalOverflow";
      case "GOAL_FEATURE_CONFLICT":
        return "goalFeatureConflict";
      case "GOAL_STATE_CONFLICT":
        return "goalArchivedError";
      case "IDEMPOTENCY_KEY_REUSED":
        return "goalIdempotency";
      case "VALIDATION_FAILED": {
        const fields = error.details.fields;
        if (Array.isArray(fields) && fields.includes("targetDate"))
          return "goalTargetDatePast";
        if (Array.isArray(fields) && fields.includes("contributionDate"))
          return "goalContributionDateFuture";
        return "invalidInput";
      }
    }
  }
  return errorMessage(error);
}
