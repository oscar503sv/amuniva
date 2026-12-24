import { ApiError } from "@amuniva/api-client";
import { eventLabels } from "../../lib/catalogs/events";
import { useEvents } from "../../lib/queries/events";
import { isTransientWriteError } from "../../lib/errors";
import { SplitParticipants, evenPercentages } from "./split-participants";
import {
  type DialogHandle,
  Alert,
  Button,
  Field,
  SegmentedControl,
  Select,
} from "@amuniva/ui";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { useQueryClient } from "@tanstack/react-query";
import { useRef, useId, useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import type { HouseholdMember } from "../../lib/queries/household-members";
import type { DefaultSplitRule } from "../../lib/queries/shared-expenses";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog, QueryState } from "../finance";
import { todayInTimeZone } from "../../lib/effective-date";
import {
  invalidateSharedExpenses,
  replaceSharedExpense,
  registerSharedExpense,
  registerTarget,
  serverFieldErrors,
  sharedExpenseError,
  useIdempotentExpenseWrite,
} from "../../lib/commands/shared-expenses";
import type { FieldName } from "../../lib/commands/shared-expenses";
import { FundingFields, useFundingAccounts } from "./funding-fields";
import {
  evaluateForm,
  initialFormState,
  MIN_EXPENSE_DATE,
} from "./register-form";
import type { FormState } from "./register-form";
import { basisPointsToPercent, memberOrder } from "./split";
import type { SplitMethod } from "./split";

export function RegisterExpenseDialog({
  spaceId,
  personalSpaceId,
  members,
  rule,
  edit,
  timeZone,
  onClose,
  onRegistered,
}: {
  spaceId: string;
  personalSpaceId: string;
  members: readonly HouseholdMember[];
  edit?: { id: string; initial: FormState; removed: boolean };
  rule: DefaultSplitRule | undefined;
  timeZone: string;
  onClose: () => void;
  onRegistered?: (id: string) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const { moneyText, hidden } = useMoneyFormat();
  const client = useQueryClient();
  const retry = useRetryWait();
  const formId = useId();
  const labels = eventLabels[locale];
  const events = useEvents(spaceId, "ACTIVE", !edit);
  const [eventBudgetId, setEventBudgetId] = useState("");
  const today = todayInTimeZone(timeZone);
  const self = members.find(({ isSelf }) => isSelf);
  const selfId = self?.id ?? "";
  const submitExpenseWrite = useIdempotentExpenseWrite(selfId, spaceId);
  const [state, setState] = useState<FormState>(
    () => edit?.initial ?? initialFormState({ rule, members, selfId, today }),
  );
  const [submitted, setSubmitted] = useState(false);
  const evaluation = evaluateForm(state, { selfId, members, today });
  const { errors } = evaluation;
  // The payer always pays from an own account: with none eligible the form
  // cannot be sent (FundingFields shows the way to create one).
  const noAccounts = useFundingAccounts(
    evaluation.needsFunding ? personalSpaceId : undefined,
  ).empty;
  const ordered = memberOrder(members);
  const nameOf = (member: HouseholdMember) =>
    (member.displayName ?? t.householdUnnamedMember) +
    (member.isSelf ? ` (${t.sharedYou})` : "");

  const mutation = useWriteMutation({
    mutationFn: (body: NonNullable<typeof evaluation.body>) =>
      submitExpenseWrite(
        edit ? "edit:" + edit.id : registerTarget,
        body,
        (key) =>
          edit
            ? replaceSharedExpense(spaceId, edit.id, key, body)
            : registerSharedExpense(spaceId, key, body),
      ),
    retry: false,
    onSuccess: async (id, body) => {
      await invalidateSharedExpenses(
        client,
        spaceId,
        body.payerId === selfId ? "ledger" : "expense",
      );
      onRegistered?.(id);
      dialogRef.current?.close();
    },
    onError: (error, body) => {
      if (
        body.eventBudgetId &&
        error instanceof ApiError &&
        (error.status === 404 || error.code === "EVENT_BUDGET_ARCHIVED")
      )
        void events.refetch();
      retry.block(error);
      if (edit) void invalidateSharedExpenses(client, spaceId, "ledger");
    },
  });

  const unavailable =
    !!eventBudgetId &&
    (!events.data?.some((item) => item.id === eventBudgetId) ||
      (mutation.error instanceof ApiError &&
        mutation.error.code === "EVENT_BUDGET_ARCHIVED"));
  const retryable =
    mutation.isError &&
    (!(mutation.error instanceof ApiError) ||
      isTransientWriteError(mutation.error));
  const mustChoose = unavailable && !retryable;

  function update(change: Partial<FormState>) {
    setState((current) => ({ ...current, ...change }));
    if (mutation.isError) mutation.reset();
  }

  function setMethod(method: SplitMethod) {
    const participants = ordered
      .map(({ id }) => id)
      .filter((id) => state.selected.includes(id));
    update({
      method,
      values: method === "PERCENT" ? evenPercentages(participants) : {},
    });
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSubmitted(true);
    if (
      mutation.isPending ||
      retry.blocked ||
      noAccounts ||
      mustChoose ||
      !evaluation.body
    )
      return;
    retry.clear();
    mutation.mutate(
      eventBudgetId ? { ...evaluation.body, eventBudgetId } : evaluation.body,
    );
  }

  const show = <T,>(value: T | undefined) => (submitted ? value : undefined);
  const server = mutation.isError ? serverFieldErrors(mutation.error) : {};
  // The general notice is only for failures that no control can show.
  const apiError =
    mutation.isError && Object.keys(server).length === 0
      ? sharedExpenseError(mutation.error)
      : undefined;
  const fieldError = (name: FieldName, local: Message | undefined) =>
    (submitted ? local : undefined) ?? server[name];
  const busy = mutation.isPending;
  const percentSum = evaluation.enteredSum ?? 0n;
  const futureDate = state.date > today;
  const text = (message: Message | undefined) => message && t[message];

  return (
    <FinanceDialog
      ref={dialogRef}
      title={edit ? t.sharedEditTitle : t.sharedExpenseNew}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        id={formId}
        className="shared-form planning-form"
        noValidate
        onSubmit={submit}
        aria-busy={busy || undefined}
      >
        {edit && (
          <p className="shared-edit-note">
            {t.sharedEditHint} {edit.removed && t.sharedEditRemoved}
          </p>
        )}
        <Field
          label={t.sharedFormDescription}
          value={state.description}
          maxLength={500}
          autoComplete="off"
          disabled={busy}
          required
          error={text(fieldError("description", errors.description))}
          onChange={(event) => update({ description: event.target.value })}
        />
        <div className="shared-form__row">
          <Field
            label={t.sharedFormAmount}
            value={state.amount}
            inputMode="decimal"
            autoComplete="off"
            maxLength={32}
            disabled={busy}
            required
            error={text(fieldError("amount", errors.amount))}
            onChange={(event) => update({ amount: event.target.value })}
          />
          <Field
            label={t.sharedFormDate}
            type="date"
            value={state.date}
            min={MIN_EXPENSE_DATE}
            max={today}
            disabled={busy}
            required
            error={text(
              errors.date && (futureDate || submitted)
                ? errors.date
                : server.date,
            )}
            onChange={(event) => update({ date: event.target.value })}
          />
        </div>
        <div className="ui-field">
          <label htmlFor={`${formId}-payer`}>{t.sharedFormPayer}</label>
          <Select
            id={`${formId}-payer`}
            value={state.payerId}
            disabled={busy || !!edit}
            aria-invalid={fieldError("payer", errors.payer) ? true : undefined}
            aria-describedby={
              fieldError("payer", errors.payer)
                ? `${formId}-payer-error`
                : undefined
            }
            onChange={(event) => update({ payerId: event.target.value })}
          >
            {ordered.map((member) => (
              <option key={member.id} value={member.id}>
                {nameOf(member)}
              </option>
            ))}
          </Select>
          <div aria-live="polite">
            {fieldError("payer", errors.payer) && (
              <span id={`${formId}-payer-error`} className="ui-field__error">
                {t[fieldError("payer", errors.payer)!]}
              </span>
            )}
          </div>
        </div>

        {!edit && <QueryState query={events} />}
        {!edit && (!!events.data?.length || !!eventBudgetId) && (
          <div className="ui-field">
            <label htmlFor={formId + "-event"}>{labels.optional}</label>
            <Select
              id={formId + "-event"}
              value={eventBudgetId}
              disabled={busy}
              aria-invalid={mustChoose || undefined}
              onChange={(e) => {
                setEventBudgetId(e.target.value);
                mutation.reset();
              }}
            >
              <option value="">{labels.without}</option>
              {unavailable && (
                <option disabled value={eventBudgetId}>
                  {labels.event}
                </option>
              )}
              {events.data
                ?.filter((item) => !unavailable || item.id !== eventBudgetId)
                .map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.name}
                  </option>
                ))}
            </Select>
            <Alert>
              {unavailable &&
                (retryable ? labels.retryUnavailable : labels.unavailable)}
            </Alert>
          </div>
        )}

        <SegmentedControl<SplitMethod>
          label={t.sharedFormSplit}
          value={state.method}
          disabled={busy}
          options={[
            { value: "EQUAL", label: t.sharedMethodEqual },
            { value: "PERCENT", label: t.sharedMethodPercent },
            { value: "AMOUNTS", label: t.sharedMethodAmounts },
          ]}
          onChange={setMethod}
        />

        <fieldset
          className="shared-fieldset"
          disabled={busy}
          aria-describedby={
            fieldError("participants", errors.participants)
              ? `${formId}-participants-error`
              : undefined
          }
        >
          <legend>{t.sharedFormParticipants}</legend>
          <SplitParticipants
            ordered={ordered}
            state={state}
            evaluation={evaluation}
            submitted={submitted}
            formId={formId}
            update={update}
          />
          <div aria-live="polite">
            {fieldError("participants", errors.participants) && (
              <span
                id={`${formId}-participants-error`}
                className="ui-field__error"
              >
                {t[fieldError("participants", errors.participants)!]}
              </span>
            )}
          </div>
        </fieldset>

        {!hidden &&
          state.method !== "EQUAL" &&
          evaluation.enteredSum !== null && (
            <p
              className={`shared-sum${
                errors.split ? " shared-sum--invalid" : ""
              }`}
              aria-live="polite"
            >
              {state.method === "PERCENT"
                ? t.sharedFormSumPercent.replace(
                    "{sum}",
                    `${basisPointsToPercent(percentSum)} %`,
                  )
                : t.sharedFormSumAmounts
                    .replace("{sum}", moneyText(percentSum.toString(), locale))
                    .replace(
                      "{total}",
                      evaluation.total === null
                        ? "—"
                        : moneyText(evaluation.total.toString(), locale),
                    )}
            </p>
          )}
        <div aria-live="polite">
          {show(errors.split) && (
            <span className="ui-field__error">
              {hidden && errors.split === "sharedErrPercentSum"
                ? t.sharedReviewSplit
                : t[errors.split!]}
            </span>
          )}
        </div>

        {evaluation.shares && state.method === "EQUAL" && (
          <p className="shared-hint">{t.sharedFormPreviewNote}</p>
        )}

        {evaluation.needsFunding && (
          <FundingFields
            personalSpaceId={personalSpaceId}
            accountId={state.accountId}
            categoryId={state.categoryId}
            needsCategory={evaluation.needsCategory}
            disabled={busy}
            errors={{
              account: fieldError("account", errors.account),
              category: fieldError("category", errors.category),
            }}
            onChange={(change) => update(change)}
          />
        )}

        <Alert>{!mustChoose && apiError && t[apiError]}</Alert>
        <RetryWait wait={retry.wait} />
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={busy}
            disabled={retry.blocked || noAccounts || mustChoose}
          >
            {edit ? t.sharedEditSave : t.sharedFormSubmit}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
