import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../movement-form/amount";
import { PageHeader } from "../../layout/page-header";
import { ApiError } from "@amuniva/api-client";
import { Alert, Button, Card, EmptyState, Icon } from "@amuniva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { useBudgetMonth } from "../../lib/queries/budgets";
import { useCategories } from "../../lib/queries/categories";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { PersonalSpace, QueryState } from "../finance";
import { BudgetDialog } from "./budget-dialog";
import type { BudgetEdit } from "./budget-dialog";
import { BudgetProgress, BudgetSummary } from "./budget-summary";
import { budgetError, writeBudget } from "./commands";
import type { BudgetCommand } from "./commands";
import { currentPeriod, shiftPeriod } from "./period";
import "./budgets.css";

export function BudgetsPage({ timeZone }: { timeZone: string }) {
  const { t } = useI18n();
  return (
    <div className="budget-page">
      <PageHeader>{t.budgets}</PageHeader>
      <PersonalSpace>
        {(spaceId, currency) => (
          <BudgetMonth
            key={spaceId}
            spaceId={spaceId}
            currency={currency}
            timeZone={timeZone}
          />
        )}
      </PersonalSpace>
    </div>
  );
}

function BudgetMonth({
  spaceId,
  currency,
  timeZone,
}: {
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
  const { month, detail } = useBudgetMonth(spaceId, period);
  const categories = useCategories(month.data ? spaceId : undefined, "EXPENSE");
  const budget =
    month.isSuccess && month.data && detail.isSuccess ? detail.data : undefined;
  const unassigned =
    categories.data?.filter(
      (category) =>
        category.kind === "EXPENSE" &&
        category.active &&
        !budget?.allocations.some(
          (allocation) => allocation.categoryId === category.id,
        ),
    ) ?? [];
  const [edit, setEdit] = useState<BudgetEdit>();
  const [saveCount, setSaveCount] = useState(0);
  const [saved, setSaved] = useState(false);
  const monthHeading = useRef<HTMLHeadingElement>(null);
  const creationKeys = useRef(new Map<string, string>());
  const client = useQueryClient();
  const retry = useRetryWait();
  const invalidate = () => invalidateSpaceFinance(client, spaceId);
  const mutation = useMutation({
    mutationFn: (command: BudgetCommand) => writeBudget(spaceId, command),
    retry: false,
    onError: async (error, command) => {
      retry.block(error);
      if (
        command.kind === "create" &&
        error instanceof ApiError &&
        (error.status === 404 || error.code === "IDEMPOTENCY_KEY_REUSED")
      ) {
        creationKeys.current.delete(
          JSON.stringify([command.period, command.copy]),
        );
      }
      if (
        error instanceof ApiError &&
        (error.status === 404 || error.code === "BUDGET_PERIOD_EXISTS")
      ) {
        await invalidate();
      }
    },
    onSuccess: async (_, command) => {
      if (command.kind === "create") {
        creationKeys.current.delete(JSON.stringify([command.period, false]));
        creationKeys.current.delete(JSON.stringify([command.period, true]));
      }
      await invalidate();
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

  function create(copy: boolean) {
    if (mutation.isPending || retry.blocked) return;
    const slot = JSON.stringify([period, copy]);
    const key = creationKeys.current.get(slot) ?? crypto.randomUUID();
    creationKeys.current.set(slot, key);
    submit({ kind: "create", period, copy, key });
  }

  function step(offset: number) {
    setSelected(shiftPeriod(period, offset));
    mutation.reset();
    setSaved(false);
  }

  const error =
    mutation.isError && !retry.wait ? budgetError(mutation.error) : undefined;
  const notice = <RetryWait wait={retry.wait} />;
  return (
    <>
      <div className="budget-month">
        <Button
          variant="secondary"
          aria-label={t.budgetPrevious}
          disabled={period <= earliest || mutation.isPending}
          onClick={() => step(-1)}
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
          onClick={() => step(1)}
        >
          <Icon name="next" />
        </Button>
      </div>
      {!edit && (
        <>
          <Alert>{error ? t[error.message] : undefined}</Alert>
          {notice}
        </>
      )}
      <Alert tone="success">{saved ? t.budgetSaved : undefined}</Alert>
      <BudgetQueryState query={month} />
      {month.isSuccess && month.data === null && (
        <Card className="budget-empty">
          <EmptyState icon="budget">
            <h3>{t.budgetEmpty}</h3>
            <p>{t.budgetEmptyHint}</p>
            <div className="budget-actions">
              <Button
                onClick={() => create(false)}
                disabled={retry.blocked || mutation.isPending}
              >
                {t.budgetCreate}
              </Button>
              <Button
                variant="secondary"
                onClick={() => create(true)}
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
        <BudgetQueryState
          query={detail}
          refetch={async () => {
            const refreshed = await month.refetch();
            if (refreshed.data?.id === month.data?.id) await detail.refetch();
          }}
        />
      )}
      {budget && (
        <>
          <BudgetQueryState query={categories} />
          {categories.data && (
            <BudgetSummary
              budget={budget}
              categories={categories.data}
              canAssign={unassigned.length > 0}
              disabled={mutation.isPending || retry.blocked}
              onEdit={(next) => {
                mutation.reset();
                retry.clear();
                setEdit(next);
              }}
            />
          )}
        </>
      )}
      {edit && (
        <BudgetDialog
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

function BudgetQueryState({
  query,
  refetch = query.refetch,
}: {
  query: {
    isPending: boolean;
    isError: boolean;
    error: unknown;
    refetch: () => unknown;
  };
  refetch?: () => unknown;
}) {
  const { t } = useI18n();
  const { wait, blocked, block, clear } = useRetryWait();
  const blockForError = useEffectEvent(block);
  useEffect(() => {
    if (query.isError) blockForError(query.error);
  }, [query.error, query.isError]);
  if (!query.isError) return <QueryState query={query} />;
  return (
    <div className="budget-query-error">
      <Alert>{!wait ? t[budgetError(query.error).message] : undefined}</Alert>
      <RetryWait wait={wait} />
      <Button
        variant="secondary"
        disabled={blocked}
        onClick={() => {
          clear();
          void refetch();
        }}
      >
        {t.retry}
      </Button>
    </div>
  );
}

export function BudgetOverview({
  spaceId,
  timeZone,
}: {
  spaceId: string;
  timeZone: string;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const money = (amount: string, currency: string) =>
    renderMoney(moneyStringToMinor(amount, currency), locale, currency);
  const { month, detail } = useBudgetMonth(spaceId, currentPeriod(timeZone));
  const budget =
    month.isSuccess && month.data && detail.isSuccess ? detail.data : undefined;

  return (
    <section className="budget-overview">
      <h2>{t.budgetMonthStatus}</h2>
      <QueryState query={month} />
      {month.isSuccess && month.data && <QueryState query={detail} />}
      {budget && (
        <dl className="budget-metrics">
          <div>
            <dt>{t.budgetSpent}</dt>
            <dd>{money(budget.totals.spent, budget.currency)}</dd>
          </div>
          {budget.totals.available !== null && (
            <div>
              <dt>{t.budgetOverviewAvailable}</dt>
              <dd>{money(budget.totals.available, budget.currency)}</dd>
            </div>
          )}
        </dl>
      )}
      {budget?.totals.available != null && (
        <p>{t.budgetOverviewAvailableHelp}</p>
      )}
      {month.isSuccess && month.data === null && <p>{t.budgetOverviewEmpty}</p>}
      {budget &&
        (budget.totalLimit === null ? (
          <p>{t.budgetNoLimit}</p>
        ) : (
          <BudgetProgress
            label={t.budgetSpent}
            spent={budget.totals.spent}
            limit={budget.totalLimit}
            currency={budget.currency}
          />
        ))}
      <Link className="budget-link" to="/app/budgets">
        {t.budgetView}
        <Icon name="arrow" />
      </Link>
    </section>
  );
}
