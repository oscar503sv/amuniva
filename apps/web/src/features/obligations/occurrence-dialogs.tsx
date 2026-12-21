import { personalWrite } from "../../lib/idempotent-write";
import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  type DialogHandle,
  Alert,
  Button,
  DateInput,
  EmptyState,
  Field,
  LoadingState,
  Select,
} from "@amuniva/ui";
import { useEffect, useEffectEvent, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import type { Category } from "../../lib/queries/categories";
import { ObligationQueryError } from "./query-error";
import {
  usePaymentObligation,
  usePaidOccurrenceTransactionIds,
} from "../../lib/queries/obligations";
import type {
  Obligation,
  ObligationOccurrence,
} from "../../lib/queries/obligations";
import { useTransactions } from "../../lib/queries/transactions";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import { isLoanAccountType } from "../loans/form";
import { isReceivableAccountType } from "../receivables/form";
import { LoanPaymentDialog } from "../loans/LoanPaymentDialog";
import {
  moneyStringToMinor,
  parseAmountToMinor,
} from "../movement-form/amount";
import { todayInTimeZone, validateEffectiveDate } from "../movement-form/date";
import {
  adjustOccurrence,
  invalidateObligationFinance,
  linkOccurrence,
  obligationError,
  payOccurrence,
  payOccurrenceCard,
  unlinkOccurrence,
} from "./commands";
import { CardInstallmentsDueNote } from "./card-installments-due";
import { addDays, formatCivilDate } from "./dates";
import { FieldFrame } from "./field-frame";

type Account = ApiSchemas["Account"];
type Movement = ApiSchemas["Movement"];
type PayField =
  "accountId" | "categoryId" | "amount" | "effectiveDate" | "description";

// Mirrors validateCreate in backend/internal/transactions/movements.go.
const FORBIDDEN_DESCRIPTION_RE =
  /[\p{Cc}\p{Cf}\p{Cn}\p{Co}\p{Cs}\p{Zl}\p{Zp}]/u;

function amountErrorMessage(
  parsed: ReturnType<typeof parseAmountToMinor>,
): Message | undefined {
  if (parsed.ok) return undefined;
  if (parsed.reason === "empty") return "paymentsAmountRequired";
  if (parsed.reason === "zero") return "paymentsAmountZero";
  if (parsed.reason === "tooLarge") return "paymentsAmountTooLarge";
  return "paymentsAmountInvalid";
}

function useMutationError() {
  const retryWait = useRetryWait();
  const [error, setError] = useState<{
    message: Message;
    retryable: boolean;
  }>();
  return { retryWait, error, setError };
}

export function CardPaymentDialog({
  spaceId,
  occurrence,
  cardName,
  currency,
  timeZone,
  accounts,
  preferredAccountId,
  title,
  successMessage = "paymentsPaidSuccess",
  onClose,
  onDone,
}: {
  spaceId: string;
  occurrence: ObligationOccurrence;
  cardName?: string;
  currency: string;
  timeZone: string;
  accounts: Account[];
  preferredAccountId?: string;
  title: string;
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
  const { retryWait, error, setError } = useMutationError();
  const activeAssets = accounts.filter(
    (account) =>
      account.status === "ACTIVE" &&
      account.class === "ASSET" &&
      !isLoanAccountType(account.type) &&
      !isReceivableAccountType(account.type),
  );
  const [values, setValues] = useState(() => ({
    accountId:
      preferredAccountId &&
      activeAssets.some((account) => account.id === preferredAccountId)
        ? preferredAccountId
        : "",
    amount: occurrence.expectedAmount,
    effectiveDate: today,
    description: "",
  }));
  const [errors, setErrors] = useState<
    Partial<
      Record<"accountId" | "amount" | "effectiveDate" | "description", Message>
    >
  >({});
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    document.getElementById(field)?.focus();
  }, [errors, busy]);

  const mutation = useMutation({
    mutationFn: (body: ApiSchemas["CardPaymentRequest"]) =>
      personalWrite(
        queryClient,
        spaceId,
        `occurrence:${occurrence.id}:card-payment`,
        body,
        (key) => payOccurrenceCard(spaceId, occurrence.id, body, key),
      ),
    retry: false,
  });

  function update(
    field: "accountId" | "amount" | "effectiveDate" | "description",
    value: string,
  ) {
    if (inFlight.current || values[field] === value) return;
    setValues((previous) => ({ ...previous, [field]: value }));
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field];
      return next;
    });
    setError(undefined);
  }

  function validate():
    { ok: true; body: ApiSchemas["CardPaymentRequest"] } | { ok: false } {
    const next: Partial<
      Record<"accountId" | "amount" | "effectiveDate" | "description", Message>
    > = {};
    if (!values.accountId) {
      next.accountId = "paymentsSelectAccountError";
    } else if (
      !activeAssets.some((account) => account.id === values.accountId)
    ) {
      next.accountId = "paymentsInvalidAccount";
    }
    const parsed = parseAmountToMinor(values.amount.trim());
    const amountError = amountErrorMessage(parsed);
    if (amountError) next.amount = amountError;
    const dateError = validateEffectiveDate(values.effectiveDate, today);
    if (dateError) {
      next.effectiveDate =
        dateError === "empty"
          ? "paymentsDateRequired"
          : dateError === "future"
            ? "paymentsDateFuture"
            : dateError === "tooOld"
              ? "paymentsDateTooOld"
              : "paymentsDateInvalid";
    }
    const rawDescription = values.description.trim();
    const description = rawDescription.normalize("NFC");
    if (
      description &&
      ([...description].length > 500 ||
        FORBIDDEN_DESCRIPTION_RE.test(rawDescription))
    ) {
      next.description = "paymentsDescriptionInvalid";
    }
    if (Object.keys(next).length > 0 || !parsed.ok) {
      setErrors(next);
      const first = (
        ["accountId", "amount", "effectiveDate", "description"] as const
      ).find((field) => next[field]);
      if (first) pendingFocus.current = `${baseId}-${first}`;
      return { ok: false };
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
      setError(undefined);
      return;
    }
    inFlight.current = true;
    setBusy(true);
    setErrors({});
    setError(undefined);
    try {
      await mutation.mutateAsync(result.body);
      await invalidateObligationFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone(successMessage));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          const mapped: typeof errors = {};
          const fields = failure.details.fields;
          let cardUnavailable = false;
          if (Array.isArray(fields)) {
            for (const field of fields) {
              if (field === "accountId")
                mapped.accountId = "paymentsInvalidAccount";
              if (field === "amount") mapped.amount = "paymentsAmountInvalid";
              if (field === "effectiveDate")
                mapped.effectiveDate = "paymentsDateInvalid";
              if (field === "description")
                mapped.description = "paymentsDescriptionInvalid";
              if (field === "cardAccountId" || field === "counterAccountId")
                cardUnavailable = true;
            }
          }
          setErrors(mapped);
          setError(
            cardUnavailable
              ? { message: "paymentsCardUnavailable", retryable: false }
              : { message: "invalidInput", retryable: false },
          );
          const first = (
            ["accountId", "amount", "effectiveDate", "description"] as const
          ).find((field) => mapped[field]);
          if (first) pendingFocus.current = `${baseId}-${first}`;
        } else if (
          failure.status === 422 ||
          failure.code === "INSUFFICIENT_CASH"
        ) {
          setErrors({ accountId: "paymentsInsufficientCash" });
          setError(undefined);
          pendingFocus.current = `${baseId}-accountId`;
        } else if (failure.status === 409) {
          const message: Message =
            failure.code === "IDEMPOTENCY_KEY_REUSED"
              ? "paymentsKeyConflict"
              : failure.code === "ALREADY_REVERSED"
                ? "paymentsAlreadyReversed"
                : "paymentsStateConflict";
          setErrors({});
          setError({ message, retryable: false });
          if (failure.code === "OBLIGATION_STATE_CONFLICT")
            void invalidateObligationFinance(queryClient, spaceId);
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setError({ message: "rateLimited", retryable: true });
        } else if (failure.status === 401) {
          setError(undefined);
        } else if (failure.status >= 500) {
          setError({ message: "paymentsActionError", retryable: true });
        } else {
          setError({ message: obligationError(failure), retryable: false });
        }
      } else {
        setError({ message: "obligationsNetworkError", retryable: true });
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      privateMovement
      title={title}
      focusKey={title}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        className="finance-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <p className="payments-dialog-target">
          <span>{t.paymentsCardDestination}: </span>
          <strong>{cardName ?? t.paymentsUnknownAccount}</strong>
        </p>
        <Alert>{error && !retryWait.wait ? t[error.message] : undefined}</Alert>
        <RetryWait wait={retryWait.wait} />
        {error?.retryable && (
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
          <legend className="visually-hidden">{title}</legend>
          <FieldFrame
            id={`${baseId}-accountId`}
            label={t.paymentsAccount}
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
                <option value="">{t.paymentsSelectAccount}</option>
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
            label={`${t.paymentsPayAmount} (${currency})`}
            inputMode="decimal"
            autoComplete="off"
            value={values.amount}
            error={errors.amount ? t[errors.amount] : undefined}
            hint={t.paymentsAmountHint}
            onChange={(event) => update("amount", event.target.value)}
          />
          <FieldFrame
            id={`${baseId}-effectiveDate`}
            label={t.paymentsEffectiveDate}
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
            label={t.paymentsDescription}
            autoComplete="off"
            value={values.description}
            error={errors.description ? t[errors.description] : undefined}
            onChange={(event) => update("description", event.target.value)}
          />
        </fieldset>
        <p className="payments-dialog-hint">
          {t.paymentsExpected}:{" "}
          {renderMoney(
            moneyStringToMinor(occurrence.expectedAmount, occurrence.currency),
            locale,
            occurrence.currency,
          )}
        </p>
        <CardInstallmentsDueNote occurrence={occurrence} />
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t.paymentsPay}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}

type PaymentDialogProps = {
  spaceId: string;
  occurrence: ObligationOccurrence;
  accounts: Account[];
  categories: Category[];
  timeZone: string;
  onClose: () => void;
  onDone: (message: Message) => void;
};

export function PayOccurrenceDialog(props: PaymentDialogProps) {
  const { t } = useI18n();
  const { spaceId, occurrence, onClose } = props;
  const detail = usePaymentObligation(spaceId, occurrence.obligationId);
  if (!detail.isFetchedAfterMount || !detail.isSuccess) {
    return (
      <FinanceDialog
        title={t.paymentsPay}
        focusKey={occurrence.id}
        onClose={onClose}
      >
        {detail.isError ? (
          <ObligationQueryError
            error={detail.error}
            message="paymentsTypeError"
            onRetry={() => void detail.refetch()}
          />
        ) : (
          <LoadingState label={t.paymentsCheckingType} />
        )}
      </FinanceDialog>
    );
  }
  return (
    <ResolvedPaymentDialog
      key={occurrence.id}
      {...props}
      obligation={detail.data}
    />
  );
}

function ResolvedPaymentDialog({
  spaceId,
  occurrence,
  obligation,
  accounts,
  categories,
  timeZone,
  onClose,
  onDone,
}: PaymentDialogProps & { obligation: Obligation }) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const queryClient = useQueryClient();
  const baseId = useId();
  const today = todayInTimeZone(timeZone);
  const { retryWait, error, setError } = useMutationError();
  const [errors, setErrors] = useState<Partial<Record<PayField, Message>>>({});
  const ordinaryAccounts = accounts.filter(
    (account) =>
      !isLoanAccountType(account.type) &&
      !isReceivableAccountType(account.type),
  );
  const [values, setValues] = useState(() => {
    const suggested = obligation.suggestedAccountId;
    const category = obligation.categoryId;
    return {
      accountId:
        suggested &&
        ordinaryAccounts.some((account) => account.id === suggested)
          ? suggested
          : "",
      categoryId:
        category && categories.some((item) => item.id === category)
          ? category
          : "",
      amount: occurrence.expectedAmount,
      effectiveDate: today,
      description: "",
    };
  });
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    document.getElementById(field)?.focus();
  }, [errors, busy]);

  const mutation = useMutation({
    mutationFn: (body: ApiSchemas["PayOccurrenceRequest"]) =>
      personalWrite(
        queryClient,
        spaceId,
        `occurrence:${occurrence.id}:pay`,
        body,
        (key) => payOccurrence(spaceId, occurrence.id, body, key),
      ),
    retry: false,
  });

  function update(field: PayField, value: string) {
    if (inFlight.current || values[field] === value) return;
    setValues((previous) => ({ ...previous, [field]: value }));
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field];
      return next;
    });
    setError(undefined);
  }

  function validate():
    { ok: true; body: ApiSchemas["PayOccurrenceRequest"] } | { ok: false } {
    const next: Partial<Record<PayField, Message>> = {};
    if (!values.accountId) {
      next.accountId = "paymentsSelectAccountError";
    } else if (
      !ordinaryAccounts.some((account) => account.id === values.accountId)
    ) {
      next.accountId = "paymentsInvalidAccount";
    }
    if (
      values.categoryId &&
      !categories.some((category) => category.id === values.categoryId)
    ) {
      next.categoryId = "paymentsInvalidCategory";
    }
    const parsed = parseAmountToMinor(values.amount.trim());
    const amountError = amountErrorMessage(parsed);
    if (amountError) next.amount = amountError;
    const dateError = validateEffectiveDate(values.effectiveDate, today);
    if (dateError) {
      next.effectiveDate =
        dateError === "empty"
          ? "paymentsDateRequired"
          : dateError === "future"
            ? "paymentsDateFuture"
            : dateError === "tooOld"
              ? "paymentsDateTooOld"
              : "paymentsDateInvalid";
    }
    const rawDescription = values.description.trim();
    const description = rawDescription.normalize("NFC");
    if (
      description &&
      ([...description].length > 500 ||
        FORBIDDEN_DESCRIPTION_RE.test(rawDescription))
    ) {
      next.description = "paymentsDescriptionInvalid";
    }
    if (Object.keys(next).length > 0 || !parsed.ok) {
      setErrors(next);
      const first = (
        [
          "accountId",
          "categoryId",
          "amount",
          "effectiveDate",
          "description",
        ] as const
      ).find((field) => next[field]);
      if (first) pendingFocus.current = `${baseId}-${first}`;
      return { ok: false };
    }
    return {
      ok: true,
      body: {
        accountId: values.accountId,
        categoryId: values.categoryId || null,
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
      setError(undefined);
      return;
    }
    inFlight.current = true;
    setBusy(true);
    setErrors({});
    setError(undefined);
    try {
      await mutation.mutateAsync(result.body);
      await invalidateObligationFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("paymentsPaidSuccess"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          const mapped: typeof errors = {};
          const fields = failure.details.fields;
          if (Array.isArray(fields)) {
            for (const field of fields) {
              if (field === "accountId")
                mapped.accountId = "paymentsInvalidAccount";
              if (field === "categoryId")
                mapped.categoryId = "paymentsInvalidCategory";
              if (field === "amount") mapped.amount = "paymentsAmountInvalid";
              if (field === "effectiveDate")
                mapped.effectiveDate = "paymentsDateInvalid";
              if (field === "description")
                mapped.description = "paymentsDescriptionInvalid";
            }
          }
          setErrors(mapped);
          setError({ message: "invalidInput", retryable: false });
          const first = (
            [
              "accountId",
              "categoryId",
              "amount",
              "effectiveDate",
              "description",
            ] as const
          ).find((field) => mapped[field]);
          if (first) pendingFocus.current = `${baseId}-${first}`;
        } else if (failure.code === "OBLIGATION_PAYMENT_TYPE_MISMATCH") {
          setError({ message: "paymentsTypeChanged", retryable: false });
          void invalidateObligationFinance(queryClient, spaceId);
        } else if (
          failure.status === 422 ||
          failure.code === "INSUFFICIENT_CASH"
        ) {
          setErrors({ accountId: "paymentsInsufficientCash" });
          setError(undefined);
          pendingFocus.current = `${baseId}-accountId`;
        } else if (failure.status === 409) {
          const message: Message =
            failure.code === "IDEMPOTENCY_KEY_REUSED"
              ? "paymentsKeyConflict"
              : failure.code === "ALREADY_REVERSED"
                ? "paymentsAlreadyReversed"
                : "paymentsStateConflict";
          setErrors({});
          setError({ message, retryable: false });
          if (failure.code === "OBLIGATION_STATE_CONFLICT")
            void invalidateObligationFinance(queryClient, spaceId);
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setError({ message: "rateLimited", retryable: true });
        } else if (failure.status === 401) {
          setError(undefined);
        } else if (failure.status >= 500) {
          setError({ message: "paymentsActionError", retryable: true });
        } else {
          setError({ message: obligationError(failure), retryable: false });
        }
      } else {
        setError({ message: "obligationsNetworkError", retryable: true });
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  const title = t.paymentsPayTitle.replace("{name}", obligation.name);

  if (obligation.cardAccountId) {
    const cardName = ordinaryAccounts.find(
      (account) => account.id === obligation.cardAccountId,
    )?.name;
    return (
      <CardPaymentDialog
        spaceId={spaceId}
        occurrence={occurrence}
        cardName={cardName}
        currency={occurrence.currency}
        timeZone={timeZone}
        accounts={accounts}
        preferredAccountId={obligation.suggestedAccountId ?? undefined}
        title={title}
        successMessage="paymentsPaidSuccess"
        onClose={onClose}
        onDone={onDone}
      />
    );
  }

  if (obligation.loanAccountId) {
    return (
      <LoanPaymentDialog
        spaceId={spaceId}
        loanAccountId={obligation.loanAccountId}
        occurrenceId={occurrence.id}
        currency={occurrence.currency}
        timeZone={timeZone}
        accounts={ordinaryAccounts}
        categories={categories}
        preferredAccountId={obligation.suggestedAccountId ?? undefined}
        title={title}
        successMessage="paymentsPaidSuccess"
        onClose={onClose}
        onDone={onDone}
      />
    );
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      privateMovement
      title={title}
      focusKey={title}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        className="finance-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <Alert>{error && !retryWait.wait ? t[error.message] : undefined}</Alert>
        <RetryWait wait={retryWait.wait} />
        {error?.retryable && (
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
          <legend className="visually-hidden">{title}</legend>
          <FieldFrame
            id={`${baseId}-accountId`}
            label={t.paymentsAccount}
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
                <option value="">{t.paymentsSelectAccount}</option>
                {ordinaryAccounts.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}
                  </option>
                ))}
              </Select>
            )}
          </FieldFrame>
          <FieldFrame
            id={`${baseId}-categoryId`}
            label={t.paymentsCategory}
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
                <option value="">{t.paymentsNoCategory}</option>
                {categories.map((category) => (
                  <option key={category.id} value={category.id}>
                    {category.name}
                  </option>
                ))}
              </Select>
            )}
          </FieldFrame>
          <Field
            id={`${baseId}-amount`}
            label={`${t.paymentsPayAmount} (${occurrence.currency})`}
            inputMode="decimal"
            autoComplete="off"
            value={values.amount}
            error={errors.amount ? t[errors.amount] : undefined}
            hint={t.paymentsAmountHint}
            onChange={(event) => update("amount", event.target.value)}
          />
          <FieldFrame
            id={`${baseId}-effectiveDate`}
            label={t.paymentsEffectiveDate}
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
            label={t.paymentsDescription}
            autoComplete="off"
            value={values.description}
            error={errors.description ? t[errors.description] : undefined}
            onChange={(event) => update("description", event.target.value)}
          />
        </fieldset>
        <p className="payments-dialog-hint">
          {t.paymentsExpected}:{" "}
          {renderMoney(
            moneyStringToMinor(occurrence.expectedAmount, occurrence.currency),
            locale,
            occurrence.currency,
          )}
        </p>
        <CardInstallmentsDueNote occurrence={occurrence} />
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t.paymentsPay}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}

type LinkDialogProps = {
  spaceId: string;
  occurrence: ObligationOccurrence;
  obligationName: string;
  accounts: Account[];
  categories: Category[];
  knownLinkedIds: string[];
  today: string;
  onClose: () => void;
  onDone: (message: Message) => void;
};

export function LinkOccurrenceDialog(props: LinkDialogProps) {
  const { t } = useI18n();
  const { spaceId, occurrence, onClose } = props;
  const detail = usePaymentObligation(spaceId, occurrence.obligationId);
  if (!detail.isFetchedAfterMount || !detail.isSuccess) {
    return (
      <FinanceDialog
        title={t.paymentsLinkTitle}
        focusKey={occurrence.id}
        onClose={onClose}
      >
        {detail.isError ? (
          <ObligationQueryError
            error={detail.error}
            message="paymentsTypeError"
            onRetry={() => void detail.refetch()}
          />
        ) : (
          <LoadingState label={t.paymentsCheckingType} />
        )}
      </FinanceDialog>
    );
  }
  return (
    <ResolvedLinkDialog
      key={occurrence.id}
      {...props}
      obligation={detail.data}
      onMismatch={() => void detail.refetch()}
    />
  );
}

function ResolvedLinkDialog({
  spaceId,
  occurrence,
  obligationName,
  accounts,
  categories,
  knownLinkedIds,
  today,
  onClose,
  onDone,
  obligation,
  onMismatch,
}: LinkDialogProps & { obligation: Obligation; onMismatch: () => void }) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const { hidden, moneyText, renderMoney } = useMoneyFormat();
  const queryClient = useQueryClient();
  const baseId = useId();
  const { retryWait, error, setError } = useMutationError();
  const queryWait = useRetryWait();
  const blockQueryWait = useEffectEvent(queryWait.block);
  const [search, setSearch] = useState("");
  const [selectedId, setSelectedId] = useState<string>();
  const [selectionError, setSelectionError] = useState(false);
  const [busy, setBusy] = useState(false);
  const pickerRef = useRef<HTMLDivElement>(null);

  const windowFrom = addDays(today, -275);
  const windowTo = addDays(today, 90);
  const type = obligation.cardAccountId
    ? "CARD_PAYMENT"
    : obligation.loanAccountId
      ? "LOAN_PAYMENT"
      : "EXPENSE";
  const destination = obligation.cardAccountId ?? obligation.loanAccountId;
  const transactions = useTransactions(spaceId, {
    type,
    ...(destination ? { accountId: destination } : {}),
    limit: 30,
  });
  const paid = usePaidOccurrenceTransactionIds(
    spaceId,
    windowFrom,
    windowTo,
    true,
  );

  useEffect(() => {
    if (transactions.isError) blockQueryWait(transactions.error);
  }, [transactions.error, transactions.isError]);

  const linked = new Set<string>([...knownLinkedIds, ...(paid.data ?? [])]);
  const accountNames = new Map(
    accounts.map((account) => [account.id, account.name]),
  );
  const categoryNames = new Map(
    categories.map((category) => [category.id, category.name]),
  );
  const allMovements = new Map<string, Movement>();
  for (const page of transactions.data?.pages ?? []) {
    for (const movement of page.transactions) {
      if (!allMovements.has(movement.id))
        allMovements.set(movement.id, movement);
    }
  }
  const normalizedSearch = search.trim().toLowerCase();
  const candidates = [...allMovements.values()]
    .filter(
      (movement) =>
        !movement.sharedExpense &&
        !movement.reversedBy &&
        !movement.obligationPayment &&
        movement.type === type &&
        (!destination || movement.counterAccountId === destination) &&
        !linked.has(movement.id),
    )
    .filter((movement) => {
      if (!normalizedSearch) return true;
      const amount = hidden
        ? ""
        : moneyText(
            moneyStringToMinor(movement.amount, movement.currency),
            locale,
            movement.currency,
          );
      const haystack = [
        movement.description ?? "",
        movement.effectiveDate,
        formatCivilDate(movement.effectiveDate, locale),
        amount,
        accountNames.get(movement.accountId ?? "") ?? "",
        (() => {
          const detailCategoryId =
            movement.categoryId ?? movement.loanPayment?.categoryId;
          return detailCategoryId
            ? (categoryNames.get(detailCategoryId) ?? "")
            : "";
        })(),
        t[movement.type],
      ]
        .join(" ")
        .toLowerCase();
      return haystack.includes(normalizedSearch);
    })
    .sort((a, b) =>
      a.effectiveDate === b.effectiveDate
        ? b.createdAt.localeCompare(a.createdAt)
        : b.effectiveDate.localeCompare(a.effectiveDate),
    );

  const selected = transactions.isSuccess
    ? candidates.find((item) => item.id === selectedId)
    : undefined;
  if (selectedId && !selected) setSelectedId(undefined);

  const mutation = useMutation({
    mutationFn: (transactionId: string) =>
      personalWrite(
        queryClient,
        spaceId,
        `occurrence:${occurrence.id}:link`,
        { transactionId },
        (key) => linkOccurrence(spaceId, occurrence.id, transactionId, key),
      ),
    retry: false,
  });

  function selectMovement(id: string) {
    if (busy) return;
    setSelectedId(id);
    setSelectionError(false);
    setError(undefined);
  }

  async function submit(event?: FormEvent) {
    event?.preventDefault();
    if (busy || retryWait.blocked) return;
    retryWait.clear();
    if (!selected) {
      setSelectionError(true);
      pickerRef.current?.focus();
      return;
    }
    setBusy(true);
    setError(undefined);
    setSelectionError(false);
    try {
      await mutation.mutateAsync(selected.id);
      await invalidateObligationFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("paymentsLinkedSuccess"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.code === "OBLIGATION_PAYMENT_TYPE_MISMATCH") {
          setSelectedId(undefined);
          setError({ message: "paymentsLinkMismatch", retryable: false });
          onMismatch();
          void invalidateObligationFinance(queryClient, spaceId);
        } else if (failure.status === 409) {
          const message: Message =
            failure.code === "IDEMPOTENCY_KEY_REUSED"
              ? "paymentsKeyConflict"
              : failure.code === "ALREADY_REVERSED"
                ? "paymentsAlreadyReversed"
                : "paymentsStateConflict";
          setError({ message, retryable: false });
          if (failure.code === "OBLIGATION_STATE_CONFLICT")
            void invalidateObligationFinance(queryClient, spaceId);
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setError({ message: "rateLimited", retryable: true });
        } else if (failure.status === 401) {
          setError(undefined);
        } else if (failure.status >= 500) {
          setError({ message: "paymentsActionError", retryable: true });
        } else {
          setError({ message: obligationError(failure), retryable: false });
        }
      } else {
        setError({ message: "obligationsNetworkError", retryable: true });
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      title={`${t.paymentsLinkTitle} · ${obligationName}`}
      focusKey={t.paymentsLinkTitle}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        className="finance-form payments-link-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <Field
          id={`${baseId}-search`}
          label={t.paymentsLinkSearch}
          hint={t.paymentsLinkSearchHint}
          type="search"
          autoComplete="off"
          value={search}
          disabled={busy}
          onChange={(event) => {
            setSearch(event.target.value);
            setSelectionError(false);
          }}
        />
        <Alert>{error && !retryWait.wait ? t[error.message] : undefined}</Alert>
        <RetryWait wait={retryWait.wait} />
        <RetryWait wait={queryWait.wait} />
        {error?.retryable && (
          <Button
            variant="secondary"
            busy={busy}
            disabled={retryWait.blocked}
            onClick={() => void submit()}
          >
            {t.retry}
          </Button>
        )}
        {transactions.isError ? (
          <div className="payments-query-error">
            <Alert>{t.paymentsLinkError}</Alert>
            <Button
              variant="secondary"
              disabled={queryWait.blocked}
              onClick={() => {
                queryWait.clear();
                void transactions.refetch();
              }}
            >
              {t.retry}
            </Button>
          </div>
        ) : transactions.isPending ? (
          <LoadingState label={t.paymentsLinkLoading} />
        ) : candidates.length === 0 ? (
          <EmptyState icon="link" title={t.paymentsLinkEmpty} />
        ) : (
          <div
            ref={pickerRef}
            tabIndex={-1}
            className="payments-link-picker"
            aria-describedby={
              selectionError ? `${baseId}-selection-error` : undefined
            }
          >
            <ul className="ui-list payments-link-list">
              {candidates.map((movement) => {
                const amount = renderMoney(
                  moneyStringToMinor(movement.amount, movement.currency),
                  locale,
                  movement.currency,
                );
                const accountName =
                  accountNames.get(movement.accountId ?? "") ??
                  t.paymentsUnknownAccount;
                const detailCategoryId =
                  movement.categoryId ?? movement.loanPayment?.categoryId;
                const categoryName = detailCategoryId
                  ? (categoryNames.get(detailCategoryId) ??
                    t.paymentsUnknownCategory)
                  : undefined;
                return (
                  <li key={movement.id}>
                    <button
                      type="button"
                      className="ui-row payments-link-row"
                      aria-pressed={selectedId === movement.id}
                      data-selected={selectedId === movement.id}
                      disabled={busy}
                      onClick={() => selectMovement(movement.id)}
                    >
                      <span>
                        <strong>
                          {movement.description || t[movement.type]}
                        </strong>
                        <small>
                          {[
                            formatCivilDate(movement.effectiveDate, locale),
                            accountName,
                            categoryName,
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                      </span>
                      <strong className="finance-money">{amount}</strong>
                    </button>
                  </li>
                );
              })}
            </ul>
          </div>
        )}
        {transactions.isSuccess && transactions.hasNextPage && (
          <Button
            variant="secondary"
            busy={transactions.isFetchingNextPage}
            disabled={busy}
            onClick={() => void transactions.fetchNextPage()}
          >
            {t.loadMore}
          </Button>
        )}
        <div aria-live="polite">
          {selectionError && (
            <span
              id={`${baseId}-selection-error`}
              className="ui-field__error"
              role="alert"
            >
              {t.paymentsLinkSelectFirst}
            </span>
          )}
        </div>
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={busy}
            disabled={retryWait.blocked || transactions.isPending}
          >
            {t.paymentsLink}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}

export function AdjustOccurrenceDialog({
  spaceId,
  occurrence,
  onClose,
  onDone,
}: {
  spaceId: string;
  occurrence: ObligationOccurrence;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const baseId = useId();
  const { retryWait, error, setError } = useMutationError();
  const [amount, setAmount] = useState(occurrence.expectedAmount);
  const [fieldError, setFieldError] = useState<Message>();
  const [busy, setBusy] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const mutation = useMutation({
    mutationFn: (value: string) =>
      adjustOccurrence(spaceId, occurrence.id, value),
    retry: false,
  });

  async function submit(event?: FormEvent) {
    event?.preventDefault();
    if (busy || retryWait.blocked) return;
    retryWait.clear();
    const parsed = parseAmountToMinor(amount.trim());
    const validation = amountErrorMessage(parsed);
    if (validation || !parsed.ok) {
      setFieldError(validation);
      inputRef.current?.focus();
      return;
    }
    setFieldError(undefined);
    setError(undefined);
    setBusy(true);
    try {
      await mutation.mutateAsync(parsed.canonical);
      await invalidateObligationFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("paymentsAdjustedSuccess"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400) {
          setFieldError("paymentsAmountInvalid");
          inputRef.current?.focus();
          setError(undefined);
        } else if (failure.status === 409) {
          setError({ message: "paymentsStateConflict", retryable: false });
          void invalidateObligationFinance(queryClient, spaceId);
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setError({ message: "rateLimited", retryable: true });
        } else if (failure.status === 401) {
          setError(undefined);
        } else if (failure.status >= 500) {
          setError({ message: "paymentsActionError", retryable: true });
        } else {
          setError({ message: obligationError(failure), retryable: false });
        }
      } else {
        setError({ message: "obligationsNetworkError", retryable: true });
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      title={t.paymentsAdjustTitle}
      focusKey={t.paymentsAdjustTitle}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        className="finance-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <p>{t.paymentsAdjustHint}</p>
        <Alert>{error && !retryWait.wait ? t[error.message] : undefined}</Alert>
        <RetryWait wait={retryWait.wait} />
        {error?.retryable && (
          <Button
            variant="secondary"
            busy={busy}
            disabled={retryWait.blocked}
            onClick={() => void submit()}
          >
            {t.retry}
          </Button>
        )}
        <FieldFrame
          id={`${baseId}-amount`}
          label={`${t.paymentsPayAmount} (${occurrence.currency})`}
          hint={t.paymentsAmountHint}
          error={fieldError ? t[fieldError] : undefined}
        >
          {({ describedBy, invalid }) => (
            <input
              id={`${baseId}-amount`}
              ref={inputRef}
              type="text"
              inputMode="decimal"
              autoComplete="off"
              value={amount}
              disabled={busy}
              aria-invalid={invalid || undefined}
              aria-describedby={describedBy}
              onChange={(event) => {
                setAmount(event.target.value);
                if (fieldError) setFieldError(undefined);
                setError(undefined);
              }}
            />
          )}
        </FieldFrame>
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t.save}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}

export function UnlinkOccurrenceDialog({
  spaceId,
  occurrence,
  obligationName,
  onClose,
  onDone,
}: {
  spaceId: string;
  occurrence: ObligationOccurrence;
  obligationName: string;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const queryClient = useQueryClient();
  const { retryWait, error, setError } = useMutationError();
  const [busy, setBusy] = useState(false);

  const mutation = useMutation({
    mutationFn: () => unlinkOccurrence(spaceId, occurrence.id),
    retry: false,
  });

  async function confirm() {
    if (busy || retryWait.blocked) return;
    retryWait.clear();
    setError(undefined);
    setBusy(true);
    try {
      await mutation.mutateAsync();
      await invalidateObligationFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("paymentsUnlinkedSuccess"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 409) {
          setError({ message: "paymentsStateConflict", retryable: false });
          void invalidateObligationFinance(queryClient, spaceId);
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setError({ message: "rateLimited", retryable: true });
        } else if (failure.status === 401) {
          setError(undefined);
        } else if (failure.status >= 500) {
          setError({ message: "paymentsActionError", retryable: true });
        } else {
          setError({ message: obligationError(failure), retryable: false });
        }
      } else {
        setError({ message: "obligationsNetworkError", retryable: true });
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      title={t.paymentsUnlinkTitle}
      focusKey={t.paymentsUnlinkTitle}
      onClose={onClose}
      closeDisabled={busy}
    >
      <p>{t.paymentsUnlinkHint}</p>
      <p className="payments-dialog-target">
        <strong>{obligationName}</strong> ·{" "}
        {formatCivilDate(occurrence.dueDate, locale)}
      </p>
      <Alert>{error && !retryWait.wait ? t[error.message] : undefined}</Alert>
      <RetryWait wait={retryWait.wait} />
      <FinanceDialogActions>
        <Button
          variant="danger"
          busy={busy}
          disabled={retryWait.blocked}
          onClick={() => void confirm()}
        >
          {t.paymentsUnlinkConfirm}
        </Button>
      </FinanceDialogActions>
    </FinanceDialog>
  );
}
