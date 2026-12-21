import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { useQueryClient } from "@tanstack/react-query";
import { Alert, Button, DateInput, Select } from "@amuniva/ui";
import type { DialogHandle } from "@amuniva/ui";
import { useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import type {
  SharedExpense,
  SharedExpenseAllocation,
} from "../../lib/queries/shared-expenses";
import { FinanceDialog, FinanceDialogActions } from "../finance";
import { parseAmountToMinor } from "../movement-form/amount";
import { todayInTimeZone, validateEffectiveDate } from "../movement-form/date";
import {
  commandSharedExpense,
  invalidateSharedExpenses,
  serverFieldErrors,
  useIdempotentExpenseWrite,
  validationFields,
} from "../shared-expenses/commands";
import {
  CategoryField,
  FundingFields,
  useFundingAccounts,
} from "../shared-expenses/funding-fields";
import type { HouseholdContext } from "../shared-expenses/household-scope";
import { settlementError } from "./payment-dialog";

type Adjustment = ApiSchemas["SharedExpenseAdjustmentRegistration"];
export type ExpenseSettlementAction =
  | { kind: "gift"; allocation: SharedExpenseAllocation }
  | { kind: "adjust" }
  | { kind: "close" };

export function canCloseExpense(
  expense: SharedExpense,
  context: HouseholdContext,
) {
  if (!context.admin) return false;
  const active = new Set(context.members.map(({ id }) => id));
  return (
    (expense.status === "PENDING_PAYER" && !active.has(expense.payerId)) ||
    (expense.status === "VOIDING" &&
      expense.allocations.some(
        ({ userId, status }) =>
          status === "VOID_PENDING" && !active.has(userId),
      ))
  );
}

export function ExpenseSettlementDialog({
  action,
  context,
  expense,
  timeZone,
  onClose,
  onDone,
}: {
  action: ExpenseSettlementAction;
  context: HouseholdContext;
  expense: SharedExpense;
  timeZone: string;
  onClose: () => void;
  onDone: (adjustmentId?: string) => void;
}) {
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const client = useQueryClient();
  const dialog = useRef<DialogHandle>(null);
  const id = useId();
  const today = todayInTimeZone(timeZone);
  const { spaceId, selfId, personalSpaceId } = context;
  const expenseId = expense.id;
  const adjusting = action.kind === "adjust";
  const gift = action.kind === "gift" ? action.allocation : undefined;
  const [amount, setAmount] = useState("");
  const [date, setDate] = useState(today);
  const [description, setDescription] = useState(expense.description);
  const [accountId, setAccount] = useState("");
  const [categoryId, setCategory] = useState("");
  const [split, setSplit] = useState<"original" | "equal">("original");
  const [selected, setSelected] = useState(() =>
    context.members
      .filter(({ id }) =>
        expense.allocations.some(({ userId }) => userId === id),
      )
      .map(({ id }) => id),
  );
  const [submitted, setSubmitted] = useState(false);
  const write = useIdempotentExpenseWrite(selfId, spaceId);
  const { eligible, empty } = useFundingAccounts(
    adjusting ? personalSpaceId : undefined,
  );
  const invalidAccount = !eligible.some(({ id }) => id === accountId);
  const giftNeedsCategory = gift !== undefined && BigInt(gift.amountMinor) > 0n;
  const needsCategory =
    giftNeedsCategory ||
    (adjusting &&
      (split === "equal"
        ? selected.includes(expense.payerId)
        : expense.allocations.some(
            ({ userId, amountMinor }) =>
              userId === expense.payerId && BigInt(amountMinor) > 0n,
          )));
  const mutation = useWriteMutation({
    mutationFn: (
      body:
        Adjustment | { participantId: string; categoryId?: string } | undefined,
    ) =>
      write(
        `expense-settlement:${expenseId}:${action.kind}:${gift?.userId ?? ""}`,
        body ?? { action: "ADMIN_CLOSE" },
        async (key) => {
          const params = {
            path: { spaceId, expenseId },
            header: { "Idempotency-Key": key },
          };
          if (!body) {
            await commandSharedExpense(spaceId, expenseId, key, {
              action: "ADMIN_CLOSE",
            });
            return;
          }
          if ("participantId" in body) {
            await unwrap(
              await apiClient.POST(
                "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/gift",
                { params, body },
              ),
            );
            return;
          }
          const response = await unwrap(
            await apiClient.POST(
              "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/adjustments",
              { params, body },
            ),
          );
          return response.id;
        },
      ),
    onSuccess: async (adjustmentId) => {
      await invalidateSharedExpenses(
        client,
        spaceId,
        action.kind === "close" ? "balances" : "ledger",
      );
      dialog.current?.close(() => {
        onClose();
        onDone(adjustmentId);
      });
    },
  });
  const negative = amount.trim().startsWith("-");
  const parsed = parseAmountToMinor(amount.trim().replace(/^-/, ""));
  const invalidDate = validateEffectiveDate(date, today, "1900-01-01");
  const invalidDescription = !description.trim();
  const invalidSplit = split === "equal" && selected.length === 0;
  const fields = validationFields(mutation.error);
  const server = serverFieldErrors(mutation.error);
  const amountError =
    server.amount || fields.includes("deltaMinor") || (submitted && !parsed.ok);
  const dateError =
    server.date || (submitted && invalidDate)
      ? invalidDate === "empty"
        ? t.sharedErrDateRequired
        : invalidDate === "future"
          ? t.sharedErrDateFuture
          : t.sharedErrDateInvalid
      : undefined;
  const descriptionError =
    server.description || (submitted && invalidDescription);
  const splitError =
    server.participants ||
    fields.includes("splitMethod") ||
    (submitted && invalidSplit);
  const message = settlementError(mutation.error);
  const insufficient =
    message === "sharedInsufficientCash" ||
    message === "settlementAvailable" ||
    message === "settlementEarmark";
  const accountError =
    server.account ??
    (submitted && adjusting && invalidAccount
      ? "sharedErrAccount"
      : adjusting && insufficient
        ? message
        : undefined);
  const categoryError =
    server.category ??
    (submitted && needsCategory && !categoryId
      ? "sharedErrCategory"
      : undefined);
  const busy = mutation.isPending;

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    setSubmitted(true);
    mutation.reset();
    if (needsCategory && !categoryId) return;
    if (gift) {
      mutation.mutate({
        participantId: gift.userId,
        ...(giftNeedsCategory && { categoryId }),
      });
    } else if (adjusting) {
      if (
        invalidAccount ||
        !parsed.ok ||
        invalidDate ||
        invalidDescription ||
        invalidSplit
      )
        return;
      const members = selected.map((userId) => ({ userId }));
      mutation.mutate({
        accountId,
        ...(categoryId && { categoryId }),
        description: description.trim(),
        expenseDate: date,
        deltaMinor: (negative ? -parsed.minor : parsed.minor).toString(),
        ...(split === "equal" && { splitMethod: "EQUAL", members }),
      });
    } else {
      mutation.mutate(undefined);
    }
  }

  const title =
    t[
      (
        {
          gift: "settlementGift",
          close: "settlementClose",
          adjust: "settlementAdjust",
        } as const
      )[action.kind]
    ];
  return (
    <FinanceDialog
      ref={dialog}
      title={title}
      onClose={onClose}
      closeDisabled={busy}
      privateMovement={giftNeedsCategory}
    >
      <form className="shared-form" onSubmit={submit} noValidate>
        <p>
          {gift
            ? (giftNeedsCategory
                ? t.settlementGiftHint
                : t.settlementGiftZeroHint
              )
                .replace("{amount}", moneyText(gift.amountMinor, locale))
                .replace("{name}", () => gift.displayName ?? t.balanceOther)
            : adjusting
              ? t.settlementAdjustHint
              : t.settlementCloseHint}
        </p>
        {adjusting && (
          <>
            <div className="ui-field">
              <label htmlFor={`${id}-description`}>
                {t.sharedFormDescription}
              </label>
              <input
                className="ui-control"
                id={`${id}-description`}
                value={description}
                maxLength={500}
                disabled={busy}
                onChange={(event) => {
                  setDescription(event.target.value);
                  mutation.reset();
                }}
                aria-invalid={Boolean(descriptionError)}
                aria-describedby={`${id}-description-error`}
              />
              <span
                id={`${id}-description-error`}
                className="ui-field__error"
                aria-live="polite"
              >
                {descriptionError && t.sharedErrDescription}
              </span>
            </div>
            <div className="ui-field">
              <label htmlFor={`${id}-amount`}>{t.settlementDelta}</label>
              <input
                className="ui-control"
                id={`${id}-amount`}
                value={amount}
                inputMode="text"
                maxLength={24}
                disabled={busy}
                onChange={(event) => {
                  setAmount(event.target.value);
                  mutation.reset();
                }}
                aria-invalid={Boolean(amountError)}
                aria-describedby={`${id}-amount-hint`}
              />
              <span
                id={`${id}-amount-hint`}
                className={amountError ? "ui-field__error" : "ui-field__hint"}
                aria-live="polite"
              >
                {amountError ? t.settlementDeltaInvalid : t.settlementDeltaHint}
              </span>
            </div>
            <div className="ui-field">
              <label htmlFor={`${id}-date`}>{t.settlementDate}</label>
              <DateInput
                id={`${id}-date`}
                required
                value={date}
                min="1900-01-01"
                max={today}
                disabled={busy}
                onChange={(event) => {
                  setDate(event.target.value);
                  mutation.reset();
                }}
                aria-invalid={Boolean(dateError)}
                aria-describedby={dateError ? `${id}-date-error` : undefined}
              />
              <span
                id={`${id}-date-error`}
                className="ui-field__error"
                aria-live="polite"
              >
                {dateError}
              </span>
            </div>
            <fieldset className="shared-fieldset" disabled={busy}>
              <legend>{t.settlementSplit}</legend>
              <Select
                aria-label={t.settlementSplit}
                value={split}
                aria-invalid={Boolean(splitError)}
                aria-describedby={`${id}-split-error`}
                onChange={(event) => {
                  setSplit(
                    event.target.value === "equal" ? "equal" : "original",
                  );
                  setCategory("");
                  mutation.reset();
                }}
              >
                <option value="original">{t.settlementOriginalSplit}</option>
                <option value="equal">{t.settlementEqualSplit}</option>
              </Select>
              {split === "equal" &&
                context.members.map(({ id, displayName }) => (
                  <label key={id}>
                    <input
                      type="checkbox"
                      checked={selected.includes(id)}
                      onChange={(event) => {
                        const checked = event.target.checked;
                        setSelected((current) =>
                          checked
                            ? [...current, id]
                            : current.filter((member) => member !== id),
                        );
                        if (id === expense.payerId && !checked) setCategory("");
                        mutation.reset();
                      }}
                    />
                    {displayName ?? t.balanceOther}
                  </label>
                ))}
              <span
                id={`${id}-split-error`}
                className="ui-field__error"
                aria-live="polite"
              >
                {splitError && t.sharedErrParticipants}
              </span>
            </fieldset>
            {personalSpaceId && (
              <FundingFields
                personalSpaceId={personalSpaceId}
                accountId={accountId}
                categoryId={categoryId}
                needsCategory={
                  needsCategory ||
                  Boolean(server.category) ||
                  Boolean(categoryId)
                }
                errors={{ account: accountError, category: categoryError }}
                disabled={busy}
                onChange={(change) => {
                  if (change.accountId !== undefined)
                    setAccount(change.accountId);
                  if (change.categoryId !== undefined)
                    setCategory(change.categoryId);
                  mutation.reset();
                }}
              />
            )}
          </>
        )}
        {giftNeedsCategory && personalSpaceId && (
          <CategoryField
            personalSpaceId={personalSpaceId}
            value={categoryId}
            disabled={busy}
            error={categoryError}
            onChange={(next) => {
              setCategory(next);
              mutation.reset();
            }}
          />
        )}
        {mutation.error &&
          !amountError &&
          !dateError &&
          !descriptionError &&
          !splitError &&
          !accountError &&
          !categoryError && <Alert tone="error">{t[message]}</Alert>}
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={busy}
            disabled={
              (adjusting || giftNeedsCategory) && (!personalSpaceId || empty)
            }
          >
            {title}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
