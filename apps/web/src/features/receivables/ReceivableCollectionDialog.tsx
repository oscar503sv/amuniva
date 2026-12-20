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
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import {
  FORBIDDEN_DESCRIPTION_RE,
  MAX_MINOR_UNITS,
  moneyStringToMinor,
  parseNonNegativeAmountToMinor,
} from "../movement-form/amount";
import { todayInTimeZone, validateEffectiveDate } from "../movement-form/date";
import { FieldFrame } from "../obligations/field-frame";
import {
  invalidateReceivableFinance,
  recordReceivableCollection,
} from "./commands";
import { receivableActionError } from "./errors";
import { isReceivableAccountType } from "./form";

type Account = ApiSchemas["Account"];
type FieldName =
  | "accountId"
  | "principal"
  | "interest"
  | "total"
  | "categoryId"
  | "effectiveDate"
  | "description";
type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "accountId",
  "principal",
  "interest",
  "total",
  "categoryId",
  "effectiveDate",
  "description",
];

function amountError(
  parsed: ReturnType<typeof parseNonNegativeAmountToMinor>,
  field: "principal" | "interest",
): Message | undefined {
  if (parsed.ok) return undefined;
  return field === "principal"
    ? "receivablePrincipalInvalid"
    : "receivableInterestInvalid";
}

export function ReceivableCollectionDialog({
  spaceId,
  receivableAccountId,
  pendingBalance,
  currency,
  timeZone,
  accounts,
  categories,
  onClose,
  onDone,
}: {
  spaceId: string;
  receivableAccountId: string;
  pendingBalance: string;
  currency: string;
  timeZone: string;
  accounts: Account[];
  categories: Category[];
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
  const pendingMinor = BigInt(moneyStringToMinor(pendingBalance, currency));
  const activeAssets = accounts.filter(
    (account) =>
      account.status === "ACTIVE" &&
      account.class === "ASSET" &&
      !isReceivableAccountType(account.type),
  );
  const incomeCategories = categories.filter(
    (category) => category.kind === "INCOME" && category.active,
  );
  const [values, setValues] = useState({
    accountId: "",
    principal: "",
    interest: "",
    categoryId: "",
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
    setValues((previous) => ({ ...previous, [field]: value }));
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field as FieldName];
      if (field === "principal" || field === "interest") delete next.total;
      return next;
    });
    setFormError(undefined);
  }

  const principalParsed = parseNonNegativeAmountToMinor(
    values.principal.trim(),
  );
  const interestParsed = parseNonNegativeAmountToMinor(values.interest.trim());
  const breakdownValid = principalParsed.ok && interestParsed.ok;
  const totalMinor = breakdownValid
    ? principalParsed.minor + interestParsed.minor
    : undefined;

  function focusFirst(current: FieldErrors) {
    const first = FIELD_ORDER.find((field) => current[field]);
    if (first) pendingFocus.current = first;
  }

  function validate():
    | { ok: true; body: ApiSchemas["ReceivableCollectionRequest"] }
    | { ok: false; errors: FieldErrors } {
    const next: FieldErrors = {};
    if (!values.accountId) {
      next.accountId = "receivableCollectionSelectAccount";
    } else if (
      !activeAssets.some((account) => account.id === values.accountId)
    ) {
      next.accountId = "receivableAccountInvalid";
    }
    const principalError = amountError(principalParsed, "principal");
    if (principalError) next.principal = principalError;
    const interestError = amountError(interestParsed, "interest");
    if (interestError) next.interest = interestError;
    if (
      principalParsed.ok &&
      principalParsed.minor > 0n &&
      principalParsed.minor > pendingMinor
    ) {
      next.principal = "receivableOverpayment";
    }
    if (
      breakdownValid &&
      (totalMinor! === 0n || totalMinor! > MAX_MINOR_UNITS)
    ) {
      next.total = "receivableCollectionTotalInvalid";
    }
    if (
      values.categoryId &&
      !incomeCategories.some((category) => category.id === values.categoryId)
    ) {
      next.categoryId = "receivableCategoryInvalid";
    }
    const dateError = validateEffectiveDate(values.effectiveDate, today);
    if (dateError) {
      next.effectiveDate =
        dateError === "empty"
          ? "receivableDateRequired"
          : dateError === "future"
            ? "receivableDateFuture"
            : dateError === "tooOld"
              ? "receivableDateTooOld"
              : "receivableDateInvalid";
    }
    const rawDescription = values.description.trim();
    const description = rawDescription.normalize("NFC");
    if (
      description &&
      ([...description].length > 500 ||
        FORBIDDEN_DESCRIPTION_RE.test(rawDescription))
    ) {
      next.description = "receivableDescriptionInvalid";
    }
    if (
      Object.keys(next).length > 0 ||
      !principalParsed.ok ||
      !interestParsed.ok ||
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
    const fingerprint = JSON.stringify([spaceId, receivableAccountId, body]);
    if (attempt.current?.fingerprint !== fingerprint) {
      attempt.current = { fingerprint, key: crypto.randomUUID() };
    }
    const key = attempt.current.key;
    try {
      await recordReceivableCollection(spaceId, receivableAccountId, body, key);
      attempt.current = undefined;
      await invalidateReceivableFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("receivableCollectionSaved"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          releaseKey();
          const mapped: FieldErrors = {};
          const fields = failure.details.fields;
          if (Array.isArray(fields)) {
            for (const field of fields) {
              if (field === "accountId")
                mapped.accountId = "receivableAccountInvalid";
              if (field === "principal")
                mapped.principal = "receivablePrincipalInvalid";
              if (field === "interest")
                mapped.interest = "receivableInterestInvalid";
              if (field === "amount")
                mapped.total = "receivableCollectionTotalInvalid";
              if (field === "categoryId")
                mapped.categoryId = "receivableCategoryInvalid";
              if (field === "effectiveDate")
                mapped.effectiveDate = "receivableDateInvalid";
              if (field === "description")
                mapped.description = "receivableDescriptionInvalid";
            }
          }
          setErrors(mapped);
          setFormError({ message: "invalidInput", retryable: false });
          focusFirst(mapped);
        } else if (failure.status === 422) {
          releaseKey();
          if (failure.code === "RECEIVABLE_OVERPAYMENT") {
            setErrors({ principal: "receivableOverpayment" });
            pendingFocus.current = "principal";
          } else {
            setErrors({ accountId: "receivableInsufficientCash" });
            pendingFocus.current = "accountId";
          }
          setFormError(undefined);
        } else if (failure.status === 409) {
          releaseKey();
          setErrors({});
          setFormError({
            message:
              failure.code === "IDEMPOTENCY_KEY_REUSED"
                ? "receivableKeyConflict"
                : "receivableStateConflict",
            retryable: false,
          });
          await invalidateReceivableFinance(queryClient, spaceId);
        } else if (failure.status === 429) {
          retryWait.block(failure);
          setFormError({ message: "rateLimited", retryable: true });
        } else if (
          failure.status === 503 ||
          failure.code === "TRANSIENT_CONFLICT"
        ) {
          setFormError({
            message: "receivableTransientError",
            retryable: true,
          });
        } else if (failure.status >= 500) {
          setFormError({ message: "receivableServerError", retryable: true });
        } else {
          releaseKey();
          setFormError({
            message: receivableActionError(failure),
            retryable: false,
          });
        }
      } else {
        setFormError({ message: "receivableNetworkError", retryable: true });
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  const dialogTitle = t.receivableCollectionTitle;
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
        <fieldset disabled={busy} className="receivable-fieldset">
          <legend className="visually-hidden">{dialogTitle}</legend>
          <FieldFrame
            id={`${baseId}-accountId`}
            label={t.receivableCollectionAccount}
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
                <option value="">{t.receivableCollectionSelectAccount}</option>
                {activeAssets.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}
                  </option>
                ))}
              </Select>
            )}
          </FieldFrame>
          <fieldset className="receivable-fieldset receivable-fieldset-box">
            <legend>{t.receivableCollectionBreakdown}</legend>
            <p className="receivable-hint">{t.receivableCollectionHint}</p>
            <Field
              id={`${baseId}-principal`}
              label={t.receivableCollectionPrincipal}
              inputMode="decimal"
              autoComplete="off"
              value={values.principal}
              error={errors.principal ? t[errors.principal] : undefined}
              onChange={(event) => update("principal", event.target.value)}
            />
            <Field
              id={`${baseId}-interest`}
              label={t.receivableCollectionInterest}
              inputMode="decimal"
              autoComplete="off"
              value={values.interest}
              error={errors.interest ? t[errors.interest] : undefined}
              onChange={(event) => update("interest", event.target.value)}
            />
            <div className="receivable-collection-total" aria-live="polite">
              <span>{t.receivableCollectionTotal}</span>
              <strong>{totalText}</strong>
              <div aria-live="polite">
                {errors.total && (
                  <span id={errorId} className="ui-field__error">
                    {t[errors.total]}
                  </span>
                )}
              </div>
            </div>
          </fieldset>
          <FieldFrame
            id={`${baseId}-categoryId`}
            label={t.receivableCollectionCategory}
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
                <option value="">{t.receivableCollectionNoCategory}</option>
                {incomeCategories.map((category) => (
                  <option key={category.id} value={category.id}>
                    {category.name}
                  </option>
                ))}
              </Select>
            )}
          </FieldFrame>
          <FieldFrame
            id={`${baseId}-effectiveDate`}
            label={t.receivableCollectionDate}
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
            label={t.receivableCollectionDescription}
            autoComplete="off"
            value={values.description}
            error={errors.description ? t[errors.description] : undefined}
            onChange={(event) => update("description", event.target.value)}
          />
        </fieldset>
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t.receivableCollectionSubmit}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
