import { errorMessage } from "../../lib/errors";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { forgetPending, pendingKey } from "../../lib/pending-attempts";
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
  | { kind: "create"; body: ApiSchemas["CreateGoalRequest"]; key: string }
  | { kind: "update"; goalId: string; body: ApiSchemas["UpdateGoalRequest"] }
  | {
      kind: "contribute";
      goalId: string;
      body: ApiSchemas["CreateGoalContributionRequest"];
      key: string;
    }
  | { kind: "void"; goalId: string; contributionId: string };

export async function writeGoal(
  client: QueryClient,
  spaceId: string,
  command: GoalCommand,
) {
  switch (command.kind) {
    case "create":
      await unwrap(
        await apiClient.POST(goalsPath, {
          params: {
            path: { spaceId },
            header: { "Idempotency-Key": command.key },
          },
          body: command.body,
        }),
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
      await unwrap(
        await apiClient.POST(goalContributionsPath, {
          params: {
            path: { spaceId, goalId: command.goalId },
            header: { "Idempotency-Key": command.key },
          },
          body: command.body,
        }),
      );
      break;
    case "use": {
      const scope = `personal/${spaceId}`;
      const target = `goal-use:${command.goalId}`;
      const key = await pendingKey(client, scope, target, command.body);
      try {
        await unwrap(
          await apiClient.POST(goalUsesPath, {
            params: {
              path: { spaceId, goalId: command.goalId },
              header: { "Idempotency-Key": key },
            },
            body: command.body,
          }),
        );
        forgetPending(client, scope, target, key);
      } catch (error) {
        if (
          error instanceof ApiError &&
          error.code === "IDEMPOTENCY_KEY_REUSED"
        ) {
          forgetPending(client, scope, target, key);
        }
        throw error;
      }
      break;
    }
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
