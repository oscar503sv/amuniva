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
import type { Category } from "../../lib/queries/categories";
import { useLoanSuggestion } from "../../lib/queries/loans";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import {
  FORBIDDEN_DESCRIPTION_RE,
  MAX_MINOR_UNITS,
  parseNonNegativeAmountToMinor,
} from "../movement-form/amount";
import { todayInTimeZone, validateEffectiveDate } from "../movement-form/date";
import { FieldFrame } from "../obligations/field-frame";
import {
  payOccurrenceLoan,
  recordLoanPayment,
  invalidateLoanFinance,
} from "./commands";
import { loanActionError } from "./errors";
import { isReceivableAccountType } from "../receivables/form";

type Account = ApiSchemas["Account"];
type BreakdownField =
  | "accountId"
  | "principal"
  | "interest"
  | "fees"
  | "categoryId"
  | "effectiveDate"
  | "description";
type FieldName = BreakdownField | "total";
type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "accountId",
  "principal",
  "interest",
  "fees",
  "total",
  "categoryId",
  "effectiveDate",
  "description",
];

function amountError(
  parsed: ReturnType<typeof parseNonNegativeAmountToMinor>,
  field: "principal" | "interest" | "fees",
): Message | undefined {
  if (parsed.ok) return undefined;
  if (field === "principal") return "loanPrincipalInvalid";
  if (field === "interest") return "loanInterestInvalid";
  return "loanFeesInvalid";
}

export function LoanPaymentDialog({
  spaceId,
  loanAccountId,
  occurrenceId,
  currency,
  timeZone,
  accounts,
  categories,
  preferredAccountId,
  title,
  successMessage = "loanPaymentSaved",
  onClose,
  onDone,
}: {
  spaceId: string;
  loanAccountId: string;
  occurrenceId?: string;
  currency: string;
  timeZone: string;
  accounts: Account[];
  categories: Category[];
  preferredAccountId?: string;
  title?: string;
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
  const suggestion = useLoanSuggestion(spaceId, loanAccountId, today, true);
  const activeAssets = accounts.filter(
    (account) =>
      account.status === "ACTIVE" &&
      account.class === "ASSET" &&
      !isReceivableAccountType(account.type),
  );
  const expenseCategories = categories.filter(
    (category) => category.kind === "EXPENSE" && category.active,
  );
  const [values, setValues] = useState(() => ({
    accountId:
      preferredAccountId &&
      accounts.some(
        (account) =>
          account.id === preferredAccountId &&
          account.status === "ACTIVE" &&
          account.class === "ASSET" &&
          !isReceivableAccountType(account.type),
      )
        ? preferredAccountId
        : "",
    principal: "",
    interest: "",
    fees: "",
    categoryId: "",
    effectiveDate: today,
    description: "",
  }));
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
  const breakdownTouched = useRef(false);
  const suggestionApplied = useRef(false);
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    if (
      !suggestion.data ||
      suggestionApplied.current ||
      breakdownTouched.current
    )
      return;
    suggestionApplied.current = true;
    const data = suggestion.data;
    setValues((previous) => ({
      ...previous,
      principal: data.principal,
      interest: data.interest,
      fees: data.fees,
    }));
  }, [suggestion.data]);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    const target =
      field === "total" ? `${baseId}-principal` : `${baseId}-${field}`;
    document.getElementById(target)?.focus();
  }, [errors, busy, baseId]);

  function releaseKey() {
    attempt.current = undefined;
  }

  function update(field: keyof typeof values, value: string) {
    if (inFlight.current || values[field] === value) return;
    releaseKey();
    if (field === "principal" || field === "interest" || field === "fees")
      breakdownTouched.current = true;
    setValues((previous) => ({ ...previous, [field]: value }));
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field as FieldName];
      if (field === "principal" || field === "interest" || field === "fees")
        delete next.total;
      return next;
    });
    setFormError(undefined);
  }

  const principalParsed = parseNonNegativeAmountToMinor(
    values.principal.trim(),
  );
  const interestParsed = parseNonNegativeAmountToMinor(values.interest.trim());
  const feesParsed = parseNonNegativeAmountToMinor(values.fees.trim());
  const breakdownValid =
    principalParsed.ok && interestParsed.ok && feesParsed.ok;
  const totalMinor = breakdownValid
    ? principalParsed.minor + interestParsed.minor + feesParsed.minor
    : undefined;

  function focusFirst(current: FieldErrors) {
    const first = FIELD_ORDER.find((field) => current[field]);
    if (first) pendingFocus.current = first;
  }

  function validate():
    | {
        ok: true;
        body: ApiSchemas["LoanPaymentRequest"];
      }
    | { ok: false; errors: FieldErrors } {
    const next: FieldErrors = {};
    if (!values.accountId) {
      next.accountId = "loanPaymentSelectAccount";
    } else if (
      !activeAssets.some((account) => account.id === values.accountId)
    ) {
      next.accountId = "loanAccountInvalid";
    }
    const principalError = amountError(principalParsed, "principal");
    if (principalError) next.principal = principalError;
    const interestError = amountError(interestParsed, "interest");
    if (interestError) next.interest = interestError;
    const feesError = amountError(feesParsed, "fees");
    if (feesError) next.fees = feesError;
    if (
      breakdownValid &&
      (totalMinor! === 0n || totalMinor! > MAX_MINOR_UNITS)
    ) {
      next.total = "loanPaymentTotalInvalid";
    }
    if (
      values.categoryId &&
      !expenseCategories.some((category) => category.id === values.categoryId)
    ) {
      next.categoryId = "loanCategoryInvalid";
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
    } else if (!values.effectiveDate) {
      next.effectiveDate = "loanDateRequired";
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
    if (
      Object.keys(next).length > 0 ||
      !principalParsed.ok ||
      !interestParsed.ok ||
      !feesParsed.ok ||
      totalMinor === undefined
    ) {
      return { ok: false, errors: next };
    }
    return {
      ok: true,
      body: {
        accountId: values.accountId,
        principal: principalParsed.canonical,
        interest: interestParsed.canonical,
        fees: feesParsed.canonical,
        ...(values.categoryId ? { categoryId: values.categoryId } : {}),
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
    const fingerprint = JSON.stringify([
      spaceId,
      occurrenceId ?? "",
      loanAccountId,
      body,
    ]);
    if (attempt.current?.fingerprint !== fingerprint) {
      attempt.current = { fingerprint, key: crypto.randomUUID() };
    }
    const key = attempt.current.key;
    try {
      if (occurrenceId) {
        await payOccurrenceLoan(spaceId, occurrenceId, body, key);
      } else {
        await recordLoanPayment(spaceId, loanAccountId, body, key);
      }
      attempt.current = undefined;
      await invalidateLoanFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone(successMessage));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          releaseKey();
          const mapped: FieldErrors = {};
          const fields = failure.details.fields;
          if (Array.isArray(fields)) {
            for (const field of fields) {
              if (field === "accountId")
                mapped.accountId = "loanAccountInvalid";
              if (field === "principal")
                mapped.principal = "loanPrincipalInvalid";
              if (field === "interest") mapped.interest = "loanInterestInvalid";
              if (field === "fees") mapped.fees = "loanFeesInvalid";
              if (field === "amount" || field === "total")
                mapped.total = "loanPaymentTotalInvalid";
              if (field === "categoryId")
                mapped.categoryId = "loanCategoryInvalid";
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
          releaseKey();
          setErrors({ accountId: "loanInsufficientCash" });
          setFormError(undefined);
          pendingFocus.current = "accountId";
        } else if (failure.status === 409) {
          releaseKey();
          const message: Message =
            failure.code === "IDEMPOTENCY_KEY_REUSED"
              ? "loanKeyConflict"
              : failure.code === "OBLIGATION_STATE_CONFLICT"
                ? "paymentsStateConflict"
                : "loanStateConflict";
          setErrors({});
          setFormError({ message, retryable: false });
          await invalidateLoanFinance(queryClient, spaceId);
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
          releaseKey();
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

  const dialogTitle = title ?? t.loanPaymentTitle;
  const errorId = `${baseId}-total-error`;
  const totalText =
    totalMinor !== undefined && !(totalMinor > MAX_MINOR_UNITS)
      ? renderMoney(totalMinor.toString(), locale, currency)
      : "—";

  return (
    <FinanceDialog
      ref={dialogRef}
      privateMovement
      title={dialogTitle}
      focusKey={dialogTitle}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        className="finance-form loan-payment-form"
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
        {suggestion.isPending && (
          <p className="loan-hint" role="status">
            {t.loanPaymentSuggestionLoading}
          </p>
        )}
        {suggestion.isError && <Alert>{t.loanPaymentSuggestionError}</Alert>}
        <fieldset disabled={busy} className="payments-fieldset">
          <legend className="visually-hidden">{dialogTitle}</legend>
          <FieldFrame
            id={`${baseId}-accountId`}
            label={t.loanPaymentPayer}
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
          <fieldset className="payments-fieldset loan-payment-breakdown">
            <legend>{t.loanPaymentBreakdown}</legend>
            <p className="loan-hint">{t.loanPaymentSuggestedHint}</p>
            <Field
              id={`${baseId}-principal`}
              label={t.loanPrincipal}
              inputMode="decimal"
              autoComplete="off"
              value={values.principal}
              error={errors.principal ? t[errors.principal] : undefined}
              onChange={(event) => update("principal", event.target.value)}
            />
            <Field
              id={`${baseId}-interest`}
              label={t.loanInterest}
              inputMode="decimal"
              autoComplete="off"
              value={values.interest}
              error={errors.interest ? t[errors.interest] : undefined}
              onChange={(event) => update("interest", event.target.value)}
            />
            <Field
              id={`${baseId}-fees`}
              label={t.loanFees}
              inputMode="decimal"
              autoComplete="off"
              value={values.fees}
              error={errors.fees ? t[errors.fees] : undefined}
              onChange={(event) => update("fees", event.target.value)}
            />
            <div className="loan-payment-total" aria-live="polite">
              <span>{t.loanPaymentTotal}</span>
              <strong>{totalText}</strong>
              <div aria-live="polite">
                {errors.total && (
                  <span id={errorId} className="ui-field__error">
                    {t[errors.total]}
                  </span>
                )}
              </div>
            </div>
            <p className="loan-hint">{t.loanPaymentBudgetHint}</p>
          </fieldset>
          <FieldFrame
            id={`${baseId}-categoryId`}
            label={t.loanPaymentCategory}
            error={errors.categoryId ? t[errors.categoryId] : undefined}
          >
            {({ describedBy, invalid }) => (
              <Select
                id={`${baseId}-categoryId`}
                value={values.categoryId}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) => update("categoryId", event.target.value)}
              >
                <option value="">{t.loanPaymentNoCategory}</option>
                {expenseCategories.map((category) => (
                  <option key={category.id} value={category.id}>
                    {category.name}
                  </option>
                ))}
              </Select>
            )}
          </FieldFrame>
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
            {t.loanPaymentSubmit}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
