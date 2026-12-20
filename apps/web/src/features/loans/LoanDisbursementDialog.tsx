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
  parseAmountToMinor,
} from "../movement-form/amount";
import { todayInTimeZone, validateEffectiveDate } from "../movement-form/date";
import { FieldFrame } from "../obligations/field-frame";
import { invalidateLoanFinance, recordLoanDisbursement } from "./commands";
import { loanActionError } from "./errors";
import { isReceivableAccountType } from "../receivables/form";

type Account = ApiSchemas["Account"];
type FieldName = "accountId" | "amount" | "effectiveDate" | "description";
type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "accountId",
  "amount",
  "effectiveDate",
  "description",
];

export function LoanDisbursementDialog({
  spaceId,
  loanAccountId,
  currency,
  timeZone,
  accounts,
  successMessage = "loanDisbursementSaved",
  onClose,
  onDone,
}: {
  spaceId: string;
  loanAccountId: string;
  currency: string;
  timeZone: string;
  accounts: Account[];
  successMessage?: Message;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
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
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const attempt = useRef<{ fingerprint: string; key: string } | undefined>(
    undefined,
  );
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    document.getElementById(`${baseId}-${field}`)?.focus();
  }, [errors, busy, baseId]);

  function update(field: keyof typeof values, value: string) {
    if (inFlight.current || values[field] === value) return;
    attempt.current = undefined;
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
    const parsed = parseAmountToMinor(values.amount.trim());
    if (!parsed.ok) {
      next.amount =
        parsed.reason === "empty"
          ? "loanAmountRequired"
          : parsed.reason === "zero"
            ? "loanAmountZero"
            : parsed.reason === "tooLarge"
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
    if (Object.keys(next).length > 0 || !parsed.ok) {
      return { ok: false, errors: next };
    }
    return {
      ok: true,
      body: {
        accountId: values.accountId,
        amount: parsed.canonical,
        effectiveDate: values.effectiveDate,
        ...(description ? { description } : {}),
      },
    };
  }

  async function submit(event?: FormEvent) {
    event?.preventDefault();
    if (inFlight.current || retryWait.blocked) return;
    retryWait.clear();
    const result = validate();
    if (!result.ok) {
      setErrors(result.errors);
      setFormError(undefined);
      focusFirst(result.errors);
      return;
    }
    inFlight.current = true;
    setBusy(true);
    setErrors({});
    setFormError(undefined);
    const body = result.body;
    const fingerprint = JSON.stringify([spaceId, loanAccountId, body]);
    if (attempt.current?.fingerprint !== fingerprint) {
      attempt.current = { fingerprint, key: crypto.randomUUID() };
    }
    const key = attempt.current.key;
    try {
      await recordLoanDisbursement(spaceId, loanAccountId, body, key);
      attempt.current = undefined;
      await invalidateLoanFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone(successMessage));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          attempt.current = undefined;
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
          attempt.current = undefined;
          setErrors({ accountId: "loanInsufficientCash" });
          setFormError(undefined);
          pendingFocus.current = "accountId";
        } else if (failure.status === 409) {
          attempt.current = undefined;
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
          attempt.current = undefined;
          setFormError({ message: loanActionError(failure), retryable: false });
        }
      } else {
        setFormError({ message: "loanNetworkError", retryable: true });
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  const parsedPreview = parseAmountToMinor(values.amount.trim());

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
          {parsedPreview.ok && (
            <p className="loan-hint" role="status" aria-live="polite">
              {renderMoney(parsedPreview.minor.toString(), locale, currency)}
            </p>
          )}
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
