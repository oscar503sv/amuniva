import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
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
import type { Category } from "../../lib/queries/categories";
import type {
  Obligation,
  ObligationRecurrence,
} from "../../lib/queries/obligations";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import { parseAmountToMinor } from "../movement-form/amount";
import { todayInTimeZone } from "../movement-form/date";
import {
  createObligation,
  invalidateObligationFinance,
  updateObligation,
} from "./commands";
import type {
  CreateObligationRequest,
  UpdateObligationRequest,
} from "./commands";
import {
  DATE_ONLY_RE,
  MIN_OBLIGATION_DATE,
  formatCivilDate,
  formatMonthName,
  formatWeekdayName,
  isCivilDate,
  monthDays,
  nextOccurrenceDates,
  parseCivilDate,
  validRecurrence,
} from "./dates";
import { FieldFrame } from "./field-frame";
import { isLoanAccountType } from "../loans/form";
import { isReceivableAccountType } from "../receivables/form";

type Account = ApiSchemas["Account"];
type Frequency = ObligationRecurrence["frequency"];

type SubmitInput =
  | { kind: "create"; body: CreateObligationRequest; key: string }
  | { kind: "update"; obligationId: string; body: UpdateObligationRequest };

type FormValues = {
  name: string;
  expectedAmount: string;
  frequency: Frequency;
  interval: string;
  dayOfMonth: string;
  dayOfWeek: string;
  monthOfYear: string;
  startDate: string;
  endDate: string;
  categoryId: string;
  suggestedAccountId: string;
  loanAccountId: string;
  cardAccountId: string;
  reminderEnabled: boolean;
  reminderDays: string;
};

type FieldName =
  | "name"
  | "expectedAmount"
  | "interval"
  | "dayOfMonth"
  | "dayOfWeek"
  | "monthOfYear"
  | "startDate"
  | "endDate"
  | "categoryId"
  | "suggestedAccountId"
  | "loanAccountId"
  | "cardAccountId"
  | "reminderDays";

type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "name",
  "expectedAmount",
  "interval",
  "monthOfYear",
  "dayOfMonth",
  "dayOfWeek",
  "startDate",
  "endDate",
  "categoryId",
  "suggestedAccountId",
  "loanAccountId",
  "cardAccountId",
  "reminderDays",
];

const FREQUENCIES: readonly Frequency[] = ["MONTHLY", "WEEKLY", "YEARLY"];

function parseInteger(value: string): number | undefined {
  if (!/^\d+$/.test(value)) return undefined;
  const number = Number(value);
  return Number.isSafeInteger(number) ? number : undefined;
}

function dateError(value: string, required: boolean): Message | undefined {
  if (!value) return required ? "obligationsDateRequired" : undefined;
  if (!parseCivilDate(value)) {
    return value < MIN_OBLIGATION_DATE && DATE_ONLY_RE.test(value)
      ? "obligationsDateTooOld"
      : "obligationsDateInvalid";
  }
  return undefined;
}

function normalizeRecurrence(rec: ObligationRecurrence) {
  return {
    frequency: rec.frequency,
    interval: rec.interval,
    dayOfMonth: rec.dayOfMonth ?? null,
    dayOfWeek: rec.dayOfWeek ?? null,
    monthOfYear: rec.monthOfYear ?? null,
  };
}

function buildRecurrence(values: FormValues): ObligationRecurrence | null {
  const interval = parseInteger(values.interval);
  if (interval === undefined || interval < 1 || interval > 12) return null;
  if (values.frequency === "WEEKLY") {
    const dayOfWeek = parseInteger(values.dayOfWeek);
    if (dayOfWeek === undefined || dayOfWeek < 1 || dayOfWeek > 7) return null;
    return { frequency: "WEEKLY", interval, dayOfWeek };
  }
  const dayOfMonth = parseInteger(values.dayOfMonth);
  if (values.frequency === "MONTHLY") {
    if (dayOfMonth === undefined || dayOfMonth < 1 || dayOfMonth > 31)
      return null;
    return { frequency: "MONTHLY", interval, dayOfMonth };
  }
  const monthOfYear = parseInteger(values.monthOfYear);
  if (
    monthOfYear === undefined ||
    monthOfYear < 1 ||
    monthOfYear > 12 ||
    dayOfMonth === undefined ||
    dayOfMonth < 1 ||
    dayOfMonth > monthDays(2000, monthOfYear)
  )
    return null;
  return { frequency: "YEARLY", interval, monthOfYear, dayOfMonth };
}

function buildUpdatePayload(
  obligation: Obligation,
  full: CreateObligationRequest,
): UpdateObligationRequest {
  const diff: UpdateObligationRequest = {};
  if (full.name !== obligation.name) diff.name = full.name;
  if (full.expectedAmount !== obligation.expectedAmount)
    diff.expectedAmount = full.expectedAmount;
  if ((full.categoryId ?? null) !== obligation.categoryId)
    diff.categoryId = full.categoryId ?? null;
  if ((full.suggestedAccountId ?? null) !== obligation.suggestedAccountId)
    diff.suggestedAccountId = full.suggestedAccountId ?? null;
  if ((full.loanAccountId ?? null) !== obligation.loanAccountId)
    diff.loanAccountId = full.loanAccountId ?? null;
  if ((full.cardAccountId ?? null) !== obligation.cardAccountId)
    diff.cardAccountId = full.cardAccountId ?? null;
  if (
    JSON.stringify(normalizeRecurrence(full.recurrence)) !==
    JSON.stringify(normalizeRecurrence(obligation.recurrence))
  )
    diff.recurrence = full.recurrence;
  if (full.startDate !== obligation.startDate) diff.startDate = full.startDate;
  if ((full.endDate ?? null) !== obligation.endDate)
    diff.endDate = full.endDate ?? null;
  if ((full.status ?? "ACTIVE") !== obligation.status)
    diff.status = full.status;
  if ((full.reminderEnabled ?? false) !== obligation.reminderEnabled)
    diff.reminderEnabled = full.reminderEnabled;
  if ((full.reminderDays ?? null) !== obligation.reminderDays)
    diff.reminderDays = full.reminderDays ?? null;
  return diff;
}

export function ObligationFormDialog({
  spaceId,
  obligation,
  accounts,
  categories,
  currency,
  timeZone,
  defaultCardAccountId,
  defaultDayOfMonth,
  onClose,
  onDone,
}: {
  spaceId: string;
  obligation?: Obligation;
  accounts: Account[];
  categories: Category[];
  currency: string;
  timeZone: string;
  defaultCardAccountId?: string;
  defaultDayOfMonth?: number;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const queryClient = useQueryClient();
  const baseId = useId();
  const today = todayInTimeZone(timeZone);
  const todayDate = parseCivilDate(today);
  const currentDay = todayDate?.getUTCDate() ?? 1;
  const currentMonth = (todayDate?.getUTCMonth() ?? 0) + 1;
  const retryWait = useRetryWait();
  const [values, setValues] = useState<FormValues>(() => ({
    name: obligation?.name ?? "",
    expectedAmount: obligation?.expectedAmount ?? "",
    frequency: obligation?.recurrence.frequency ?? "MONTHLY",
    interval: String(obligation?.recurrence.interval ?? 1),
    dayOfMonth: String(
      obligation?.recurrence.dayOfMonth ?? defaultDayOfMonth ?? currentDay,
    ),
    dayOfWeek: String(obligation?.recurrence.dayOfWeek ?? 1),
    monthOfYear: String(obligation?.recurrence.monthOfYear ?? currentMonth),
    startDate: obligation?.startDate ?? today,
    endDate: obligation?.endDate ?? "",
    categoryId: obligation?.categoryId ?? "",
    suggestedAccountId: obligation?.suggestedAccountId ?? "",
    loanAccountId: obligation?.loanAccountId ?? "",
    cardAccountId: obligation?.cardAccountId ?? defaultCardAccountId ?? "",
    reminderEnabled: obligation?.reminderEnabled ?? false,
    reminderDays:
      obligation?.reminderDays != null ? String(obligation.reminderDays) : "0",
  }));
  const [errors, setErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<Message>();
  const [retryable, setRetryable] = useState(false);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const idempotencyKey = useRef<string | null>(null);
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    document.getElementById(field)?.focus();
  }, [errors, busy]);

  const categoryOptions = categories.filter(
    (category) =>
      (category.kind === "EXPENSE" && category.active) ||
      category.id === obligation?.categoryId ||
      category.id === values.categoryId,
  );
  const accountOptions = accounts.filter(
    (account) =>
      ((account.status === "ACTIVE" && account.currency === currency) ||
        account.id === obligation?.suggestedAccountId ||
        account.id === values.suggestedAccountId) &&
      (!isLoanAccountType(account.type) ||
        account.id === obligation?.suggestedAccountId) &&
      (!isReceivableAccountType(account.type) ||
        account.id === obligation?.suggestedAccountId ||
        account.id === values.suggestedAccountId),
  );
  const loanOptions = accounts.filter(
    (account) =>
      isLoanAccountType(account.type) &&
      ((account.status === "ACTIVE" && account.currency === currency) ||
        account.id === obligation?.loanAccountId ||
        account.id === values.loanAccountId),
  );
  const cardOptions = accounts.filter(
    (account) =>
      account.type === "CREDIT_CARD" &&
      ((account.status === "ACTIVE" && account.currency === currency) ||
        account.id === obligation?.cardAccountId ||
        account.id === values.cardAccountId),
  );

  const mutation = useMutation({
    mutationFn: async (input: SubmitInput) => {
      if (input.kind === "create") {
        await createObligation(spaceId, input.body, input.key);
      } else {
        await updateObligation(spaceId, input.obligationId, input.body);
      }
    },
    retry: false,
  });

  function releaseKey() {
    if (!obligation) idempotencyKey.current = null;
  }

  function update<K extends keyof FormValues>(field: K, value: FormValues[K]) {
    if (inFlight.current || values[field] === value) return;
    releaseKey();
    setValues((previous) => {
      const next: FormValues = { ...previous, [field]: value };
      if (field === "cardAccountId" && value) next.loanAccountId = "";
      if (field === "loanAccountId" && value) next.cardAccountId = "";
      return next;
    });
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field as FieldName];
      if (field === "frequency") {
        delete next.dayOfMonth;
        delete next.dayOfWeek;
        delete next.monthOfYear;
      }
      if (field === "monthOfYear") delete next.dayOfMonth;
      if (field === "cardAccountId") delete next.loanAccountId;
      if (field === "loanAccountId") delete next.cardAccountId;
      return next;
    });
    setFormError(undefined);
    setRetryable(false);
  }

  function validate():
    | { ok: true; body: CreateObligationRequest }
    | { ok: false; errors: FieldErrors } {
    const next: FieldErrors = {};
    const rawName = values.name.trim();
    const name = rawName.normalize("NFC");
    if (!name) next.name = "obligationsNameRequired";
    else if ([...name].length > 100) next.name = "obligationsNameTooLong";
    else if (/[\p{Cc}]/u.test(rawName)) next.name = "obligationsNameInvalid";

    const parsed = parseAmountToMinor(values.expectedAmount.trim());
    if (!parsed.ok) {
      next.expectedAmount =
        parsed.reason === "empty"
          ? "paymentsAmountRequired"
          : parsed.reason === "zero"
            ? "paymentsAmountZero"
            : parsed.reason === "tooLarge"
              ? "paymentsAmountTooLarge"
              : "paymentsAmountInvalid";
    }

    const interval = parseInteger(values.interval);
    if (interval === undefined || interval < 1 || interval > 12)
      next.interval = "obligationsIntervalError";

    if (values.frequency === "WEEKLY") {
      const dayOfWeek = parseInteger(values.dayOfWeek);
      if (dayOfWeek === undefined || dayOfWeek < 1 || dayOfWeek > 7)
        next.dayOfWeek = "obligationsDayOfWeekError";
    } else if (values.frequency === "MONTHLY") {
      const dayOfMonth = parseInteger(values.dayOfMonth);
      if (dayOfMonth === undefined || dayOfMonth < 1 || dayOfMonth > 31)
        next.dayOfMonth = "obligationsDayOfMonthError";
    } else {
      const month = parseInteger(values.monthOfYear);
      if (month === undefined || month < 1 || month > 12)
        next.monthOfYear = "obligationsMonthError";
      const dayOfMonth = parseInteger(values.dayOfMonth);
      if (dayOfMonth === undefined || dayOfMonth < 1 || dayOfMonth > 31) {
        next.dayOfMonth = "obligationsDayOfMonthError";
      } else if (month !== undefined && month >= 1 && month <= 12) {
        if (dayOfMonth > monthDays(2000, month))
          next.dayOfMonth = "obligationsDayOfMonthYearlyError";
      }
    }

    const startError = dateError(values.startDate, true);
    if (startError) next.startDate = startError;
    const endError = dateError(values.endDate, false);
    if (endError) next.endDate = endError;
    if (
      !startError &&
      !endError &&
      values.endDate &&
      values.endDate < values.startDate
    )
      next.endDate = "obligationsEndBeforeStart";

    if (
      values.categoryId &&
      !categoryOptions.some((category) => category.id === values.categoryId) &&
      values.categoryId !== obligation?.categoryId
    )
      next.categoryId = "paymentsInvalidCategory";
    if (
      values.suggestedAccountId &&
      !accountOptions.some(
        (account) => account.id === values.suggestedAccountId,
      ) &&
      values.suggestedAccountId !== obligation?.suggestedAccountId
    )
      next.suggestedAccountId = "paymentsInvalidAccount";
    if (
      values.loanAccountId &&
      !loanOptions.some((account) => account.id === values.loanAccountId) &&
      values.loanAccountId !== obligation?.loanAccountId
    )
      next.loanAccountId = "obligationsInvalidLoan";
    if (
      values.cardAccountId &&
      !cardOptions.some((account) => account.id === values.cardAccountId) &&
      values.cardAccountId !== obligation?.cardAccountId
    )
      next.cardAccountId = "obligationsInvalidCard";
    if (values.cardAccountId && values.loanAccountId)
      next.cardAccountId = "obligationsInvalidCard";

    if (values.reminderEnabled) {
      const days = parseInteger(values.reminderDays);
      if (days === undefined || days < 0 || days > 30)
        next.reminderDays = "obligationsReminderDaysError";
    }

    const recurrence = buildRecurrence(values);
    if (Object.keys(next).length > 0 || !parsed.ok || !recurrence) {
      if (
        !recurrence &&
        !next.interval &&
        !next.dayOfMonth &&
        !next.dayOfWeek &&
        !next.monthOfYear
      )
        next.dayOfMonth = "obligationsValidationError";
      return { ok: false, errors: next };
    }

    return {
      ok: true,
      body: {
        name,
        expectedAmount: parsed.canonical,
        categoryId: values.categoryId || null,
        suggestedAccountId: values.suggestedAccountId || null,
        loanAccountId: values.loanAccountId || null,
        cardAccountId: values.cardAccountId || null,
        recurrence,
        startDate: values.startDate,
        endDate: values.endDate || null,
        status: obligation?.status === "PAUSED" ? "PAUSED" : "ACTIVE",
        reminderEnabled: values.reminderEnabled,
        reminderDays: values.reminderEnabled
          ? Number(values.reminderDays)
          : null,
      },
    };
  }

  function focusFirst(current: FieldErrors) {
    const first = FIELD_ORDER.find((field) => current[field]);
    if (first) pendingFocus.current = `${baseId}-${first}`;
  }

  async function submit(event?: FormEvent) {
    event?.preventDefault();
    if (inFlight.current || retryWait.blocked) return;
    retryWait.clear();
    const result = validate();
    if (!result.ok) {
      setErrors(result.errors);
      setFormError(undefined);
      setRetryable(false);
      focusFirst(result.errors);
      return;
    }
    inFlight.current = true;
    setBusy(true);
    setErrors({});
    setFormError(undefined);
    setRetryable(false);
    const createKey = idempotencyKey.current ?? crypto.randomUUID();
    if (!obligation) idempotencyKey.current = createKey;
    try {
      if (obligation) {
        const body = buildUpdatePayload(obligation, result.body);
        if (Object.keys(body).length === 0) {
          dialogRef.current?.close(() => onDone("obligationsSaved"));
          return;
        }
        await mutation.mutateAsync({
          kind: "update",
          obligationId: obligation.id,
          body,
        });
      } else {
        await mutation.mutateAsync({
          kind: "create",
          body: result.body,
          key: createKey,
        });
        idempotencyKey.current = null;
      }
      await invalidateObligationFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("obligationsSaved"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          idempotencyKey.current = null;
          const mapped: FieldErrors = {};
          const fields = failure.details.fields;
          if (Array.isArray(fields)) {
            for (const field of fields) {
              if (field === "name") mapped.name = "obligationsNameInvalid";
              if (field === "expectedAmount")
                mapped.expectedAmount = "paymentsAmountInvalid";
              if (field === "startDate")
                mapped.startDate = "obligationsDateInvalid";
              if (field === "endDate")
                mapped.endDate = "obligationsDateInvalid";
              if (field === "categoryId")
                mapped.categoryId = "paymentsInvalidCategory";
              if (field === "suggestedAccountId")
                mapped.suggestedAccountId = "paymentsInvalidAccount";
              if (field === "loanAccountId")
                mapped.loanAccountId = "obligationsInvalidLoan";
              if (field === "cardAccountId")
                mapped.cardAccountId = "obligationsInvalidCard";
              if (field === "reminderDays")
                mapped.reminderDays = "obligationsReminderDaysError";
              if (field === "recurrence") {
                if (values.frequency === "WEEKLY")
                  mapped.dayOfWeek = "obligationsDayOfWeekError";
                else mapped.dayOfMonth = "obligationsDayOfMonthError";
              }
            }
          }
          setErrors(mapped);
          setFormError("obligationsValidationError");
          setRetryable(false);
          focusFirst(mapped);
        } else if (failure.status === 409) {
          idempotencyKey.current = null;
          const conflict = failure.code === "OBLIGATION_STATE_CONFLICT";
          const message: Message =
            failure.code === "IDEMPOTENCY_KEY_REUSED"
              ? "obligationsKeyConflict"
              : conflict
                ? "obligationsStateConflict"
                : "obligationsFormError";
          setErrors({});
          setFormError(message);
          setRetryable(false);
          if (conflict) void invalidateObligationFinance(queryClient, spaceId);
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setFormError("rateLimited");
          setRetryable(true);
        } else if (failure.status === 401) {
          setFormError(undefined);
          setRetryable(false);
        } else if (failure.status >= 500) {
          setFormError("obligationsServerError");
          setRetryable(true);
        } else if (failure.status === 404) {
          idempotencyKey.current = null;
          setFormError("obligationsMissing");
          setRetryable(false);
        } else {
          idempotencyKey.current = null;
          setErrors({});
          setFormError("obligationsFormError");
          setRetryable(false);
        }
      } else {
        setFormError("obligationsNetworkError");
        setRetryable(true);
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  const recurrencePreview = buildRecurrence(values);
  const preview =
    recurrencePreview &&
    validRecurrence(recurrencePreview) &&
    isCivilDate(values.startDate)
      ? nextOccurrenceDates(
          recurrencePreview,
          values.startDate,
          values.endDate && isCivilDate(values.endDate) ? values.endDate : null,
          today,
          5,
        )
      : [];

  const title = obligation
    ? t.obligationsFormEditTitle
    : t.obligationsFormCreateTitle;
  const id = (field: string) => `${baseId}-${field}`;

  return (
    <FinanceDialog
      ref={dialogRef}
      title={title}
      focusKey={title}
      onClose={onClose}
      closeDisabled={busy}
    >
      <form
        className="finance-form obligations-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <Alert>{formError && !retryWait.wait ? t[formError] : undefined}</Alert>
        <RetryWait wait={retryWait.wait} />
        {formError && retryable && (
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
          <Field
            id={id("name")}
            label={t.obligationsName}
            autoComplete="off"
            maxLength={100}
            value={values.name}
            error={errors.name ? t[errors.name] : undefined}
            onChange={(event) => update("name", event.target.value)}
          />
          <Field
            id={id("expectedAmount")}
            label={`${t.obligationsExpectedAmount} (${currency})`}
            inputMode="decimal"
            autoComplete="off"
            value={values.expectedAmount}
            hint={t.obligationsAmountHint}
            error={errors.expectedAmount ? t[errors.expectedAmount] : undefined}
            onChange={(event) => update("expectedAmount", event.target.value)}
          />
          <div className="obligations-row">
            <FieldFrame id={id("frequency")} label={t.obligationsFrequency}>
              {({ describedBy }) => (
                <Select
                  id={id("frequency")}
                  value={values.frequency}
                  aria-describedby={describedBy}
                  onChange={(event) =>
                    update("frequency", event.target.value as Frequency)
                  }
                >
                  {FREQUENCIES.map((frequency) => (
                    <option key={frequency} value={frequency}>
                      {frequency === "MONTHLY"
                        ? t.obligationsFrequencyMonthly
                        : frequency === "WEEKLY"
                          ? t.obligationsFrequencyWeekly
                          : t.obligationsFrequencyYearly}
                    </option>
                  ))}
                </Select>
              )}
            </FieldFrame>
            <Field
              id={id("interval")}
              label={t.obligationsInterval}
              inputMode="numeric"
              autoComplete="off"
              value={values.interval}
              hint={t.obligationsIntervalHint}
              error={errors.interval ? t[errors.interval] : undefined}
              onChange={(event) => update("interval", event.target.value)}
            />
          </div>
          {values.frequency === "WEEKLY" && (
            <FieldFrame
              id={id("dayOfWeek")}
              label={t.obligationsDayOfWeek}
              error={errors.dayOfWeek ? t[errors.dayOfWeek] : undefined}
            >
              {({ describedBy, invalid }) => (
                <Select
                  id={id("dayOfWeek")}
                  value={values.dayOfWeek}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) => update("dayOfWeek", event.target.value)}
                >
                  {[1, 2, 3, 4, 5, 6, 7].map((day) => (
                    <option key={day} value={String(day)}>
                      {formatWeekdayName(day, locale)}
                    </option>
                  ))}
                </Select>
              )}
            </FieldFrame>
          )}
          {values.frequency === "YEARLY" && (
            <FieldFrame
              id={id("monthOfYear")}
              label={t.obligationsMonthOfYear}
              error={errors.monthOfYear ? t[errors.monthOfYear] : undefined}
            >
              {({ describedBy, invalid }) => (
                <Select
                  id={id("monthOfYear")}
                  value={values.monthOfYear}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) =>
                    update("monthOfYear", event.target.value)
                  }
                >
                  {Array.from({ length: 12 }, (_, index) => index + 1).map(
                    (month) => (
                      <option key={month} value={String(month)}>
                        {formatMonthName(month, locale)}
                      </option>
                    ),
                  )}
                </Select>
              )}
            </FieldFrame>
          )}
          {values.frequency !== "WEEKLY" && (
            <Field
              id={id("dayOfMonth")}
              label={t.obligationsDayOfMonth}
              inputMode="numeric"
              autoComplete="off"
              value={values.dayOfMonth}
              hint={
                values.frequency === "YEARLY"
                  ? t.obligationsDayOfMonthYearlyHint
                  : t.obligationsDayOfMonthHint
              }
              error={errors.dayOfMonth ? t[errors.dayOfMonth] : undefined}
              onChange={(event) => update("dayOfMonth", event.target.value)}
            />
          )}
          <div className="obligations-row">
            <FieldFrame
              id={id("startDate")}
              label={t.obligationsStartDate}
              error={errors.startDate ? t[errors.startDate] : undefined}
            >
              {({ describedBy, invalid }) => (
                <DateInput
                  id={id("startDate")}
                  min={MIN_OBLIGATION_DATE}
                  value={values.startDate}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) => update("startDate", event.target.value)}
                />
              )}
            </FieldFrame>
            <FieldFrame
              id={id("endDate")}
              label={t.obligationsEndDate}
              error={errors.endDate ? t[errors.endDate] : undefined}
            >
              {({ describedBy, invalid }) => (
                <DateInput
                  id={id("endDate")}
                  min={MIN_OBLIGATION_DATE}
                  value={values.endDate}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) => update("endDate", event.target.value)}
                />
              )}
            </FieldFrame>
          </div>
          <FieldFrame
            id={id("categoryId")}
            label={t.obligationsCategory}
            error={errors.categoryId ? t[errors.categoryId] : undefined}
          >
            {({ describedBy, invalid }) => (
              <Select
                id={id("categoryId")}
                value={values.categoryId}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) => update("categoryId", event.target.value)}
              >
                <option value="">{t.obligationsNoCategory}</option>
                {categoryOptions.map((category) => (
                  <option key={category.id} value={category.id}>
                    {category.name}
                  </option>
                ))}
                {values.categoryId &&
                  !categoryOptions.some(
                    (category) => category.id === values.categoryId,
                  ) && (
                    <option value={values.categoryId}>
                      {t.paymentsUnknownCategory}
                    </option>
                  )}
              </Select>
            )}
          </FieldFrame>
          <FieldFrame
            id={id("suggestedAccountId")}
            label={t.obligationsSuggestedAccount}
            error={
              errors.suggestedAccountId
                ? t[errors.suggestedAccountId]
                : undefined
            }
          >
            {({ describedBy, invalid }) => (
              <Select
                id={id("suggestedAccountId")}
                value={values.suggestedAccountId}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) =>
                  update("suggestedAccountId", event.target.value)
                }
              >
                <option value="">{t.obligationsNoSuggestedAccount}</option>
                {accountOptions.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}
                  </option>
                ))}
                {values.suggestedAccountId &&
                  !accountOptions.some(
                    (account) => account.id === values.suggestedAccountId,
                  ) && (
                    <option value={values.suggestedAccountId}>
                      {t.paymentsUnknownAccount}
                    </option>
                  )}
              </Select>
            )}
          </FieldFrame>
          <FieldFrame
            id={id("loanAccountId")}
            label={t.obligationsLoanAccount}
            error={errors.loanAccountId ? t[errors.loanAccountId] : undefined}
            hint={t.obligationsLoanHint}
          >
            {({ describedBy, invalid }) => (
              <Select
                id={id("loanAccountId")}
                value={values.loanAccountId}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) =>
                  update("loanAccountId", event.target.value)
                }
              >
                <option value="">{t.obligationsNoLoanAccount}</option>
                {loanOptions.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}
                  </option>
                ))}
                {values.loanAccountId &&
                  !loanOptions.some(
                    (account) => account.id === values.loanAccountId,
                  ) && (
                    <option value={values.loanAccountId}>
                      {t.paymentsUnknownAccount}
                    </option>
                  )}
              </Select>
            )}
          </FieldFrame>
          <FieldFrame
            id={id("cardAccountId")}
            label={t.obligationsCardAccount}
            error={errors.cardAccountId ? t[errors.cardAccountId] : undefined}
            hint={t.obligationsCardHint}
          >
            {({ describedBy, invalid }) => (
              <Select
                id={id("cardAccountId")}
                value={values.cardAccountId}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) =>
                  update("cardAccountId", event.target.value)
                }
              >
                <option value="">{t.obligationsNoCardAccount}</option>
                {cardOptions.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}
                  </option>
                ))}
                {values.cardAccountId &&
                  !cardOptions.some(
                    (account) => account.id === values.cardAccountId,
                  ) && (
                    <option value={values.cardAccountId}>
                      {t.paymentsUnknownAccount}
                    </option>
                  )}
              </Select>
            )}
          </FieldFrame>
          <fieldset className="payments-reminder">
            <legend>{t.obligationsReminder}</legend>
            <p className="payments-dialog-hint">{t.obligationsReminderHint}</p>
            <label className="finance-checkbox">
              <input
                id={id("reminderEnabled")}
                type="checkbox"
                checked={values.reminderEnabled}
                onChange={(event) =>
                  update("reminderEnabled", event.target.checked)
                }
              />
              {t.obligationsReminderEnabled}
            </label>
            <Field
              id={id("reminderDays")}
              label={t.obligationsReminderDays}
              inputMode="numeric"
              autoComplete="off"
              value={values.reminderDays}
              disabled={!values.reminderEnabled}
              hint={t.obligationsReminderDaysHint}
              error={errors.reminderDays ? t[errors.reminderDays] : undefined}
              onChange={(event) => update("reminderDays", event.target.value)}
            />
          </fieldset>
          <section
            className="payments-preview"
            aria-labelledby={id("preview-title")}
          >
            <h3 id={id("preview-title")}>{t.obligationsPreview}</h3>
            {preview.length > 0 ? (
              <ul className="payments-preview-list">
                {preview.map((date) => (
                  <li key={date}>
                    <time dateTime={date}>{formatCivilDate(date, locale)}</time>
                  </li>
                ))}
              </ul>
            ) : (
              <p>{t.obligationsPreviewEmpty}</p>
            )}
            <p className="payments-dialog-hint">{t.obligationsPreviewNote}</p>
          </section>
        </fieldset>
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {busy ? t.obligationsSaving : t.obligationsSave}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
