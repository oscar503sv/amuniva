import { useSpacePlan } from "../../lib/queries/plan";
import { SpacePlan } from "../space-plan";
import { statusLabel } from "../shared-expenses";
import { useExpenseFocus } from "./use-expense-focus";
import { ApiError, type ApiSchemas } from "@amuniva/api-client";
import { Alert, Button, Card, EmptyState } from "@amuniva/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { useId, useState } from "react";
import { eventLabels } from "../../lib/catalogs/events";
import { eventContribution } from "../../lib/event-expenses";
import { useI18n } from "../../lib/i18n";
import { moneyStringToMinor } from "../../lib/money";
import { formatCivilDate } from "../../lib/obligation-dates";
import { useMoneyFormat } from "../../lib/privacy";
import {
  useEvent,
  useEvents,
  useEventMovements,
  type EventBudget,
} from "../../lib/queries/events";
import { useTransactions } from "../../lib/queries/transactions";
import { Editor, Feedback, type Edit, type Write } from "./event-editor";
import { useEventWrite } from "../../lib/use-event-write";
import { FinanceDialog, QueryState } from "../finance";
import { budgetUsage, BudgetProgress } from "./budget-progress";
import "./event-budgets.css";

function EventSummary({
  event,
  detail = false,
  household = false,
}: {
  event: EventBudget;
  detail?: boolean;
  household?: boolean;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const { renderMoney } = useMoneyFormat();
  const money = (value: string) =>
    renderMoney(
      moneyStringToMinor(value, event.currency),
      locale,
      event.currency,
    );
  const Heading = detail ? "h2" : "h3";
  return (
    <div className="event-summary">
      <Heading>
        {detail ? (
          event.name
        ) : (
          <Link
            to={household ? "/app/household/budgets" : "/app/budgets"}
            search={{ events: event.id }}
          >
            {event.name}
          </Link>
        )}
      </Heading>
      <p className="budget-hint">
        <time dateTime={event.startDate}>
          {formatCivilDate(event.startDate, locale)}
        </time>
        {event.endDate !== event.startDate && (
          <>
            {" "}
            –{" "}
            <time dateTime={event.endDate}>
              {formatCivilDate(event.endDate, locale)}
            </time>
          </>
        )}
      </p>
      <dl className="event-values">
        <div>
          <dt>{l.target}</dt>
          <dd>{money(event.target)}</dd>
        </div>
        <div>
          <dt>{t.budgetCategorySpent}</dt>
          <dd>{money(event.spent)}</dd>
        </div>
        <div>
          <dt>{t.budgetAvailable}</dt>
          <dd>{money(event.available)}</dd>
        </div>
      </dl>
      <BudgetProgress
        label={event.name}
        usage={budgetUsage(event.spent, event.target, event.currency)}
        currency={event.currency}
      />
    </div>
  );
}

function EventList({
  spaceId,
  create,
  householdRole,
}: {
  householdRole?: ApiSchemas["Space"]["role"];
  spaceId: string;
  create: () => void;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const plan = useSpacePlan(householdRole ? spaceId : undefined, householdRole);
  const active = useEvents(spaceId);
  const archived = useEvents(spaceId, "ARCHIVED");
  return (
    <>
      {plan && (
        <SpacePlan
          plan={{
            ...plan,
            usage: plan.usage.filter((row) => row.resource === "eventBudgets"),
          }}
        />
      )}
      <div className="budget-section-heading">
        <h2>{l.active}</h2>
        <Button icon="plus" onClick={create}>
          {t.budgetCreate}
        </Button>
      </div>
      <QueryState query={active} layout="page" />
      {active.isSuccess && !active.data.length && (
        <Card className="budget-empty">
          <EmptyState
            icon="calendar"
            title={l.noActive}
            description={l.empty}
          />
        </Card>
      )}
      <div className="event-grid">
        {active.data?.map((event) => (
          <Card key={event.id}>
            <EventSummary event={event} household={!!householdRole} />
          </Card>
        ))}
      </div>
      <QueryState query={archived} />
      {!!archived.data?.length && (
        <section className="event-archive">
          <h2>{l.archived}</h2>
          <div className="event-grid">
            {archived.data.map((event) => (
              <Card key={event.id}>
                <EventSummary event={event} household={!!householdRole} />
              </Card>
            ))}
          </div>
        </section>
      )}
    </>
  );
}

function ExpenseRow({
  expense,
  currency,
  minor,
  action,
  onClick,
  disabled,
}: {
  expense: Pick<
    ApiSchemas["Movement"],
    "effectiveDate" | "type" | "description"
  > &
    Partial<
      Pick<ApiSchemas["EventMovement"], "reversed" | "payer" | "sharedStatus">
    >;
  currency: string;
  minor: string;
  action: string;
  onClick: (button: HTMLButtonElement) => void;
  disabled: boolean;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const { hidden, renderMoney } = useMoneyFormat();
  const description = useId();
  const label = expense.type === "LOAN_PAYMENT" ? l.loan : t.typeExpense;
  return (
    <li className="event-row">
      <div id={description}>
        <strong>{(!hidden && expense.description) || label}</strong>
        <p className="budget-hint">
          {formatCivilDate(expense.effectiveDate, locale)} ·{" "}
          {expense.sharedStatus && expense.sharedStatus !== "CONFIRMED" && (
            <>{t[statusLabel[expense.sharedStatus]]} · </>
          )}
          {expense.reversed && !expense.sharedStatus
            ? t.reversed
            : renderMoney(minor, locale, currency)}
          {expense.payer && (
            <>
              {" "}
              ·{" "}
              {l.payer.replace(
                "{name}",
                expense.payer.former
                  ? t.budgetFormer
                  : (expense.payer.displayName ?? t.householdUnnamedMember),
              )}
            </>
          )}
        </p>
      </div>
      <Button
        variant="secondary"
        aria-describedby={description}
        disabled={disabled}
        onClick={(e) => onClick(e.currentTarget)}
      >
        {action}
      </Button>
    </li>
  );
}

function AddExpenses({
  spaceId,
  id,
  write,
  close,
  household,
  currency,
}: {
  household: boolean;
  currency: string;
  spaceId: string;
  id: string;
  write: Write;
  close: () => void;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const { remember } = useExpenseFocus(write);
  const personal = useTransactions(
    spaceId,
    { type: "EXPENSE,LOAN_PAYMENT", limit: 30 },
    !household,
  );
  const shared = useEventMovements(spaceId, id, true, household);
  const recent = household ? shared : personal;
  const rows = household
    ? shared.data?.pages
        .flatMap((p) => p.movements)
        .map((m) => ({
          ...m,
          currency,
          minor: moneyStringToMinor(m.contribution, currency),
        }))
    : personal.data?.pages
        .flatMap((p) => p.transactions)
        .filter((m) => m.eventBudgetId !== id && eventContribution(m) > 0n)
        .map((m) => ({ ...m, minor: eventContribution(m).toString() }));
  return (
    <FinanceDialog
      title={l.recent}
      onClose={close}
      closeDisabled={write.isPending}
      focusKey={l.recent}
    >
      <p>{l.dates}</p>
      <Feedback write={write} />
      <Alert tone="success">{write.isSuccess ? l.changed : undefined}</Alert>
      <QueryState query={recent} />
      {rows?.length === 0 && <p>{l.noRecent}</p>}
      <ul className="event-expenses">
        {rows?.map((m) => (
          <ExpenseRow
            key={m.id}
            expense={m}
            currency={m.currency}
            minor={m.minor}
            action={m.eventBudgetId ? l.move : l.assign}
            disabled={write.blocked || write.isPending}
            onClick={(button) => {
              remember(button);
              write.mutate({
                kind: "assign",
                budgetId: id,
                transactionId: m.id,
              });
            }}
          />
        ))}
      </ul>
      {recent.hasNextPage && (
        <Button
          busy={recent.isFetchingNextPage}
          onClick={() => void recent.fetchNextPage()}
        >
          {t.loadMore}
        </Button>
      )}
    </FinanceDialog>
  );
}

function EventDetail({
  event,
  spaceId,
  edit,
  write,
  editing,
  household,
}: {
  household: boolean;
  event: EventBudget;
  spaceId: string;
  edit: (e: Edit) => void;
  write: Write;
  editing: boolean;
}) {
  const { t, locale } = useI18n();
  const l = eventLabels[locale];
  const [adding, setAdding] = useState(false);
  const { heading, remember } = useExpenseFocus(write);
  const expenses = useEventMovements(spaceId, event.id);
  const archived = event.status === "ARCHIVED";
  const disabled = write.blocked || write.isPending;
  const { name, startDate, endDate, target } = event;
  return (
    <>
      <Card className="event-panel">
        {archived && <strong>{l.archived}</strong>}
        <EventSummary event={event} detail />
        <div className="budget-actions">
          <Button
            variant="secondary"
            disabled={disabled}
            onClick={() => edit({ kind: "update", event })}
          >
            {l.edit}
          </Button>
          <Button
            variant="quiet"
            aria-disabled={disabled}
            onClick={() =>
              !disabled &&
              write.mutate({
                kind: "update",
                event,
                body: {
                  name,
                  startDate,
                  endDate,
                  target,
                  status: archived ? "ACTIVE" : "ARCHIVED",
                },
              })
            }
          >
            {archived ? l.reactivate : l.archive}
          </Button>
        </div>
        <div className="budget-month-actions">
          <Button
            variant="quiet"
            icon="trash"
            disabled={disabled}
            onClick={() => edit({ kind: "delete", event })}
          >
            {t.budgetDelete}
          </Button>
        </div>
      </Card>
      {!editing && !adding && <Feedback write={write} />}
      <div className="budget-section-heading">
        <h2 ref={heading} tabIndex={-1}>
          {l.assigned}
        </h2>
        {!archived && (
          <Button
            icon="plus"
            disabled={disabled}
            onClick={() => {
              write.reset();
              setAdding(true);
            }}
          >
            {l.add}
          </Button>
        )}
      </div>
      <QueryState query={expenses} />
      {expenses.isSuccess && !expenses.data.pages[0]?.movements.length && (
        <p>{l.none}</p>
      )}
      <ul className="event-expenses">
        {expenses.data?.pages
          .flatMap((p) => p.movements)
          .map((m) => (
            <ExpenseRow
              key={m.id}
              expense={m}
              currency={event.currency}
              minor={moneyStringToMinor(m.contribution, event.currency)}
              action={t.budgetRemove}
              disabled={disabled}
              onClick={(button) => {
                remember(button);
                write.mutate({
                  kind: "remove",
                  budgetId: event.id,
                  transactionId: m.id,
                });
              }}
            />
          ))}
      </ul>
      {expenses.hasNextPage && (
        <Button
          busy={expenses.isFetchingNextPage}
          onClick={() => void expenses.fetchNextPage()}
        >
          {t.loadMore}
        </Button>
      )}
      {adding && (
        <AddExpenses
          household={household}
          currency={event.currency}
          spaceId={spaceId}
          id={event.id}
          write={write}
          close={() => {
            write.reset();
            setAdding(false);
          }}
        />
      )}
    </>
  );
}

export function EventBudgets({
  spaceId,
  id,
  householdRole,
}: {
  spaceId: string;
  id: string;
  householdRole?: ApiSchemas["Space"]["role"];
}) {
  const [edit, setEdit] = useState<Edit>();
  const write = useEventWrite(spaceId, !!householdRole);
  const navigate = useNavigate();
  const { t } = useI18n();
  const detail = useEvent(spaceId, id === "all" ? undefined : id);
  // Another member may delete the event while it is open. Drop the stale copy.
  const missing =
    detail.error instanceof ApiError && detail.error.status === 404;
  function open(next: Edit) {
    write.reset();
    setEdit(next);
  }
  function close() {
    setEdit(undefined);
    write.reset();
  }
  return (
    <div className="event-page">
      {id === "all" ? (
        <EventList
          householdRole={householdRole}
          spaceId={spaceId}
          create={() => open({ kind: "create" })}
        />
      ) : missing ? (
        <Alert>{t.budgetMissing}</Alert>
      ) : (
        <>
          <QueryState query={detail} layout="page" />
          {detail.data && (
            <EventDetail
              household={!!householdRole}
              event={detail.data}
              spaceId={spaceId}
              write={write}
              edit={open}
              editing={!!edit}
            />
          )}
        </>
      )}
      {edit && (
        <Editor
          edit={edit}
          write={write}
          onClose={close}
          afterSave={(created) => {
            close();
            if (edit.kind === "delete" || created)
              void navigate({
                to: householdRole ? "/app/household/budgets" : "/app/budgets",
                search: { events: created ?? "all" },
                replace: edit.kind === "delete",
              }).then(() => {
                if (edit.kind === "delete") return write.refresh();
              });
          }}
        />
      )}
    </div>
  );
}
