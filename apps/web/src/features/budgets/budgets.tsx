import { Link } from "@tanstack/react-router";
import { eventLabels } from "../../lib/catalogs/events";
import { EventBudgets } from "./event-budgets";
import type { ApiSchemas } from "@amuniva/api-client";
import { invalidateSpaceFinance } from "../../lib/queries/finance";

import { PageHeader } from "../../layout/page-header";
import { ApiError } from "@amuniva/api-client";
import {
  type DialogHandle,
  Alert,
  Button,
  Card,
  EmptyState,
  Icon,
} from "@amuniva/ui";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { useQueryClient } from "@tanstack/react-query";

import { useEffect, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { pastBudgetLabels } from "../../lib/catalogs/past-budget";
import { budgetKeys, useBudgetMonth } from "../../lib/queries/budgets";
import { useHouseholdSpace } from "../../lib/queries/spaces";
import { HouseholdSpending } from "./household-spending";
import { useCategories } from "../../lib/queries/categories";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { PersonalSpace, QueryState } from "../finance";
import { BudgetDialog } from "./budget-dialog";
import type { BudgetEdit } from "./budget-dialog";
import { BudgetCategories, BudgetSummary } from "./budget-summary";
import { budgetError, writeBudget } from "../../lib/commands/budgets";
import type { BudgetCommand } from "../../lib/commands/budgets";
import { currentPeriod, shiftPeriod } from "./period";
import "./budgets.css";

function BudgetNav({
  events,
  household = false,
}: {
  events?: string;
  household?: boolean;
}) {
  const { t, locale } = useI18n();
  const labels = eventLabels[locale];
  const to = household ? "/app/household/budgets" : "/app/budgets";
  return (
    <nav className="event-nav" aria-label={t.budgets}>
      <Link
        to={to}
        search={{}}
        activeOptions={{ exact: true }}
        aria-current={!events ? "page" : undefined}
      >
        {labels.monthly}
      </Link>
      <Link
        to={to}
        search={{ events: "all" }}
        aria-current={events ? "page" : undefined}
      >
        {labels.title}
      </Link>
    </nav>
  );
}

export function BudgetsPage({
  timeZone,
  events,
}: {
  timeZone: string;
  events?: string;
}) {
  const { t, locale } = useI18n();
  const labels = eventLabels[locale];
  const detail = events && events !== "all";
  return (
    <div className="budget-page">
      <PageHeader key={events} back={detail ? "events" : undefined}>
        {detail ? labels.title : t.budgets}
      </PageHeader>
      {!detail && <BudgetNav events={events} />}
      <PersonalSpace>
        {(spaceId, currency) =>
          events ? (
            <EventBudgets
              key={events + spaceId}
              spaceId={spaceId}
              id={events}
            />
          ) : (
            <BudgetMonth
              key={spaceId}
              spaceId={spaceId}
              currency={currency}
              timeZone={timeZone}
            />
          )
        }
      </PersonalSpace>
    </div>
  );
}

export function HouseholdBudgetsPage({
  timeZone,
  events,
}: {
  timeZone: string;
  events?: string;
}) {
  const detail = events && events !== "all";
  const { t, locale } = useI18n();
  const home = useHouseholdSpace({ revalidate: true });
  return (
    <div className="budget-page household-budget">
      <PageHeader
        key={events}
        back={detail ? "householdEvents" : "household"}
        actions={null}
      >
        {detail ? eventLabels[locale].title : t.householdBudget}
      </PageHeader>
      <QueryState query={home} layout="page" />
      {home.isSuccess &&
        (home.data ? (
          <>
            {!detail && <BudgetNav events={events} household />}
            {events ? (
              <EventBudgets
                key={events + home.data.id}
                id={events}
                spaceId={home.data.id}
                householdRole={home.data.role}
              />
            ) : (
              <BudgetMonth
                key={home.data.id}
                spaceId={home.data.id}
                currency={home.data.currencyCode}
                timeZone={timeZone}
                household
              />
            )}
          </>
        ) : (
          <EmptyState icon="household" title={t.householdEmpty} />
        ))}
    </div>
  );
}

function isHouseholdDetail(
  budget: ApiSchemas["BudgetDetail"],
): budget is ApiSchemas["HouseholdBudgetDetail"] {
  return "version" in budget && "categories" in budget;
}

function BudgetMonth({
  spaceId,
  currency,
  timeZone,
  household = false,
}: {
  household?: boolean;
  spaceId: string;
  currency: string;
  timeZone: string;
}) {
  const { t, locale } = useI18n();
  const current = currentPeriod(timeZone);
  const earliest = shiftPeriod(current, -60);
  const latest = shiftPeriod(current, 12);
  const [selected, setSelected] = useState<string>();
  const period = selected
    ? selected < earliest
      ? earliest
      : selected > latest
        ? latest
        : selected
    : current;
  const label = new Intl.DateTimeFormat(locale, {
    month: "long",
    year: "numeric",
    timeZone: "UTC",
  }).format(new Date(period + "-01T00:00:00Z"));
  const past = period < current ? pastBudgetLabels[locale] : undefined;
  const scope = household ? "household" : "personal";
  const { month, detail } = useBudgetMonth(spaceId, period, scope);
  const categories = useCategories(
    !household && month.data ? spaceId : undefined,
    "EXPENSE",
  );
  const budget =
    month.isSuccess && month.data && detail.isSuccess ? detail.data : undefined;
  const shared =
    household && budget && isHouseholdDetail(budget) ? budget : undefined;
  const availableCategories = household
    ? shared?.categories.map(({ id, code }) => ({
        id,
        name: t[`budget${code}`],
        kind: "EXPENSE" as const,
        active: true,
      }))
    : categories.data;
  const unassigned =
    availableCategories?.filter(
      (category) =>
        category.kind === "EXPENSE" &&
        category.active &&
        !budget?.allocations.some(
          (allocation) => allocation.categoryId === category.id,
        ),
    ) ?? [];
  const dialogRef = useRef<DialogHandle>(null);
  const [edit, setEdit] = useState<BudgetEdit & { version?: string }>();
  const [saveCount, setSaveCount] = useState(0);
  const [saved, setSaved] = useState(false);
  const monthHeading = useRef<HTMLHeadingElement>(null);
  const client = useQueryClient();
  const retry = useRetryWait();
  const invalidate = () =>
    household
      ? client.invalidateQueries({ queryKey: budgetKeys.all(spaceId, scope) })
      : invalidateSpaceFinance(client, spaceId);
  const mutation = useWriteMutation({
    mutationFn: (command: BudgetCommand) =>
      writeBudget(
        client,
        spaceId,
        command,
        household
          ? { version: edit ? edit.version : shared?.version }
          : undefined,
      ),
    retry: false,
    onError: async (error) => {
      retry.block(error);
      if (
        error instanceof ApiError &&
        (error.status === 404 ||
          error.code === "BUDGET_PERIOD_EXISTS" ||
          error.code === "BUDGET_VERSION_CONFLICT")
      ) {
        await invalidate();
        if (household && dialogRef.current) {
          dialogRef.current.close(() => {
            setEdit(undefined);
            setSaveCount((count) => count + 1);
          });
        }
      }
    },
    onSuccess: async (_, command) => {
      await invalidate();
      function finishSave() {
        setEdit(undefined);
        setSaved(true);
        if (
          command.kind === "create" ||
          command.kind === "delete" ||
          command.kind === "remove" ||
          (command.kind === "assign" &&
            edit?.kind === "assign" &&
            !edit.categoryId)
        ) {
          setSaveCount((count) => count + 1);
        }
      }

      if (dialogRef.current) dialogRef.current.close(finishSave);
      else finishSave();
    },
  });

  useEffect(() => {
    if (saveCount) monthHeading.current?.focus({ preventScroll: true });
  }, [saveCount]);

  function submit(command: BudgetCommand) {
    if (mutation.isPending || retry.blocked) return;
    retry.clear();
    setSaved(false);
    mutation.mutate(command);
  }

  function changeMonth(next?: string) {
    setSelected(next);
    if (!next) monthHeading.current?.focus();
    mutation.reset();
    setSaved(false);
  }

  const editing = {
    disabled: mutation.isPending || retry.blocked,
    onEdit: (next: BudgetEdit) => {
      mutation.reset();
      retry.clear();
      // Keep the revision seen when editing began, even after a background refetch.
      setEdit({ ...next, version: shared?.version });
    },
  };
  const error =
    mutation.isError && !retry.wait ? budgetError(mutation.error) : undefined;
  const notice = <RetryWait wait={retry.wait} />;
  return (
    <>
      <div className="budget-calendar">
        <div className="budget-month">
          <Button
            variant="secondary"
            aria-label={t.budgetPrevious}
            disabled={period <= earliest || mutation.isPending}
            onClick={() => changeMonth(shiftPeriod(period, -1))}
          >
            <Icon name="previous" />
          </Button>
          <h2 ref={monthHeading} tabIndex={-1} aria-live="polite">
            <time dateTime={period}>{label}</time>
          </h2>
          <Button
            variant="secondary"
            aria-label={t.budgetNext}
            disabled={period >= latest || mutation.isPending}
            onClick={() => changeMonth(shiftPeriod(period, 1))}
          >
            <Icon name="next" />
          </Button>
        </div>
        {period !== current && (
          <Button
            variant="quiet"
            icon="calendar"
            disabled={mutation.isPending}
            onClick={() => changeMonth()}
          >
            {t.budgetCurrent}
          </Button>
        )}
      </div>
      {!edit && (
        <>
          <Alert>{error ? t[error.message] : undefined}</Alert>
          {notice}
        </>
      )}
      <Alert tone="success">{saved ? t.budgetSaved : undefined}</Alert>
      <QueryState query={month} layout="page" />
      {month.isSuccess && month.data === null && (
        <Card className="budget-empty">
          <EmptyState icon="budget">
            <h3>{past?.title ?? t.budgetEmpty}</h3>
            <p>{past?.hint ?? t.budgetEmptyHint}</p>
            <div className="budget-actions">
              {past && (
                <Button
                  icon="calendar"
                  onClick={() => changeMonth()}
                  disabled={mutation.isPending}
                >
                  {past.goCurrent}
                </Button>
              )}
              <Button
                icon="plus"
                variant={past ? "secondary" : "primary"}
                onClick={() => submit({ kind: "create", period, copy: false })}
                disabled={retry.blocked || mutation.isPending}
              >
                {t.budgetCreate}
              </Button>
              <Button
                variant="secondary"
                onClick={() => submit({ kind: "create", period, copy: true })}
                disabled={retry.blocked || mutation.isPending}
              >
                {t.budgetCopy}
              </Button>
            </div>
            {mutation.isPending && <p role="status">{t.sending}</p>}
          </EmptyState>
        </Card>
      )}
      {month.isSuccess && month.data && (
        <QueryState
          query={detail}
          layout="cards"
          fallback={budgetError(detail.error).message}
          refetch={async () => {
            const refreshed = await month.refetch();
            if (refreshed.data?.id === month.data?.id) await detail.refetch();
          }}
        />
      )}
      {budget && (
        <>
          <BudgetSummary budget={budget} {...editing} />
          {shared && (
            <HouseholdSpending
              budget={shared}
              disabled={editing.disabled}
              submit={submit}
            />
          )}
          {!household && <QueryState query={categories} layout="cards" />}
          {availableCategories && (
            <BudgetCategories
              budget={budget}
              household={shared}
              categories={availableCategories}
              canAssign={unassigned.length > 0}
              {...editing}
            />
          )}
        </>
      )}
      {edit && (
        <BudgetDialog
          ref={dialogRef}
          edit={edit}
          categories={unassigned}
          currency={budget?.currency ?? currency}
          blocked={retry.blocked}
          pending={mutation.isPending}
          error={error}
          retryNotice={notice}
          onSubmit={submit}
          onClose={() => {
            if (mutation.isPending) return;
            mutation.reset();
            setEdit(undefined);
          }}
        />
      )}
    </>
  );
}
