import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { ApiError } from "@amuniva/api-client";
import { Alert, Button, Card, EmptyState, Select } from "@amuniva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { PageHeader } from "../../layout/page-header";
import { formatPercentage } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import {
  useGoal,
  useGoalContributions,
  useGoals,
} from "../../lib/queries/goals";
import type { Goal, GoalStatus } from "../../lib/queries/goals";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { missingResource } from "../../lib/errors";
import { PersonalSpace, QueryState, ResourceNotFound } from "../finance";
import { moneyStringToMinor } from "../movement-form/amount";
import { formatCivilDate } from "../obligations/dates";
import { goalError, writeGoal } from "./commands";
import type { GoalCommand } from "./commands";
import { GoalDialog } from "./goal-dialog";
import type { GoalDialogAction } from "./goal-dialog";
import "./goals.css";

export function GoalsPage({
  goalId,
  timeZone,
  create,
}: {
  goalId?: string;
  timeZone: string;
  create?: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="goals-page">
      {!goalId && (
        <>
          <PageHeader>{t.goals}</PageHeader>
          <p>{t.goalDeclared}</p>
        </>
      )}
      <PersonalSpace
        fallback={goalId ? <PageHeader>{t.goals}</PageHeader> : undefined}
      >
        {(spaceId) => (
          <GoalWorkspace
            key={`${spaceId}/${goalId ?? ""}/${create ?? false}`}
            spaceId={spaceId}
            goalId={goalId}
            timeZone={timeZone}
            create={create}
          />
        )}
      </PersonalSpace>
    </div>
  );
}

function GoalWorkspace({
  spaceId,
  goalId,
  timeZone,
  create,
}: {
  spaceId: string;
  goalId?: string;
  timeZone: string;
  create?: boolean;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [dialog, setDialog] = useState<GoalDialogAction | undefined>(
    create ? { kind: "create" } : undefined,
  );
  const retry = useRetryWait();
  const keys = useRef(new Map<string, string>());

  function idempotencyKey(kind: "create" | "contribute", body: object) {
    const payload = JSON.stringify([kind, body]);
    const key = keys.current.get(payload) ?? crypto.randomUUID();
    keys.current.set(payload, key);
    return key;
  }

  function forgetKey(command: GoalCommand) {
    if ("key" in command)
      keys.current.delete(JSON.stringify([command.kind, command.body]));
  }

  const invalidate = () => invalidateSpaceFinance(client, spaceId);
  const mutation = useMutation({
    mutationFn: (command: GoalCommand) => writeGoal(spaceId, command),
    retry: false,
    onSuccess: async (_, command) => {
      forgetKey(command);
      await invalidate();
      setDialog(undefined);
    },
    onError: (error, command) => {
      retry.block(error);
      if (error instanceof ApiError && error.code === "IDEMPOTENCY_KEY_REUSED")
        forgetKey(command);
      if (
        error instanceof ApiError &&
        (error.status === 404 ||
          error.code === "GOAL_STATE_CONFLICT" ||
          error.code === "GOAL_FEATURE_CONFLICT")
      ) {
        void invalidate();
      }
    },
  });

  function open(action: GoalDialogAction) {
    mutation.reset();
    setDialog(action);
  }

  function submit(command: GoalCommand) {
    if (mutation.isPending || retry.blocked) return;
    retry.clear();
    mutation.mutate(command);
  }

  function toggleFeatured(goal: Goal) {
    submit({
      kind: "update",
      goalId: goal.id,
      body: { featured: !goal.featured },
    });
  }

  const error = mutation.isError ? goalError(mutation.error) : undefined;
  const retryNotice = <RetryWait wait={retry.wait} />;
  return (
    <>
      {goalId ? (
        <GoalDetail
          spaceId={spaceId}
          goalId={goalId}
          open={open}
          toggleFeatured={toggleFeatured}
          busy={mutation.isPending || retry.blocked}
          reactivate={(goal) =>
            submit({
              kind: "update",
              goalId: goal.id,
              body: { status: "ACTIVE" },
            })
          }
        />
      ) : (
        <GoalList
          spaceId={spaceId}
          create={() => open({ kind: "create" })}
          toggleFeatured={toggleFeatured}
          busy={mutation.isPending || retry.blocked}
        />
      )}
      {dialog ? (
        <GoalDialog
          action={dialog}
          timeZone={timeZone}
          pending={mutation.isPending}
          blocked={retry.blocked}
          error={error}
          retryNotice={retryNotice}
          onSubmit={submit}
          idempotencyKey={idempotencyKey}
          onClose={() => setDialog(undefined)}
        />
      ) : (
        <>
          <Alert>{error && t[error]}</Alert>
          {retryNotice}
        </>
      )}
    </>
  );
}

function GoalList({
  spaceId,
  create,
  toggleFeatured,
  busy,
}: {
  spaceId: string;
  create: () => void;
  toggleFeatured: (goal: Goal) => void;
  busy: boolean;
}) {
  const { t } = useI18n();
  const [status, setStatus] = useState<GoalStatus>("ACTIVE");
  const list = useGoals(spaceId, status);
  return (
    <>
      <div className="goal-actions goal-toolbar">
        <Button onClick={create}>{t.goalNew}</Button>
        <label>
          {t.goalStatus}{" "}
          <Select
            value={status}
            onChange={(event) =>
              setStatus(
                event.target.value === "ARCHIVED" ? "ARCHIVED" : "ACTIVE",
              )
            }
          >
            <option value="ACTIVE">{t.goalActive}</option>
            <option value="ARCHIVED">{t.goalArchived}</option>
          </Select>
        </label>
      </div>
      <QueryState query={list} />
      {list.isSuccess &&
        (list.data.length ? (
          <ul className="goal-grid">
            {list.data.map((goal) => (
              <li key={goal.id}>
                <Card className="goal-card">
                  <h2>
                    <Link to="/app/goals/$goalId" params={{ goalId: goal.id }}>
                      {goal.name}
                    </Link>
                  </h2>
                  {goal.status === "ACTIVE" && (
                    <FeatureGoalButton
                      goal={goal}
                      disabled={busy}
                      onClick={() => toggleFeatured(goal)}
                    />
                  )}
                  <GoalProgress goal={goal} />
                </Card>
              </li>
            ))}
          </ul>
        ) : (
          <EmptyState
            icon="check"
            title={t.goalEmpty}
            description={
              status === "ARCHIVED" ? t.archivedEmptyHint : t.goalEmptyHint
            }
            action={
              status === "ARCHIVED" ? (
                <Button variant="secondary" onClick={() => setStatus("ACTIVE")}>
                  {t.goalActive}
                </Button>
              ) : (
                <Button onClick={create}>{t.goalNew}</Button>
              )
            }
          />
        ))}
    </>
  );
}

function FeatureGoalButton({
  goal,
  disabled,
  onClick,
}: {
  goal: Goal;
  disabled: boolean;
  onClick: () => void;
}) {
  const { t } = useI18n();
  return (
    <Button
      variant="secondary"
      disabled={disabled}
      aria-pressed={goal.featured}
      aria-label={`${t.goalFeatured}: ${goal.name}`}
      onClick={onClick}
    >
      <span aria-hidden="true">{goal.featured ? "★" : "☆"}</span>
    </Button>
  );
}

export function GoalProgress({ goal }: { goal: Goal }) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  const [before, afterProgress = ""] = t.goalProgressOf.split("{progress}");
  const [between, after] = afterProgress.split("{target}");
  const percentage = Math.min(100, Number(goal.percentage));
  return (
    <div className="goal-progress">
      {goal.achieved && <span className="goal-achieved">{t.goalAchieved}</span>}
      <div className="goal-progress-label">
        <span>
          {before}
          {renderMoney(
            moneyStringToMinor(goal.progress, goal.currency),
            locale,
            goal.currency,
          )}
          {between}
          {renderMoney(
            moneyStringToMinor(goal.target, goal.currency),
            locale,
            goal.currency,
          )}
          {after}
        </span>
        {!hidden && <span>{formatPercentage(percentage, locale)}</span>}
      </div>
      {!hidden && (
        <progress
          aria-label={t.goalProgress}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percentage}
          value={percentage}
          max={100}
        />
      )}
      {goal.targetDate && (
        <span>
          {t.goalTargetDate}
          {" · "}
          <time dateTime={goal.targetDate}>
            {formatCivilDate(goal.targetDate, locale)}
          </time>
        </span>
      )}
    </div>
  );
}

function GoalDetail({
  spaceId,
  goalId,
  open,
  reactivate,
  toggleFeatured,
  busy,
}: {
  spaceId: string;
  goalId: string;
  open: (action: GoalDialogAction) => void;
  reactivate: (goal: Goal) => void;
  toggleFeatured: (goal: Goal) => void;
  busy: boolean;
}) {
  const { t } = useI18n();
  const query = useGoal(spaceId, goalId);
  const goal = query.data;
  if (missingResource(query.error))
    return (
      <ResourceNotFound
        back={
          <Link
            className="ui-button ui-button--secondary"
            to="/app/goals"
            search={{ create: undefined }}
          >
            {t.goalBack}
          </Link>
        }
      />
    );
  return (
    <>
      <PageHeader>{t.goals}</PageHeader>
      <p>{t.goalDeclared}</p>
      <Link to="/app/goals" search={{ create: undefined }}>
        {t.goalBack}
      </Link>
      <QueryState query={query} />
      {goal && (
        <>
          <Card className="goal-card">
            <h2>{goal.name}</h2>
            <GoalProgress goal={goal} />
            {goal.note && <p>{goal.note}</p>}
            <div className="goal-actions">
              <Button
                variant="secondary"
                disabled={busy}
                onClick={() => open({ kind: "edit", goal })}
              >
                {t.goalEdit}
              </Button>
              {goal.status === "ACTIVE" ? (
                <>
                  <FeatureGoalButton
                    goal={goal}
                    disabled={busy}
                    onClick={() => toggleFeatured(goal)}
                  />
                  <Button
                    onClick={() => open({ kind: "add", goal })}
                    disabled={busy}
                  >
                    {t.goalAdd}
                  </Button>
                  <Button
                    variant="secondary"
                    onClick={() => open({ kind: "archive", goal })}
                    disabled={busy}
                  >
                    {t.goalArchive}
                  </Button>
                </>
              ) : (
                <Button onClick={() => reactivate(goal)} disabled={busy}>
                  {t.goalReactivate}
                </Button>
              )}
            </div>
          </Card>
          <GoalHistory
            spaceId={spaceId}
            goal={goal}
            onVoid={(contributionId) =>
              open({ kind: "void", goal, contributionId })
            }
            busy={busy}
          />
        </>
      )}
    </>
  );
}

function GoalHistory({
  spaceId,
  goal,
  onVoid,
  busy,
}: {
  spaceId: string;
  goal: Goal;
  onVoid: (contributionId: string) => void;
  busy: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const query = useGoalContributions(spaceId, goal.id);
  const contributions =
    query.data?.pages.flatMap((page) => page.contributions) ?? [];
  return (
    <Card className="goal-card">
      <h3>{t.goalHistory}</h3>
      <QueryState query={query} />
      {query.data &&
        (contributions.length ? (
          <ul className="goal-history">
            {contributions.map((row) => (
              <li key={row.id}>
                <div>
                  <strong>
                    {row.kind === "CONTRIBUTION"
                      ? t.goalContribution
                      : t.goalWithdrawal}
                  </strong>
                  {" · "}
                  <time dateTime={row.contributionDate}>
                    {formatCivilDate(row.contributionDate, locale)}
                  </time>
                  {row.note && <p>{row.note}</p>}
                </div>
                <span>
                  {renderMoney(
                    moneyStringToMinor(row.amount, goal.currency),
                    locale,
                    goal.currency,
                  )}
                </span>
                {row.voidedAt ? (
                  <span>{t.goalVoided}</span>
                ) : (
                  goal.status === "ACTIVE" && (
                    <Button
                      variant="secondary"
                      onClick={() => onVoid(row.id)}
                      disabled={busy}
                    >
                      {t.goalVoid}
                    </Button>
                  )
                )}
              </li>
            ))}
          </ul>
        ) : (
          <p>{t.goalHistoryEmpty}</p>
        ))}
      {query.hasNextPage && (
        <Button
          variant="secondary"
          onClick={() => void query.fetchNextPage()}
          busy={query.isFetchingNextPage}
        >
          {t.goalLoadMore}
        </Button>
      )}
    </Card>
  );
}
