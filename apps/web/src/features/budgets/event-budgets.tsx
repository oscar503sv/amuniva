import { useExpenseFocus } from "./use-expense-focus";
import { type ApiSchemas } from "@amuniva/api-client";
import {
  Alert,
  Button,
  Card,
  DateInput,
  EmptyState,
  Field,
  type DialogHandle,
} from "@amuniva/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { useId, useRef, useState } from "react";
import { eventLabels } from "../../lib/catalogs/events";
import { eventContribution } from "../../lib/event-expenses";
import { useI18n } from "../../lib/i18n";
import { moneyStringToMinor, parseAmountToMinor } from "../../lib/money";
import { formatCivilDate } from "../../lib/obligation-dates";
import { useMoneyFormat } from "../../lib/privacy";
import {
  useEvent,
  useEvents,
  useEventMovements,
  type EventBudget,
} from "../../lib/queries/events";
import { useTransactions } from "../../lib/queries/transactions";
import { RetryWait } from "../../lib/retry-wait";
import { useEventWrite } from "../../lib/use-event-write";
import { FinanceDialog, FinanceDialogActions, QueryState } from "../finance";
import { budgetUsage, BudgetProgress } from "./budget-progress";
import "./event-budgets.css";

type Write = ReturnType<typeof useEventWrite>;
type Edit =
  { kind: "create" } | { kind: "update" | "delete"; event: EventBudget };

function Feedback({ write }: { write: Write }) {
  return (
    <>
      <Alert>{write.message}</Alert>
      <RetryWait wait={write.wait} />
    </>
  );
}

function EventSummary({
  event,
  detail = false,
}: {
  event: EventBudget;
  detail?: boolean;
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
          <Link to="/app/budgets" search={{ events: event.id }}>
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

function Editor({
  edit,
  write,
  onClose,
  afterSave,
}: {
  edit: Edit;
  write: Write;
  onClose: () => void;
  afterSave: (id?: string) => void;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const { hidden } = useMoneyFormat();
  const dialog = useRef<DialogHandle>(null);
  const event = edit.kind === "create" ? undefined : edit.event;
  const [target, setTarget] = useState(hidden ? "" : (event?.target ?? ""));
  const [invalid, setInvalid] = useState(false);
  const [start, setStart] = useState(event?.startDate ?? "");
  const id = useId();
  const title =
    edit.kind === "delete" ? t.budgetDelete : event ? l.edit : t.budgetCreate;
  const confirm = edit.kind === "delete";
  const done = (item?: EventBudget) =>
    dialog.current?.close(() => afterSave(item?.id));
  return (
    <FinanceDialog
      title={title}
      ref={dialog}
      closeDisabled={write.isPending}
      onClose={onClose}
      focusKey={title}
    >
      <form
        className="finance-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (write.isPending || write.blocked || write.conflict) return;
          if (edit.kind === "delete") {
            write.mutate(
              { kind: "delete", event: edit.event },
              { onSuccess: () => done() },
            );
            return;
          }
          const data = new FormData(e.currentTarget);
          const amount = parseAmountToMinor(
            (hidden && event && !target ? event.target : target).trim(),
          );
          if (!amount.ok) {
            setInvalid(true);
            e.currentTarget
              .querySelector<HTMLInputElement>('[name="target"]')
              ?.focus();
            return;
          }
          const body = {
            name: String(data.get("name")).trim(),
            startDate: start,
            endDate: String(data.get("endDate")),
            target: amount.canonical,
          };
          write.mutate(
            event
              ? {
                  kind: "update",
                  event,
                  body: { ...body, status: event.status },
                }
              : { kind: "create", body },
            { onSuccess: done },
          );
        }}
      >
        {confirm ? (
          <>
            <strong>{event?.name}</strong>
            <p>{l.confirm}</p>
          </>
        ) : (
          <>
            <Field
              label={l.name}
              name="name"
              required
              maxLength={60}
              pattern=".*\S.*"
              defaultValue={event?.name}
            />
            <div className="ui-field">
              <label htmlFor={id + "start"}>{l.start}</label>
              <DateInput
                id={id + "start"}
                required
                min="1900-01-01"
                max="9999-12-31"
                value={start}
                onChange={(e) => setStart(e.target.value)}
              />
            </div>
            <div className="ui-field">
              <label htmlFor={id + "end"}>{l.end}</label>
              <DateInput
                id={id + "end"}
                name="endDate"
                required
                min={start || "1900-01-01"}
                max="9999-12-31"
                defaultValue={event?.endDate}
              />
            </div>
            <p className="budget-hint">{l.dates}</p>
            <Field
              label={l.target}
              name="target"
              inputMode="decimal"
              required={!hidden || !event}
              hint={hidden && event ? t.budgetReplace : undefined}
              value={target}
              error={invalid ? t.budgetInvalidAmount : undefined}
              onChange={(e) => {
                setTarget(e.target.value);
                setInvalid(false);
              }}
            />
          </>
        )}
        <Feedback write={write} />
        <FinanceDialogActions>
          <Button
            type="submit"
            variant={confirm ? "danger" : "primary"}
            busy={write.isPending}
            disabled={write.blocked || write.conflict}
          >
            {edit.kind === "update" ? t.save : title}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}

function EventList({
  spaceId,
  create,
}: {
  spaceId: string;
  create: () => void;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const active = useEvents(spaceId);
  const archived = useEvents(spaceId, "ARCHIVED");
  return (
    <>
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
            <EventSummary event={event} />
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
                <EventSummary event={event} />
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
  > & { reversed?: boolean };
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
          {expense.reversed ? t.reversed : renderMoney(minor, locale, currency)}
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
}: {
  spaceId: string;
  id: string;
  write: Write;
  close: () => void;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const { remember } = useExpenseFocus(write);
  const recent = useTransactions(spaceId, {
    type: "EXPENSE,LOAN_PAYMENT",
    limit: 30,
  });
  const rows = recent.data?.pages
    .flatMap((p) => p.transactions)
    .filter((m) => m.eventBudgetId !== id && eventContribution(m) > 0n);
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
            minor={eventContribution(m).toString()}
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
}: {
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
            disabled={disabled}
            onClick={() =>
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

export function EventBudgets({ spaceId, id }: { spaceId: string; id: string }) {
  const [edit, setEdit] = useState<Edit>();
  const write = useEventWrite(spaceId);
  const navigate = useNavigate();
  const detail = useEvent(spaceId, id === "all" ? undefined : id);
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
        <EventList spaceId={spaceId} create={() => open({ kind: "create" })} />
      ) : (
        <>
          <QueryState query={detail} layout="page" />
          {detail.data && (
            <EventDetail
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
                to: "/app/budgets",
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
