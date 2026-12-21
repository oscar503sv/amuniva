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
import { FinanceDialogActions, FinanceDialog } from "../finance";
import { todayInTimeZone } from "../../lib/effective-date";
import {
  invalidateSharedExpenses,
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

// Equal percentages in basis points; the first members take the leftover.
function evenPercentages(ids: readonly string[]): Record<string, string> {
  const count = BigInt(ids.length);
  if (count === 0n) return {};
  const base = 10_000n / count;
  const extra = Number(10_000n % count);
  return Object.fromEntries(
    ids.map((id, index) => [
      id,
      basisPointsToPercent(base + (index < extra ? 1n : 0n)),
    ]),
  );
}

export function RegisterExpenseDialog({
  spaceId,
  personalSpaceId,
  members,
  rule,
  timeZone,
  onClose,
  onRegistered,
}: {
  spaceId: string;
  personalSpaceId: string;
  members: readonly HouseholdMember[];
  rule: DefaultSplitRule | undefined;
  timeZone: string;
  onClose: () => void;
  onRegistered?: (id: string) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const { renderMoney, moneyText } = useMoneyFormat();
  const client = useQueryClient();
  const retry = useRetryWait();
  const formId = useId();
  const today = todayInTimeZone(timeZone);
  const self = members.find(({ isSelf }) => isSelf);
  const selfId = self?.id ?? "";
  const submitExpenseWrite = useIdempotentExpenseWrite(selfId, spaceId);
  const [state, setState] = useState<FormState>(() =>
    initialFormState({ rule, members, selfId, today }),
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
      submitExpenseWrite(registerTarget, body, (key) =>
        registerSharedExpense(spaceId, key, body),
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
    onError: (error) => {
      retry.block(error);
    },
  });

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

  function toggleParticipant(id: string, checked: boolean) {
    const selected = checked
      ? [...state.selected, id]
      : state.selected.filter((value) => value !== id);
    const values = { ...state.values };
    if (!checked) delete values[id];
    update({
      selected,
      values:
        state.method === "PERCENT" && !checked
          ? evenPercentages(
              ordered
                .map((member) => member.id)
                .filter((value) => selected.includes(value)),
            )
          : values,
    });
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSubmitted(true);
    if (mutation.isPending || retry.blocked || noAccounts || !evaluation.body)
      return;
    retry.clear();
    mutation.mutate(evaluation.body);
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
      title={t.sharedExpenseNew}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        id={formId}
        className="shared-form"
        noValidate
        onSubmit={submit}
        aria-busy={busy || undefined}
      >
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
            disabled={busy}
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
          <ul className="shared-participants">
            {ordered.map((member) => {
              const checked = state.selected.includes(member.id);
              const share = evaluation.shares?.get(member.id);
              const valueError = show(errors.values[member.id]);
              return (
                <li key={member.id} className="shared-participant">
                  <label className="shared-check">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(event) =>
                        toggleParticipant(member.id, event.target.checked)
                      }
                    />
                    <span>{nameOf(member)}</span>
                  </label>
                  {checked && state.method !== "EQUAL" && (
                    <div className="shared-participant__input">
                      <input
                        className="ui-control"
                        inputMode="decimal"
                        autoComplete="off"
                        maxLength={16}
                        aria-label={(state.method === "PERCENT"
                          ? t.sharedFormPercentOf
                          : t.sharedFormAmountOf
                        ).replace(
                          "{name}",
                          member.displayName ?? t.householdUnnamedMember,
                        )}
                        aria-invalid={valueError ? true : undefined}
                        aria-describedby={
                          valueError
                            ? `${formId}-${member.id}-error`
                            : undefined
                        }
                        value={state.values[member.id] ?? ""}
                        onChange={(event) =>
                          update({
                            values: {
                              ...state.values,
                              [member.id]: event.target.value,
                            },
                          })
                        }
                      />
                      <span aria-hidden="true">
                        {state.method === "PERCENT" ? "%" : t.usdCurrency}
                      </span>
                    </div>
                  )}
                  {checked && share !== undefined && (
                    <output className="shared-share">
                      {renderMoney(share.toString(), locale)}
                    </output>
                  )}
                  {valueError && (
                    <span
                      id={`${formId}-${member.id}-error`}
                      className="ui-field__error shared-participant__error"
                    >
                      {t[valueError]}
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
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

        {state.method !== "EQUAL" && evaluation.enteredSum !== null && (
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
            <span className="ui-field__error">{t[errors.split!]}</span>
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

        <Alert>{apiError && t[apiError]}</Alert>
        <RetryWait wait={retry.wait} />
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={busy}
            disabled={retry.blocked || noAccounts}
          >
            {t.sharedFormSubmit}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
