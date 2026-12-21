import { personalWrite } from "../../lib/idempotent-write";
import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import {
  type DialogHandle,
  Alert,
  Button,
  DateInput,
  Field,
  Select,
} from "@amuniva/ui";
import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import {
  FORBIDDEN_DESCRIPTION_RE,
  moneyStringToMinor,
  parseAmountToMinor,
  type MinorUnits,
} from "../../lib/money";
import { loanKeys, type Loan } from "../../lib/queries/loans";
import { useWriteMutation } from "../../lib/use-write-mutation";
import {
  todayInTimeZone,
  validateEffectiveDate,
} from "../../lib/effective-date";
import { FieldFrame } from "../obligations";
import {
  invalidateLoanFinance,
  recordLoanDisbursement,
} from "../../lib/commands/loans";
import { loanActionError } from "./errors";
import { isReceivableAccountType } from "../receivables";

type Account = ApiSchemas["Account"];
type FieldName = "accountId" | "amount" | "effectiveDate" | "description";
type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "accountId",
  "amount",
  "effectiveDate",
  "description",
];

function exceedsOriginalAmount(loan: Loan, increase: MinorUnits = 0n) {
  if (loan.type !== "LOAN") return false;
  const pending = BigInt(
    moneyStringToMinor(loan.pendingBalance, loan.currency),
  );
  const original = BigInt(
    moneyStringToMinor(loan.originalAmount, loan.currency),
  );
  return pending + increase > original;
}

export function LoanDisbursementDialog({
  spaceId,
  loanAccountId,
  loan,
  timeZone,
  accounts,
  onClose,
  onDone,
}: {
  spaceId: string;
  loanAccountId: string;
  loan: Loan;
  timeZone: string;
  accounts: Account[];
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const { currency } = loan;
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const queryClient = useQueryClient();
  const baseId = useId();
  const today = todayInTimeZone(timeZone);
  const retryWait = useRetryWait();
  const activeAssets = accounts.filter(
    (account) =>
      account.status === "ACTIVE" &&
      account.class === "ASSET" &&
      !isReceivableAccountType(account.type),
  );
  const [values, setValues] = useState({
    accountId: "",
    amount: "",
    effectiveDate: today,
    description: "",
  });
  const [errors, setErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<{
    message: Message;
    retryable: boolean;
  }>();
  const parsedAmount = parseAmountToMinor(values.amount.trim());
  const showWarning =
    parsedAmount.ok && exceedsOriginalAmount(loan, parsedAmount.minor);
  const mutation = useWriteMutation({
    mutationFn: (body: ApiSchemas["LoanDisbursementRequest"]) =>
      personalWrite(
        queryClient,
        spaceId,
        `loan-disbursement:${loanAccountId}`,
        body,
        (key) => recordLoanDisbursement(spaceId, loanAccountId, body, key),
      ),
    onSuccess: async () => {
      await invalidateLoanFinance(queryClient, spaceId);
      // Prefer the refreshed balance, which can include concurrent payments.
      const refreshed = queryClient.getQueryState<Loan>(
        loanKeys.detail(spaceId, loanAccountId),
      );
      const suggestEdit =
        refreshed?.status === "success" && refreshed.data
          ? exceedsOriginalAmount(refreshed.data)
          : showWarning;
      dialogRef.current?.close(() =>
        onDone(
          suggestEdit ? "loanDisbursementSavedReview" : "loanDisbursementSaved",
        ),
      );
    },
  });
  const busy = mutation.isPending;
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    document.getElementById(`${baseId}-${field}`)?.focus();
  }, [errors, busy, baseId]);

  function update(field: keyof typeof values, value: string) {
    if (busy || values[field] === value) return;
    setValues((previous) => ({ ...previous, [field]: value }));
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field as FieldName];
      return next;
    });
    setFormError(undefined);
  }

  function focusFirst(current: FieldErrors) {
    const first = FIELD_ORDER.find((field) => current[field]);
    if (first) pendingFocus.current = first;
  }

  function validate():
    | { ok: true; body: ApiSchemas["LoanDisbursementRequest"] }
    | { ok: false; errors: FieldErrors } {
    const next: FieldErrors = {};
    if (!values.accountId) {
      next.accountId = "loanPaymentSelectAccount";
    } else if (
      !activeAssets.some((account) => account.id === values.accountId)
    ) {
      next.accountId = "loanAccountInvalid";
    }
    if (!parsedAmount.ok) {
      next.amount =
        parsedAmount.reason === "empty"
          ? "loanAmountRequired"
          : parsedAmount.reason === "zero"
            ? "loanAmountZero"
            : parsedAmount.reason === "tooLarge"
              ? "loanAmountTooLarge"
              : "loanAmountInvalid";
    }
    const dateError = validateEffectiveDate(values.effectiveDate, today);
    if (dateError) {
      next.effectiveDate =
        dateError === "empty"
          ? "loanDateRequired"
          : dateError === "future"
            ? "loanDateFuture"
            : dateError === "tooOld"
              ? "loanDateTooOld"
              : "loanDateInvalid";
    }
    const rawDescription = values.description.trim();
    const description = rawDescription.normalize("NFC");
    if (
      description &&
      ([...description].length > 500 ||
        FORBIDDEN_DESCRIPTION_RE.test(rawDescription))
    ) {
      next.description = "loanDescriptionInvalid";
    }
    if (Object.keys(next).length > 0 || !parsedAmount.ok) {
      return { ok: false, errors: next };
    }
    return {
      ok: true,
      body: {
        accountId: values.accountId,
        amount: parsedAmount.canonical,
        effectiveDate: values.effectiveDate,
        ...(description ? { description } : {}),
      },
    };
  }

  async function submit(event?: FormEvent) {
    event?.preventDefault();
    if (busy || retryWait.blocked) return;
    retryWait.clear();
    const result = validate();
    if (!result.ok) {
      setErrors(result.errors);
      setFormError(undefined);
      focusFirst(result.errors);
      return;
    }
    setErrors({});
    setFormError(undefined);
    try {
      await mutation.mutateAsync(result.body);
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          const mapped: FieldErrors = {};
          const fields = failure.details.fields;
          if (Array.isArray(fields)) {
            for (const field of fields) {
              if (field === "accountId")
                mapped.accountId = "loanAccountInvalid";
              if (field === "amount") mapped.amount = "loanAmountInvalid";
              if (field === "effectiveDate")
                mapped.effectiveDate = "loanDateInvalid";
              if (field === "description")
                mapped.description = "loanDescriptionInvalid";
            }
          }
          setErrors(mapped);
          setFormError({ message: "invalidInput", retryable: false });
          focusFirst(mapped);
        } else if (
          failure.status === 422 ||
          failure.code === "INSUFFICIENT_CASH"
        ) {
          setErrors({ accountId: "loanInsufficientCash" });
          setFormError(undefined);
          pendingFocus.current = "accountId";
        } else if (failure.status === 409) {
          setFormError({
            message:
              failure.code === "IDEMPOTENCY_KEY_REUSED"
                ? "loanKeyConflict"
                : "loanStateConflict",
            retryable: false,
          });
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setFormError({ message: "rateLimited", retryable: true });
        } else if (
          failure.status === 503 ||
          failure.code === "TRANSIENT_CONFLICT"
        ) {
          setFormError({ message: "loanTransientError", retryable: true });
        } else if (failure.status >= 500) {
          setFormError({ message: "loanServerError", retryable: true });
        } else {
          setFormError({ message: loanActionError(failure), retryable: false });
        }
      } else {
        setFormError({ message: "loanNetworkError", retryable: true });
      }
    }
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      privateMovement
      title={t.loanDisbursementTitle}
      focusKey={t.loanDisbursementTitle}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        className="finance-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <Alert>
          {formError && !retryWait.wait ? t[formError.message] : undefined}
        </Alert>
        <RetryWait wait={retryWait.wait} />
        {formError?.retryable && (
          <Button
            variant="secondary"
            busy={busy}
            disabled={retryWait.blocked}
            onClick={() => void submit()}
          >
            {t.retry}
          </Button>
        )}
        <fieldset disabled={busy} className="payments-fieldset">
          <legend className="visually-hidden">{t.loanDisbursementTitle}</legend>
          <FieldFrame
            id={`${baseId}-accountId`}
            label={t.loanDisbursementAccountLabel}
            error={errors.accountId ? t[errors.accountId] : undefined}
          >
            {({ describedBy, invalid }) => (
              <Select
                id={`${baseId}-accountId`}
                value={values.accountId}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) => update("accountId", event.target.value)}
              >
                <option value="">{t.loanPaymentSelectAccount}</option>
                {activeAssets.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}
                  </option>
                ))}
              </Select>
            )}
          </FieldFrame>
          <Field
            id={`${baseId}-amount`}
            label={`${t.loanDisbursementAmount} (${currency})`}
            inputMode="decimal"
            autoComplete="off"
            value={values.amount}
            error={errors.amount ? t[errors.amount] : undefined}
            onChange={(event) => update("amount", event.target.value)}
          />
          {parsedAmount.ok && (
            <p className="loan-hint" role="status" aria-live="polite">
              {renderMoney(parsedAmount.minor.toString(), locale, currency)}
            </p>
          )}
          <Alert tone="warning">
            {showWarning && !busy && !mutation.isSuccess
              ? t.loanDisbursementWarning
              : undefined}
          </Alert>
          <FieldFrame
            id={`${baseId}-effectiveDate`}
            label={t.loanPaymentDate}
            error={errors.effectiveDate ? t[errors.effectiveDate] : undefined}
          >
            {({ describedBy, invalid }) => (
              <DateInput
                id={`${baseId}-effectiveDate`}
                min="1970-01-01"
                max={today}
                value={values.effectiveDate}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) =>
                  update("effectiveDate", event.target.value)
                }
              />
            )}
          </FieldFrame>
          <Field
            id={`${baseId}-description`}
            label={t.loanPaymentDescription}
            autoComplete="off"
            value={values.description}
            error={errors.description ? t[errors.description] : undefined}
            onChange={(event) => update("description", event.target.value)}
          />
        </fieldset>
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t.loanDisbursementSubmit}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
