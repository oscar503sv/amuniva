import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import {
  type DialogHandle,
  Alert,
  Button,
  DateInput,
  Field,
} from "@amuniva/ui";
import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import type { Loan } from "../../lib/queries/loans";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import { parseAmountToMinor } from "../movement-form/amount";
import { FieldFrame } from "../obligations/field-frame";
import { invalidateLoanFinance, updateLoan } from "./commands";
import { loanActionError } from "./errors";
import {
  normalizeLoanText,
  normalizeRate,
  validCreditor,
  validLoanStartDate,
  validPaymentDay,
  validRate,
  validTerm,
} from "./form";

type FieldName =
  | "creditor"
  | "originalAmount"
  | "annualRate"
  | "termMonths"
  | "installment"
  | "paymentDay"
  | "startDate";
type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "creditor",
  "originalAmount",
  "annualRate",
  "termMonths",
  "installment",
  "paymentDay",
  "startDate",
];

export function LoanEditDialog({
  spaceId,
  loan,
  onClose,
  onDone,
}: {
  spaceId: string;
  loan: Loan;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const baseId = useId();
  const retryWait = useRetryWait();
  const required = loan.type === "LOAN";
  const [values, setValues] = useState({
    creditor: loan.creditor,
    originalAmount: loan.originalAmount,
    annualRate: loan.annualRate ?? "",
    termMonths: loan.termMonths !== null ? String(loan.termMonths) : "",
    installment: loan.installment ?? "",
    paymentDay: loan.paymentDay !== null ? String(loan.paymentDay) : "",
    startDate: loan.startDate ?? "",
  });
  const [errors, setErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<{
    message: Message;
    retryable: boolean;
  }>();
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    document.getElementById(`${baseId}-${field}`)?.focus();
  }, [errors, busy, baseId]);

  function update(field: keyof typeof values, value: string) {
    if (inFlight.current || values[field] === value) return;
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
    | { ok: true; body: ApiSchemas["PatchLoanRequest"] }
    | { ok: false; errors: FieldErrors } {
    const next: FieldErrors = {};
    const body: ApiSchemas["PatchLoanRequest"] = {};
    const creditor = normalizeLoanText(values.creditor);
    if (!validCreditor(values.creditor)) {
      next.creditor = "loanCreditorInvalid";
    } else if (creditor !== loan.creditor) {
      body.creditor = creditor;
    }
    const original = parseAmountToMinor(values.originalAmount.trim());
    if (!original.ok) {
      next.originalAmount = "loanOriginalAmountInvalid";
    } else {
      const current = parseAmountToMinor(loan.originalAmount);
      if (!current.ok || current.canonical !== original.canonical) {
        body.originalAmount = original.canonical;
      }
    }
    const rateRaw = values.annualRate.trim();
    if (!rateRaw) {
      if (required) next.annualRate = "loanAnnualRateInvalid";
      else if (loan.annualRate !== null) body.annualRate = null;
    } else if (!validRate(rateRaw)) {
      next.annualRate = "loanAnnualRateInvalid";
    } else {
      const normalized = normalizeRate(rateRaw);
      if (
        normalized !==
        (loan.annualRate === null ? null : normalizeRate(loan.annualRate))
      )
        body.annualRate = normalized;
    }
    const termRaw = values.termMonths.trim();
    if (!termRaw) {
      if (required) next.termMonths = "loanTermMonthsInvalid";
      else if (loan.termMonths !== null) body.termMonths = null;
    } else {
      const term = validTerm(termRaw);
      if (term === undefined) next.termMonths = "loanTermMonthsInvalid";
      else if (term !== loan.termMonths) body.termMonths = term;
    }
    const installmentRaw = values.installment.trim();
    if (!installmentRaw) {
      if (loan.installment !== null) body.installment = null;
    } else {
      const installment = parseAmountToMinor(installmentRaw);
      if (!installment.ok) {
        next.installment = "loanInstallmentInvalid";
      } else {
        const current = loan.installment
          ? parseAmountToMinor(loan.installment)
          : undefined;
        if (!current?.ok || current.canonical !== installment.canonical) {
          body.installment = installment.canonical;
        }
      }
    }
    const dayRaw = values.paymentDay.trim();
    if (!dayRaw) {
      if (required) next.paymentDay = "loanPaymentDayInvalid";
      else if (loan.paymentDay !== null) body.paymentDay = null;
    } else {
      const day = validPaymentDay(dayRaw);
      if (day === undefined) next.paymentDay = "loanPaymentDayInvalid";
      else if (day !== loan.paymentDay) body.paymentDay = day;
    }
    const dateRaw = values.startDate.trim();
    if (!dateRaw) {
      if (required) next.startDate = "loanStartDateInvalid";
      else if (loan.startDate !== null) body.startDate = null;
    } else if (!validLoanStartDate(dateRaw)) {
      next.startDate = "loanStartDateInvalid";
    } else if (dateRaw !== loan.startDate) {
      body.startDate = dateRaw;
    }
    if (Object.keys(next).length > 0) return { ok: false, errors: next };
    return { ok: true, body };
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
    if (Object.keys(result.body).length === 0) {
      dialogRef.current?.close(() => onDone("loanEditSaved"));
      return;
    }
    inFlight.current = true;
    setBusy(true);
    setErrors({});
    setFormError(undefined);
    try {
      await updateLoan(spaceId, loan.accountId, result.body);
      await invalidateLoanFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("loanEditSaved"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          const mapped: FieldErrors = {};
          const fields = failure.details.fields;
          if (Array.isArray(fields)) {
            for (const raw of fields) {
              const field = raw.replace(/^loan\./, "");
              if (field === "creditor") mapped.creditor = "loanCreditorInvalid";
              if (field === "originalAmount")
                mapped.originalAmount = "loanOriginalAmountInvalid";
              if (field === "annualRate")
                mapped.annualRate = "loanAnnualRateInvalid";
              if (field === "termMonths")
                mapped.termMonths = "loanTermMonthsInvalid";
              if (field === "installment")
                mapped.installment = "loanInstallmentInvalid";
              if (field === "paymentDay")
                mapped.paymentDay = "loanPaymentDayInvalid";
              if (field === "startDate")
                mapped.startDate = "loanStartDateInvalid";
            }
          }
          setErrors(mapped);
          setFormError({ message: "invalidInput", retryable: false });
          focusFirst(mapped);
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
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      title={t.loanEditTitle}
      focusKey={t.loanEditTitle}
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
          <legend className="visually-hidden">{t.loanEditTitle}</legend>
          <Field
            id={`${baseId}-creditor`}
            label={t.loanCreditor}
            autoComplete="off"
            maxLength={120}
            value={values.creditor}
            error={errors.creditor ? t[errors.creditor] : undefined}
            onChange={(event) => update("creditor", event.target.value)}
          />
          <Field
            id={`${baseId}-originalAmount`}
            label={`${t.loanOriginalAmount} (${loan.currency})`}
            inputMode="decimal"
            autoComplete="off"
            value={values.originalAmount}
            error={errors.originalAmount ? t[errors.originalAmount] : undefined}
            onChange={(event) => update("originalAmount", event.target.value)}
          />
          <Field
            id={`${baseId}-annualRate`}
            label={t.loanAnnualRate}
            inputMode="decimal"
            autoComplete="off"
            hint={t.loanAnnualRateHint}
            value={values.annualRate}
            error={errors.annualRate ? t[errors.annualRate] : undefined}
            onChange={(event) => update("annualRate", event.target.value)}
          />
          <Field
            id={`${baseId}-termMonths`}
            label={t.loanTermMonths}
            inputMode="numeric"
            autoComplete="off"
            hint={t.loanTermMonthsHint}
            value={values.termMonths}
            error={errors.termMonths ? t[errors.termMonths] : undefined}
            onChange={(event) => update("termMonths", event.target.value)}
          />
          <Field
            id={`${baseId}-installment`}
            label={`${t.loanInstallment} (${loan.currency})`}
            inputMode="decimal"
            autoComplete="off"
            value={values.installment}
            error={errors.installment ? t[errors.installment] : undefined}
            onChange={(event) => update("installment", event.target.value)}
          />
          <Field
            id={`${baseId}-paymentDay`}
            label={t.loanPaymentDay}
            inputMode="numeric"
            autoComplete="off"
            hint={t.loanPaymentDayHint}
            value={values.paymentDay}
            error={errors.paymentDay ? t[errors.paymentDay] : undefined}
            onChange={(event) => update("paymentDay", event.target.value)}
          />
          <FieldFrame
            id={`${baseId}-startDate`}
            label={t.loanStartDate}
            error={errors.startDate ? t[errors.startDate] : undefined}
          >
            {({ describedBy, invalid }) => (
              <DateInput
                id={`${baseId}-startDate`}
                min="1900-01-01"
                max="9999-12-31"
                value={values.startDate}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) => update("startDate", event.target.value)}
              />
            )}
          </FieldFrame>
        </fieldset>
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t.save}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
