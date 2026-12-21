import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { formatCivilDate } from "../../lib/obligation-dates";
import { ApiError } from "@amuniva/api-client";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { useQueryClient } from "@tanstack/react-query";
import { Alert, Button, DateInput, Select } from "@amuniva/ui";
import type { DialogHandle } from "@amuniva/ui";
import { useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import { useAccounts } from "../../lib/queries/accounts";
import { usePersonalSpace } from "../../lib/queries/spaces";
import { FinanceDialog, FinanceDialogActions, QueryState } from "../finance";
import { formatMinorToDecimal, parseAmountToMinor } from "../../lib/money";
import {
  todayInTimeZone,
  validateEffectiveDate,
} from "../../lib/effective-date";
import {
  invalidateSharedExpenses,
  sharedExpenseError,
  useIdempotentExpenseWrite,
  validationFields,
} from "../../lib/commands/shared-expenses";
import { writePayment } from "../../lib/commands/settlements";
import type {
  Command,
  Payment,
  Registration,
} from "../../lib/queries/settlements";

export type PaymentAction =
  | { kind: "REGISTER"; maximum: bigint }
  | { kind: Command["action"]; payment?: Payment };

export const paymentLabels = {
  REGISTER: "reimbursementPay",
  CONFIRM: "reimbursementConfirm",
  DISPUTE: "reimbursementDispute",
  CANCEL: "reimbursementCancel",
} as const satisfies Record<PaymentAction["kind"], Message>;

type DisputeReason = NonNullable<Command["reason"]>;

export const disputeLabels = {
  NOT_RECEIVED: "reimbursementNotReceived",
  WRONG_AMOUNT: "reimbursementWrongAmount",
  OTHER: "reimbursementOtherReason",
} as const satisfies Record<DisputeReason, Message>;

const reasons = Object.keys(disputeLabels) as DisputeReason[];

export function settlementError(error: unknown): Message {
  if (error instanceof ApiError) {
    const code: string = error.code;
    switch (code) {
      case "OPEN_REIMBURSEMENT_LIMIT":
        return "reimbursementOpenLimit";
      case "ACCOUNT_ARCHIVED":
        return "sharedAccountUnavailable";
      case "LAST_ADMIN":
        return "settlementLastAdmin";
      case "VALIDATION_FAILED":
        return "invalidInput";
    }
  }
  return sharedExpenseError(error);
}

export function PaymentDialog({
  action,
  available,
  counterpartyId,
  counterpartyName,
  householdId,
  selfId,
  timeZone,
  personal,
  onClose,
  onDone,
}: {
  action: PaymentAction;
  available: boolean;
  counterpartyId: string;
  counterpartyName: string;
  householdId: string;
  selfId: string;
  timeZone: string;
  personal: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const id = useId();
  const dialog = useRef<DialogHandle>(null);
  const client = useQueryClient();
  const space = usePersonalSpace();
  const today = todayInTimeZone(timeZone);
  const register = action.kind === "REGISTER";
  const needsAccount = register || action.kind === "CONFIRM";
  const maximum = action.kind === "REGISTER" ? action.maximum : 0n;
  const accounts = useAccounts(space.data?.id ?? "", "ACTIVE", needsAccount);
  const eligible =
    accounts.data?.filter(
      ({ type }) =>
        type === "BANK" || type === "CASH" || type === "OTHER_ASSET",
    ) ?? [];
  const [accountId, setAccount] = useState("");
  const [amount, setAmount] = useState<string>(() =>
    formatMinorToDecimal(maximum),
  );
  const [date, setDate] = useState(today);
  const [reason, setReason] = useState<DisputeReason>();
  const [submitted, setSubmitted] = useState(false);
  const retryWait = useRetryWait();
  const write = useIdempotentExpenseWrite(selfId, householdId);

  const mutation = useWriteMutation({
    mutationFn: (
      request: { body: Registration } | { id: string; body: Command },
    ) =>
      write(
        `reimbursement:${"id" in request ? request.id : counterpartyId}:${action.kind}`,
        request,
        (key) => writePayment(householdId, personal, key, request),
      ),
    onError: (error) => {
      retryWait.block(error);
      if (!(error instanceof ApiError)) return;
      const missing = error.status === 403 || error.status === 404;
      if (missing || error.status === 409 || error.status === 422)
        void invalidateSharedExpenses(client, householdId, "ledger");
    },
    onSuccess: async () => {
      onDone();
      await invalidateSharedExpenses(
        client,
        householdId,
        action.kind === "DISPUTE" ? "balances" : "ledger",
      );
      dialog.current?.close();
    },
  });

  const parsed = parseAmountToMinor(amount.trim());
  const validAccount = eligible.some(({ id }) => id === accountId);
  const invalidDate = validateEffectiveDate(date, today, "1900-01-01");
  const fields = validationFields(mutation.error);
  const errorCode =
    mutation.error instanceof ApiError ? mutation.error.code : undefined;
  const amountError =
    register &&
    (fields.includes("totalMinor") || fields.includes("amountMinor")
      ? t.sharedErrAmount
      : submitted && !parsed.ok
        ? t.sharedErrAmount
        : submitted && parsed.ok && parsed.minor > maximum
          ? t.reimbursementLimit
          : errorCode === "SHARED_EXPENSE_STATE_CONFLICT"
            ? t.reimbursementConflict
            : undefined);
  const accountError =
    needsAccount &&
    (fields.includes("accountId") || (submitted && !validAccount)
      ? t.sharedAccountUnavailable
      : errorCode?.startsWith("INSUFFICIENT_")
        ? t[settlementError(mutation.error)]
        : undefined);
  const dateError =
    register &&
    (fields.includes("effectiveDate") ||
    fields.includes("expenseDate") ||
    (submitted && invalidDate)
      ? invalidDate && invalidDate !== "future"
        ? t.sharedErrDateInvalid
        : t.sharedErrDateFuture
      : undefined);

  const reasonError =
    action.kind === "DISPUTE" &&
    (fields.includes("reason") || (submitted && !reason));

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (mutation.isPending || !available || retryWait.blocked) return;
    retryWait.clear();
    setSubmitted(true);
    mutation.reset();
    if (
      (needsAccount && !validAccount) ||
      (action.kind === "DISPUTE" && !reason)
    )
      return;
    if (action.kind === "REGISTER") {
      if (!parsed.ok || parsed.minor > maximum || invalidDate) return;
      mutation.mutate({
        body: {
          accountId,
          counterpartyId,
          amountMinor: parsed.minor.toString(),
          effectiveDate: date,
        },
      });
    } else if (action.payment) {
      mutation.mutate({
        id: action.payment.id,
        body: {
          action: action.kind,
          counterpartyId,
          ...(needsAccount && { accountId }),
          ...(action.kind === "DISPUTE" && { reason }),
        },
      });
    }
  }

  return (
    <FinanceDialog
      ref={dialog}
      title={t[paymentLabels[action.kind]]}
      onClose={onClose}
      closeDisabled={mutation.isPending}
      privateMovement={needsAccount}
    >
      <form className="shared-fieldset" onSubmit={submit} noValidate>
        {action.kind !== "REGISTER" && action.payment && (
          <dl className="shared-facts">
            <div>
              <dt>{t.settlementAmount}</dt>
              <dd>{moneyText(action.payment.amountMinor, locale)}</dd>
            </div>
            <div>
              <dt>{t.settlementDate}</dt>
              <dd>
                <time dateTime={action.payment.effectiveDate}>
                  {formatCivilDate(action.payment.effectiveDate, locale)}
                </time>
              </dd>
            </div>
            <div>
              <dt>{t.reimbursementCounterparty}</dt>
              <dd>{counterpartyName}</dd>
            </div>
          </dl>
        )}
        {action.kind === "DISPUTE" && (
          <>
            <p>{t.reimbursementDisputeHint}</p>
            <div className="ui-field">
              <label htmlFor={`${id}-reason`}>{t.reimbursementReason}</label>
              <Select
                id={`${id}-reason`}
                value={reason ?? ""}
                required
                disabled={mutation.isPending}
                aria-invalid={Boolean(reasonError)}
                aria-describedby={`${id}-reason-error`}
                onChange={(event) => {
                  const value = event.target.value;
                  setReason(reasons.find((option) => option === value));
                  mutation.reset();
                }}
              >
                <option value="">{t.reimbursementChooseReason}</option>
                {reasons.map((option) => (
                  <option key={option} value={option}>
                    {t[disputeLabels[option]]}
                  </option>
                ))}
              </Select>
              <span
                id={`${id}-reason-error`}
                className="ui-field__error"
                aria-live="polite"
              >
                {reasonError && t.reimbursementChooseReason}
              </span>
            </div>
          </>
        )}
        {action.kind === "CANCEL" && <p>{t.reimbursementCancelHint}</p>}
        {register && (
          <>
            <div className="ui-field">
              <label htmlFor={`${id}-amount`}>{t.settlementAmount}</label>
              <input
                disabled={mutation.isPending}
                className="ui-control"
                id={`${id}-amount`}
                inputMode="decimal"
                maxLength={24}
                value={amount}
                onChange={(event) => {
                  setAmount(event.target.value);
                  mutation.reset();
                }}
                aria-invalid={Boolean(amountError)}
                aria-describedby={`${id}-amount-hint ${id}-amount-error`}
              />
              <span
                id={`${id}-amount-error`}
                aria-live="polite"
                className="ui-field__error"
              >
                {amountError}
              </span>
              <span id={`${id}-amount-hint`} className="ui-field__hint">
                {t.reimbursementMaximum.replace(
                  "{amount}",
                  moneyText(maximum.toString(), locale),
                )}
              </span>
            </div>
            <div className="ui-field">
              <label htmlFor={`${id}-date`}>{t.settlementDate}</label>
              <DateInput
                disabled={mutation.isPending}
                id={`${id}-date`}
                value={date}
                min="1900-01-01"
                max={today}
                onChange={(event) => {
                  setDate(event.target.value);
                  mutation.reset();
                }}
                aria-invalid={Boolean(dateError)}
                aria-describedby={`${id}-date-error`}
              />
              <span
                id={`${id}-date-error`}
                className="ui-field__error"
                aria-live="polite"
              >
                {dateError}
              </span>
            </div>
          </>
        )}
        {needsAccount && (
          <div className="ui-field">
            <label htmlFor={`${id}-account`}>{t.reimbursementAccount}</label>
            <QueryState query={space} />
            {space.data && <QueryState query={accounts} />}
            <Select
              id={`${id}-account`}
              value={accountId}
              disabled={!eligible.length || mutation.isPending}
              aria-invalid={Boolean(accountError)}
              aria-describedby={`${id}-account-error`}
              onChange={(event) => {
                setAccount(event.target.value);
                mutation.reset();
              }}
            >
              <option value="">{t.sharedFundingAccountPlaceholder}</option>
              {eligible.map(({ id, name }) => (
                <option value={id} key={id}>
                  {name}
                </option>
              ))}
            </Select>
            <span
              id={`${id}-account-error`}
              aria-live="polite"
              className={accountError ? "ui-field__error" : "ui-field__hint"}
            >
              {accountError ||
                (accounts.isSuccess &&
                  !eligible.length &&
                  t.reimbursementNoAccounts)}
            </span>
          </div>
        )}
        {!available && !mutation.isSuccess && !mutation.isPending && (
          <Alert tone="error">{t.reimbursementActionUnavailable}</Alert>
        )}
        <RetryWait wait={retryWait.wait} />
        {available &&
          !retryWait.wait &&
          mutation.error &&
          !amountError &&
          !accountError &&
          !dateError &&
          !reasonError && (
            <Alert tone="error">{t[settlementError(mutation.error)]}</Alert>
          )}
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={mutation.isPending}
            disabled={
              !available ||
              retryWait.blocked ||
              (needsAccount && !eligible.length)
            }
          >
            {t[paymentLabels[action.kind]]}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
