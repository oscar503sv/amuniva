import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { ApiError } from "@amuniva/api-client";
import {
  type DialogHandle,
  Alert,
  Button,
  Card,
  EmptyState,
  Icon,
  Select,
} from "@amuniva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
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
import { useAccounts } from "../../lib/queries/accounts";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { missingResource } from "../../lib/errors";
import { PersonalSpace, QueryState, ResourceNotFound } from "../finance";
import { moneyStringToMinor } from "../movement-form/amount";
import { todayInTimeZone } from "../movement-form/date";
import { formatCivilDate } from "../obligations/dates";
import { goalError, writeGoal } from "./commands";
import type { GoalCommand } from "./commands";
import { GoalDialog } from "./goal-dialog";
import type { GoalDialogAction } from "./goal-dialog";
import { GoalUseDialog } from "./goal-use-dialog";
import "./goals.css";

type GoalAction = GoalDialogAction | { kind: "use"; goal: Goal };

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
  const dialogRef = useRef<DialogHandle>(null);
  const [dialog, setDialog] = useState<GoalAction | undefined>(
    create ? { kind: "create" } : undefined,
  );
  const [useRecorded, setUseRecorded] = useState(false);
  const useStatus = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (useRecorded) useStatus.current?.focus();
  }, [useRecorded]);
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
    mutationFn: (command: GoalCommand) => writeGoal(client, spaceId, command),
    retry: false,
    onSuccess: async (_, command) => {
      forgetKey(command);
      await invalidate();
      if (command.kind === "use") {
        dialogRef.current?.close(() => {
          setDialog(undefined);
          setUseRecorded(true);
        });
      } else {
        dialogRef.current?.close();
      }
    },
    onError: (error, command) => {
      retry.block(error);
      if (error instanceof ApiError && error.code === "IDEMPOTENCY_KEY_REUSED")
        forgetKey(command);
      if (
        error instanceof ApiError &&
        (error.status === 404 ||
          error.code === "GOAL_STATE_CONFLICT" ||
          error.code === "ACCOUNT_ARCHIVED" ||
          error.code === "NO_EARMARK" ||
          error.code === "INSUFFICIENT_AVAILABLE" ||
          error.code === "GOAL_HAS_EARMARKS" ||
          error.code === "GOAL_FEATURE_CONFLICT")
      ) {
        void invalidate();
      }
    },
  });

  function open(action: GoalAction) {
    mutation.reset();
    setUseRecorded(false);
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
  const today = todayInTimeZone(timeZone);
  return (
    <>
      {goalId ? (
        <GoalDetail
          spaceId={spaceId}
          goalId={goalId}
          today={today}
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
          today={today}
          create={() => open({ kind: "create" })}
          toggleFeatured={toggleFeatured}
          busy={mutation.isPending || retry.blocked}
        />
      )}
      {useRecorded && (
        <p ref={useStatus} role="status" tabIndex={-1}>
          {t.goalUseRecorded}
        </p>
      )}
      {dialog?.kind === "use" ? (
        <GoalUseDialog
          ref={dialogRef}
          goal={dialog.goal}
          spaceId={spaceId}
          today={today}
          pending={mutation.isPending}
          blocked={retry.blocked}
          error={mutation.error}
          retryNotice={retryNotice}
          onSubmit={submit}
          onChange={mutation.reset}
          onClose={() => setDialog(undefined)}
        />
      ) : dialog ? (
        <GoalDialog
          ref={dialogRef}
          action={dialog}
          spaceId={spaceId}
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
  today,
  create,
  toggleFeatured,
  busy,
}: {
  spaceId: string;
  today: string;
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
                  <header className="goal-card__header">
                    <h2>
                      <Link
                        to="/app/goals/$goalId"
                        params={{ goalId: goal.id }}
                      >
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
                  </header>
                  <GoalProgress goal={goal} today={today} />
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
      variant="quiet"
      className="goal-feature-button"
      disabled={disabled}
      aria-pressed={goal.featured}
      aria-label={`${t.goalFeatured}: ${goal.name}`}
      onClick={onClick}
    >
      <Icon name="star" />
    </Button>
  );
}

export function GoalProgress({ goal, today }: { goal: Goal; today: string }) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  const [before, afterProgress = ""] = t.goalProgressOf.split("{progress}");
  const [between, after] = afterProgress.split("{target}");
  const percentage = Math.min(100, Math.max(0, Number(goal.percentage) || 0));
  const percentageLabel = formatPercentage(percentage, locale);
  const used = moneyStringToMinor(goal.used, goal.currency);
  const overdue =
    !goal.achieved && goal.targetDate !== null && goal.targetDate < today;
  return (
    <div className="goal-progress">
      <div className="goal-progress__summary">
        <p className="goal-progress__amounts">
          <strong className="goal-progress__current">
            {before}
            {renderMoney(
              moneyStringToMinor(goal.progress, goal.currency),
              locale,
              goal.currency,
            )}
          </strong>
          <span className="goal-progress__target">
            {between}
            {renderMoney(
              moneyStringToMinor(goal.target, goal.currency),
              locale,
              goal.currency,
            )}
            {after}
          </span>
        </p>
        <div className="goal-progress__meta">
          {!hidden && (
            <span className="goal-progress__percentage">{percentageLabel}</span>
          )}
          {goal.achieved && (
            <span className="goal-achieved">{t.goalAchieved}</span>
          )}
        </div>
      </div>
      {!hidden && (
        <progress
          className="goal-progress__bar"
          aria-label={t.goalProgress}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percentage}
          aria-valuetext={percentageLabel}
          value={percentage}
          max={100}
        />
      )}
      {BigInt(used) > 0n && (
        <p>
          {t.goalUsed} · {renderMoney(used, locale, goal.currency)}
        </p>
      )}
      {goal.targetDate && (
        <p
          className={`goal-target-date${overdue ? " goal-target-date--overdue" : ""}`}
        >
          <Icon name="calendar" />
          <span>
            {t.goalTargetDate}
            {" · "}
            <time dateTime={goal.targetDate}>
              {formatCivilDate(goal.targetDate, locale)}
            </time>
          </span>
          {overdue && (
            <>
              <span aria-hidden="true">·</span>
              <span className="goal-overdue">{t.goalOverdue}</span>
            </>
          )}
        </p>
      )}
    </div>
  );
}

function GoalDetail({
  spaceId,
  goalId,
  today,
  open,
  reactivate,
  toggleFeatured,
  busy,
}: {
  spaceId: string;
  goalId: string;
  today: string;
  open: (action: GoalAction) => void;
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
            <header className="goal-card__header">
              <h2>{goal.name}</h2>
              {goal.status === "ACTIVE" && (
                <FeatureGoalButton
                  goal={goal}
                  disabled={busy}
                  onClick={() => toggleFeatured(goal)}
                />
              )}
            </header>
            <GoalProgress goal={goal} today={today} />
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
                  <Button
                    onClick={() => open({ kind: "add", goal })}
                    disabled={busy}
                  >
                    {t.goalAdd}
                  </Button>
                  {goal.earmarks.length > 0 && (
                    <Button
                      variant="secondary"
                      onClick={() => open({ kind: "use", goal })}
                      disabled={busy}
                    >
                      {t.goalUseAction}
                    </Button>
                  )}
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
          {goal.earmarks.length > 0 && <GoalEarmarks goal={goal} />}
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

function GoalEarmarks({ goal }: { goal: Goal }) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  return (
    <Card className="goal-card">
      <h3>{t.goalEarmarkAccounts}</h3>
      <ul className="goal-history">
        {goal.earmarks.map((earmark) => (
          <li key={earmark.accountId}>
            <Link
              to="/app/accounts/$accountId"
              params={{ accountId: earmark.accountId }}
            >
              {earmark.accountName}
            </Link>
            <span>
              {renderMoney(
                moneyStringToMinor(earmark.amount, goal.currency),
                locale,
                goal.currency,
              )}
            </span>
            {earmark.overdrawn && <span>{t.goalOverdrawn}</span>}
          </li>
        ))}
      </ul>
    </Card>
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
  const accounts = useAccounts(spaceId, "ALL");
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
                      : row.kind === "USE"
                        ? t.goalUsed
                        : t.goalWithdrawal}
                  </strong>
                  {" · "}
                  <time dateTime={row.contributionDate}>
                    {formatCivilDate(row.contributionDate, locale)}
                  </time>
                  <p>
                    {row.accountId
                      ? (accounts.data?.find(
                          (account) => account.id === row.accountId,
                        )?.name ?? t.account)
                      : t.goalLegacy}
                  </p>
                  {row.note && <p>{row.note}</p>}
                  {row.movementId && (
                    <Link
                      to="/app/activity"
                      search={{ movementId: row.movementId }}
                    >
                      {t.goalUseViewMovement}
                    </Link>
                  )}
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
                  row.kind !== "USE" &&
                  (goal.status === "ACTIVE" || row.accountId === null) && (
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
