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
import { useBudgetMonth } from "../../lib/queries/budgets";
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
  const dialogRef = useRef<DialogHandle>(null);
  const [edit, setEdit] = useState<BudgetEdit>();
  const [saveCount, setSaveCount] = useState(0);
  const [saved, setSaved] = useState(false);
  const monthHeading = useRef<HTMLHeadingElement>(null);
  const client = useQueryClient();
  const retry = useRetryWait();
  const invalidate = () => invalidateSpaceFinance(client, spaceId);
  const mutation = useWriteMutation({
    mutationFn: (command: BudgetCommand) =>
      writeBudget(client, spaceId, command),
    retry: false,
    onError: async (error) => {
      retry.block(error);
      if (
        error instanceof ApiError &&
        (error.status === 404 || error.code === "BUDGET_PERIOD_EXISTS")
      ) {
        await invalidate();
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
      setEdit(next);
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
            <h3>{t.budgetEmpty}</h3>
            <p>{t.budgetEmptyHint}</p>
            <div className="budget-actions">
              <Button
                icon="plus"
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
          <QueryState query={categories} layout="cards" />
          {categories.data && (
            <BudgetCategories
              budget={budget}
              categories={categories.data}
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
