import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useNavigate } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Alert, Button, Card, Skeleton } from "@amuniva/ui";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { formatMoney } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import type { Locale, Message } from "../../lib/messages";
import type { Profile } from "../../lib/api";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import type { Category } from "../../lib/queries/categories";
import { usePersonalSpace } from "../../lib/queries/spaces";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { moneyStringToMinor, parseAmountToMinor } from "./amount";
import { createMovement } from "./api";
import { todayInTimeZone, validateEffectiveDate } from "./date";
import {
  buildMovementPayload,
  isMovementType,
  MOVEMENT_TYPES,
} from "./payload";
import type {
  CreateMovementRequest,
  MovementType,
  MovementValues,
} from "./payload";
import "./movement-form.css";

type Account = ApiSchemas["Account"];
type Space = ApiSchemas["Space"];

type FieldName =
  | "type"
  | "accountId"
  | "counterAccountId"
  | "categoryId"
  | "amount"
  | "effectiveDate"
  | "description";

type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "type",
  "accountId",
  "counterAccountId",
  "categoryId",
  "amount",
  "effectiveDate",
  "description",
];

// Mirrors validateCreate in backend/internal/transactions/movements.go: the
// backend requires unicode.IsGraphic (letters, marks, numbers, punctuation,
// symbols, and Zs), so controls and format runes such as Cf/ZWJ are rejected.
const FORBIDDEN_DESCRIPTION_RE =
  /[\p{Cc}\p{Cf}\p{Cn}\p{Co}\p{Cs}\p{Zl}\p{Zp}]/u;

const TYPE_MESSAGES: Record<MovementType, Message> = {
  EXPENSE: "typeExpense",
  INCOME: "typeIncome",
  TRANSFER: "typeTransfer",
  CARD_PAYMENT: "typeCardPayment",
};

const ACCOUNT_TYPE_MESSAGES: Record<Account["type"], Message> = {
  CASH: "accountTypeCash",
  BANK: "accountTypeBank",
  OTHER_ASSET: "accountTypeOtherAsset",
  CREDIT_CARD: "accountTypeCreditCard",
  OTHER_LIABILITY: "accountTypeOtherLiability",
};

const SERVER_FIELD_MESSAGES: Record<FieldName, Message> = {
  type: "invalidType",
  accountId: "invalidAccount",
  counterAccountId: "invalidDestination",
  categoryId: "invalidCategory",
  amount: "amountInvalid",
  effectiveDate: "dateInvalid",
  description: "descriptionInvalid",
};

function isFieldName(value: string): value is FieldName {
  return (FIELD_ORDER as readonly string[]).includes(value);
}

function FieldFrame({
  id,
  label,
  hint,
  error,
  children,
}: {
  id: string;
  label: string;
  hint?: string;
  error?: string;
  children: (ids: {
    describedBy: string | undefined;
    invalid: boolean;
  }) => ReactNode;
}) {
  const hintId = hint ? `${id}-hint` : undefined;
  const errorId = error ? `${id}-error` : undefined;
  return (
    <div className="movement-field">
      <label htmlFor={id}>{label}</label>
      {children({
        describedBy: [hintId, errorId].filter(Boolean).join(" ") || undefined,
        invalid: Boolean(error),
      })}
      {hint && (
        <span id={hintId} className="movement-field__hint">
          {hint}
        </span>
      )}
      <div className="movement-field__error-slot" aria-live="polite">
        {error && (
          <span id={errorId} className="movement-field__error">
            {error}
          </span>
        )}
      </div>
    </div>
  );
}

function accountBalance(account: Account, locale: Locale): string {
  return formatMoney(
    moneyStringToMinor(account.balance, account.currency),
    locale,
    account.currency,
  );
}

function accountLabel(
  account: Account,
  locale: Locale,
  t: Record<Message, string>,
): string {
  return `${account.name} · ${t[ACCOUNT_TYPE_MESSAGES[account.type]]} · ${accountBalance(account, locale)}`;
}

function isDestinationType(type: MovementType): boolean {
  return type === "TRANSFER" || type === "CARD_PAYMENT";
}

function isCategorizedType(type: MovementType): type is "EXPENSE" | "INCOME" {
  return type === "EXPENSE" || type === "INCOME";
}

function allowsAccount(account: Account, type: MovementType): boolean {
  if (account.status !== "ACTIVE") return false;
  if (type === "EXPENSE") {
    return account.class === "ASSET" || account.class === "LIABILITY";
  }
  return account.class === "ASSET";
}

function MovementPageFrame({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  return (
    <div className="movement-page">
      <h1>{t.movementTitle}</h1>
      <p className="page-description">{t.movementIntro}</p>
      {children}
    </div>
  );
}

export function MovementFormPage({
  profile,
  initialType,
  initialAccountId,
}: {
  profile: Profile;
  initialType?: string;
  initialAccountId?: string;
}) {
  const { t } = useI18n();
  const spaceQuery = usePersonalSpace();

  if (spaceQuery.isPending) {
    return (
      <MovementPageFrame>
        <div role="status" className="loading-card">
          <p>{t.loading}</p>
          <Skeleton />
          <Skeleton />
        </div>
      </MovementPageFrame>
    );
  }

  if (spaceQuery.isError || !spaceQuery.data) {
    return (
      <MovementPageFrame>
        <Alert>
          {spaceQuery.isError ? t.movementDataError : t.movementNoPersonalSpace}
        </Alert>
        <div className="movement-data-actions">
          <Button variant="secondary" onClick={() => void spaceQuery.refetch()}>
            {t.retry}
          </Button>
        </div>
      </MovementPageFrame>
    );
  }

  return (
    <MovementPageFrame>
      <MovementFormLoader
        key={spaceQuery.data.id}
        space={spaceQuery.data}
        profile={profile}
        initialType={initialType}
        initialAccountId={initialAccountId}
      />
    </MovementPageFrame>
  );
}

function MovementFormLoader({
  space,
  profile,
  initialType,
  initialAccountId,
}: {
  space: Space;
  profile: Profile;
  initialType?: string;
  initialAccountId?: string;
}) {
  const { t } = useI18n();
  const accountsQuery = useAccounts(space.id, "ACTIVE");

  if (accountsQuery.isPending) {
    return (
      <div role="status" className="movement-loading">
        <p>{t.loadingMovementData}</p>
        <Skeleton />
      </div>
    );
  }

  if (accountsQuery.isError) {
    return (
      <>
        <Alert>{t.movementDataError}</Alert>
        <div className="movement-data-actions">
          <Button
            variant="secondary"
            onClick={() => void accountsQuery.refetch()}
          >
            {t.retry}
          </Button>
        </div>
      </>
    );
  }

  return (
    <MovementFormContent
      space={space}
      accounts={accountsQuery.data}
      profile={profile}
      initialType={initialType}
      initialAccountId={initialAccountId}
    />
  );
}

function MovementFormContent({
  space,
  accounts,
  profile,
  initialType,
  initialAccountId,
}: {
  space: Space;
  accounts: Account[];
  profile: Profile;
  initialType?: string;
  initialAccountId?: string;
}) {
  const { t, locale } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const baseId = useId();

  const [values, setValues] = useState<MovementValues>(() => {
    const type = isMovementType(initialType) ? initialType : "EXPENSE";
    const preset = initialAccountId ?? "";
    const presetAccount = accounts.find(
      (account) => account.id === preset && account.status === "ACTIVE",
    );
    const validPreset = presetAccount ? preset : "";
    // Contextual links from a credit card pass the card as `accountId` with
    // type CARD_PAYMENT; the contract expects it as the destination. If the
    // preset is an asset instead, it stays as the source account.
    const cardDestination =
      type === "CARD_PAYMENT" && presetAccount?.type === "CREDIT_CARD"
        ? validPreset
        : "";
    return {
      type,
      accountId: cardDestination ? "" : validPreset,
      counterAccountId: cardDestination,
      categoryId: "",
      amount: "",
      effectiveDate: todayInTimeZone(profile.timeZone),
      description: "",
    };
  });

  const categoryKind = isCategorizedType(values.type) ? values.type : undefined;
  const categoriesQuery = useCategories(space.id, categoryKind);

  const [errors, setErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<Message | undefined>();
  const retryWait = useRetryWait();
  const [retryable, setRetryable] = useState(false);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<"form" | "success">("form");

  const inFlight = useRef(false);
  const idempotencyKey = useRef<string | null>(null);
  const focusAmountOnReset = useRef(false);
  const pendingFocus = useRef<FieldName | null>(null);

  const formRef = useRef<HTMLFormElement>(null);
  const accountRef = useRef<HTMLSelectElement>(null);
  const counterAccountRef = useRef<HTMLSelectElement>(null);
  const categoryRef = useRef<HTMLSelectElement>(null);
  const amountRef = useRef<HTMLInputElement>(null);
  const dateRef = useRef<HTMLInputElement>(null);
  const descriptionRef = useRef<HTMLTextAreaElement>(null);

  const mutation = useMutation({
    mutationFn: ({
      payload,
      key,
    }: {
      payload: CreateMovementRequest;
      key: string;
    }) => createMovement(space.id, payload, key),
  });

  const today = todayInTimeZone(profile.timeZone);
  const activeAccounts = accounts.filter(
    (account) => account.status === "ACTIVE",
  );

  const sourceOptions = activeAccounts.filter((account) =>
    allowsAccount(account, values.type),
  );
  const sourceAccount = sourceOptions.find(
    (account) => account.id === values.accountId,
  );
  const destinationOptions = activeAccounts.filter((account) => {
    if (account.id === values.accountId) return false;
    if (values.type === "TRANSFER" && account.class !== "ASSET") return false;
    if (values.type === "CARD_PAYMENT" && account.type !== "CREDIT_CARD")
      return false;
    if (!isDestinationType(values.type)) return false;
    if (sourceAccount && account.currency !== sourceAccount.currency)
      return false;
    return true;
  });
  const categoryOptions = (categoriesQuery.data ?? []).filter(
    (category: Category) => category.active && category.kind === categoryKind,
  );

  const parsedAmount = parseAmountToMinor(values.amount);
  const amountPreview = parsedAmount.ok
    ? formatMoney(
        parsedAmount.minor.toString(),
        locale,
        space.currencyCode || "USD",
      )
    : undefined;

  const focusField = useCallback((field: FieldName) => {
    switch (field) {
      case "type":
        formRef.current
          ?.querySelector<HTMLInputElement>(
            'input[name="movement-type"]:checked',
          )
          ?.focus();
        return;
      case "accountId":
        accountRef.current?.focus();
        return;
      case "counterAccountId":
        counterAccountRef.current?.focus();
        return;
      case "categoryId":
        categoryRef.current?.focus();
        return;
      case "amount":
        amountRef.current?.focus();
        return;
      case "effectiveDate":
        dateRef.current?.focus();
        return;
      case "description":
        descriptionRef.current?.focus();
        return;
    }
  }, []);

  useEffect(() => {
    if (status === "form" && focusAmountOnReset.current) {
      focusAmountOnReset.current = false;
      amountRef.current?.focus();
    }
  }, [status]);

  useEffect(() => {
    if (busy || !pendingFocus.current) return;
    const field = pendingFocus.current;
    pendingFocus.current = null;
    focusField(field);
  }, [busy, errors, focusField]);

  function focusFirstError(nextErrors: FieldErrors) {
    const first = FIELD_ORDER.find((field) => nextErrors[field]);
    if (first) pendingFocus.current = first;
  }

  function releaseKeyOnChange() {
    if (idempotencyKey.current !== null) idempotencyKey.current = null;
  }

  function updateField(
    field:
      | "accountId"
      | "counterAccountId"
      | "categoryId"
      | "amount"
      | "effectiveDate"
      | "description",
    value: string,
  ) {
    if (inFlight.current || values[field] === value) return;
    releaseKeyOnChange();
    setValues((previous) => {
      const next = { ...previous, [field]: value };
      if (
        field === "accountId" &&
        isDestinationType(previous.type) &&
        previous.counterAccountId
      ) {
        next.counterAccountId = "";
      }
      return next;
    });
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field];
      if (field === "accountId") delete next.counterAccountId;
      return next;
    });
    setFormError(undefined);
    setRetryable(false);
  }

  function changeType(nextType: MovementType) {
    if (inFlight.current) return;
    releaseKeyOnChange();
    setValues((previous) => {
      const accountStillAllowed = activeAccounts.some(
        (account) =>
          account.id === previous.accountId && allowsAccount(account, nextType),
      );
      return {
        ...previous,
        type: nextType,
        accountId: accountStillAllowed ? previous.accountId : "",
        counterAccountId: "",
        categoryId: "",
      };
    });
    setErrors({});
    setFormError(undefined);
    setRetryable(false);
  }

  function validate():
    | { ok: true; payload: CreateMovementRequest }
    | { ok: false; errors: FieldErrors } {
    const next: FieldErrors = {};

    if (!values.accountId) {
      next.accountId = "selectAccount";
    } else if (!sourceOptions.some((a) => a.id === values.accountId)) {
      next.accountId = "invalidAccount";
    }

    if (isDestinationType(values.type)) {
      if (!values.counterAccountId) {
        next.counterAccountId = "selectDestination";
      } else if (
        !destinationOptions.some((a) => a.id === values.counterAccountId)
      ) {
        next.counterAccountId = "invalidDestination";
      }
    }

    if (
      isCategorizedType(values.type) &&
      values.categoryId &&
      !categoryOptions.some((c) => c.id === values.categoryId)
    ) {
      next.categoryId = "invalidCategory";
    }

    const parsed = parseAmountToMinor(values.amount);
    if (!parsed.ok) {
      next.amount =
        parsed.reason === "empty"
          ? "fieldRequired"
          : parsed.reason === "zero"
            ? "amountZero"
            : parsed.reason === "tooLarge"
              ? "amountTooLarge"
              : "amountInvalid";
    }

    const dateError = validateEffectiveDate(values.effectiveDate, today);
    if (dateError) {
      next.effectiveDate =
        dateError === "empty"
          ? "fieldRequired"
          : dateError === "future"
            ? "dateFuture"
            : dateError === "tooOld"
              ? "dateTooOld"
              : "dateInvalid";
    }

    const rawDescription = values.description.trim();
    const description = rawDescription.normalize("NFC");
    if ([...description].length > 500) {
      next.description = "descriptionTooLong";
    } else if (FORBIDDEN_DESCRIPTION_RE.test(rawDescription)) {
      next.description = "descriptionInvalid";
    }

    if (Object.keys(next).length > 0 || !parsed.ok) {
      return { ok: false, errors: next };
    }

    return {
      ok: true,
      payload: buildMovementPayload(values, parsed.canonical),
    };
  }

  function handleError(error: unknown) {
    if (error instanceof ApiError) {
      if (error.status === 400 && error.code === "VALIDATION_FAILED") {
        idempotencyKey.current = null;
        const nextErrors: FieldErrors = {};
        let hasUnmapped = false;
        for (const field of error.details.fields ?? []) {
          if (isFieldName(field)) {
            nextErrors[field] = SERVER_FIELD_MESSAGES[field];
          } else {
            hasUnmapped = true;
          }
        }
        setErrors(nextErrors);
        setFormError("validationFailed");
        setRetryable(false);
        if (Object.keys(nextErrors).length > 0) {
          focusFirstError(nextErrors);
        } else if (hasUnmapped) {
          pendingFocus.current = "type";
        }
        return;
      }
      if (error.status === 422 || error.code === "INSUFFICIENT_CASH") {
        idempotencyKey.current = null;
        setErrors({ accountId: "insufficientCashAccount" });
        setFormError("movementInsufficientCash");
        setRetryable(false);
        pendingFocus.current = "accountId";
        return;
      }
      if (error.status === 409 && error.code === "IDEMPOTENCY_KEY_REUSED") {
        idempotencyKey.current = null;
        setErrors({});
        setFormError("idempotencyReused");
        setRetryable(false);
        return;
      }
      if (error.status === 429) {
        retryWait.block(error);
        setFormError("rateLimited");
        setRetryable(true);
        return;
      }
      if (error.status >= 500) {
        setFormError("serverError");
        setRetryable(true);
        return;
      }
      idempotencyKey.current = null;
      setErrors({});
      if (error.status === 401) {
        // The shared MutationCache handler clears the cache and redirects.
        setRetryable(false);
        return;
      }
      if (error.status === 404) {
        setFormError("notFoundError");
      } else {
        setFormError("movementSaveFailed");
      }
      setRetryable(false);
      return;
    }

    // Network failure: keep the idempotency key so retries reuse it.
    setFormError("networkError");
    setRetryable(true);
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
      focusFirstError(result.errors);
      return;
    }

    inFlight.current = true;
    setBusy(true);
    setErrors({});
    setFormError(undefined);
    setRetryable(false);

    const key = idempotencyKey.current ?? crypto.randomUUID();
    idempotencyKey.current = key;

    try {
      await mutation.mutateAsync({ payload: result.payload, key });
      idempotencyKey.current = null;
      setStatus("success");
      void queryClient.invalidateQueries({
        queryKey: ["finance", space.id],
      });
    } catch (error) {
      handleError(error);
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  function recordAnother() {
    idempotencyKey.current = null;
    setValues((previous) => ({
      ...previous,
      amount: "",
      effectiveDate: todayInTimeZone(profile.timeZone),
      description: "",
      categoryId: "",
      counterAccountId: "",
    }));
    setErrors({});
    setFormError(undefined);
    setRetryable(false);
    focusAmountOnReset.current = true;
    setStatus("form");
  }

  if (status === "success") {
    return (
      <Card className="movement-card movement-success">
        <Alert tone="success">{t.movementSaved}</Alert>
        <div className="movement-success-actions">
          <Button onClick={recordAnother}>{t.recordAnother}</Button>
          <Button
            variant="secondary"
            onClick={() => void navigate({ to: "/app" })}
          >
            {t.goBack}
          </Button>
        </div>
      </Card>
    );
  }

  const accountFieldId = `${baseId}-account`;
  const counterFieldId = `${baseId}-counter`;
  const categoryFieldId = `${baseId}-category`;
  const amountFieldId = `${baseId}-amount`;
  const dateFieldId = `${baseId}-date`;
  const descriptionFieldId = `${baseId}-description`;

  return (
    <Card className="movement-card">
      {activeAccounts.length === 0 && <Alert>{t.movementNoAccounts}</Alert>}
      <form
        ref={formRef}
        className="movement-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <div className="movement-error-summary">
          <Alert>
            {formError && !retryWait.wait ? t[formError] : undefined}
          </Alert>
          <RetryWait wait={retryWait.wait} />
        </div>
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

        <fieldset disabled={busy} className="movement-fieldset">
          <div className="movement-type">
            <div
              className="movement-segmented"
              role="radiogroup"
              aria-label={t.movementType}
              aria-invalid={errors.type ? true : undefined}
              aria-describedby={
                errors.type ? `${baseId}-type-error` : undefined
              }
            >
              {MOVEMENT_TYPES.map((type) => (
                <label key={type} className="movement-segmented__option">
                  <input
                    type="radio"
                    name="movement-type"
                    value={type}
                    checked={values.type === type}
                    onChange={() => changeType(type)}
                  />
                  <span>{t[TYPE_MESSAGES[type]]}</span>
                </label>
              ))}
            </div>
            <div className="movement-field__error-slot" aria-live="polite">
              {errors.type && (
                <span
                  id={`${baseId}-type-error`}
                  className="movement-field__error"
                >
                  {t[errors.type]}
                </span>
              )}
            </div>
          </div>

          <div key={values.type} className="movement-type-fields">
            <FieldFrame
              id={accountFieldId}
              label={
                isCategorizedType(values.type) ? t.account : t.sourceAccount
              }
              error={errors.accountId ? t[errors.accountId] : undefined}
            >
              {({ describedBy, invalid }) => (
                <select
                  id={accountFieldId}
                  ref={accountRef}
                  value={values.accountId}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) =>
                    updateField("accountId", event.target.value)
                  }
                >
                  <option value="">{t.accountPlaceholder}</option>
                  {sourceOptions.map((account) => (
                    <option key={account.id} value={account.id}>
                      {accountLabel(account, locale, t)}
                    </option>
                  ))}
                </select>
              )}
            </FieldFrame>

            {values.type === "TRANSFER" && (
              <FieldFrame
                id={counterFieldId}
                label={t.destinationAccount}
                error={
                  errors.counterAccountId
                    ? t[errors.counterAccountId]
                    : undefined
                }
              >
                {({ describedBy, invalid }) => (
                  <select
                    id={counterFieldId}
                    ref={counterAccountRef}
                    value={values.counterAccountId}
                    aria-invalid={invalid || undefined}
                    aria-describedby={describedBy}
                    onChange={(event) =>
                      updateField("counterAccountId", event.target.value)
                    }
                  >
                    <option value="">{t.accountPlaceholder}</option>
                    {destinationOptions.map((account) => (
                      <option key={account.id} value={account.id}>
                        {accountLabel(account, locale, t)}
                      </option>
                    ))}
                  </select>
                )}
              </FieldFrame>
            )}

            {values.type === "CARD_PAYMENT" && (
              <FieldFrame
                id={counterFieldId}
                label={t.cardAccount}
                error={
                  errors.counterAccountId
                    ? t[errors.counterAccountId]
                    : undefined
                }
              >
                {({ describedBy, invalid }) => (
                  <select
                    id={counterFieldId}
                    ref={counterAccountRef}
                    value={values.counterAccountId}
                    aria-invalid={invalid || undefined}
                    aria-describedby={describedBy}
                    onChange={(event) =>
                      updateField("counterAccountId", event.target.value)
                    }
                  >
                    <option value="">{t.accountPlaceholder}</option>
                    {destinationOptions.map((account) => (
                      <option key={account.id} value={account.id}>
                        {accountLabel(account, locale, t)}
                      </option>
                    ))}
                  </select>
                )}
              </FieldFrame>
            )}

            {isCategorizedType(values.type) && (
              <FieldFrame
                id={categoryFieldId}
                label={t.category}
                hint={
                  categoriesQuery.isError ? t.categoriesLoadError : undefined
                }
                error={errors.categoryId ? t[errors.categoryId] : undefined}
              >
                {({ describedBy, invalid }) => (
                  <select
                    id={categoryFieldId}
                    ref={categoryRef}
                    value={values.categoryId}
                    aria-invalid={invalid || undefined}
                    aria-describedby={describedBy}
                    disabled={categoriesQuery.isPending}
                    onChange={(event) =>
                      updateField("categoryId", event.target.value)
                    }
                  >
                    <option value="">{t.categoryPlaceholder}</option>
                    {categoryOptions.map((category) => (
                      <option key={category.id} value={category.id}>
                        {category.name}
                      </option>
                    ))}
                  </select>
                )}
              </FieldFrame>
            )}
          </div>

          <FieldFrame
            id={amountFieldId}
            label={t.amount}
            hint={t.amountHint}
            error={errors.amount ? t[errors.amount] : undefined}
          >
            {({ describedBy, invalid }) => (
              <>
                <input
                  id={amountFieldId}
                  ref={amountRef}
                  type="text"
                  inputMode="decimal"
                  autoComplete="off"
                  placeholder={locale === "es" ? "0,00" : "0.00"}
                  value={values.amount}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) =>
                    updateField("amount", event.target.value)
                  }
                />
                {amountPreview && (
                  <output
                    className="movement-amount-preview"
                    aria-live="polite"
                  >
                    {`${t.amountPreview} ${amountPreview}`}
                  </output>
                )}
              </>
            )}
          </FieldFrame>

          <FieldFrame
            id={dateFieldId}
            label={t.effectiveDate}
            error={errors.effectiveDate ? t[errors.effectiveDate] : undefined}
          >
            {({ describedBy, invalid }) => (
              <input
                id={dateFieldId}
                ref={dateRef}
                type="date"
                min="1970-01-01"
                max={today}
                value={values.effectiveDate}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) =>
                  updateField("effectiveDate", event.target.value)
                }
              />
            )}
          </FieldFrame>

          <FieldFrame
            id={descriptionFieldId}
            label={t.description}
            error={errors.description ? t[errors.description] : undefined}
          >
            {({ describedBy, invalid }) => (
              <textarea
                id={descriptionFieldId}
                ref={descriptionRef}
                rows={3}
                value={values.description}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) =>
                  updateField("description", event.target.value)
                }
              />
            )}
          </FieldFrame>
        </fieldset>

        <div className="movement-actions">
          <Button
            type="submit"
            className="movement-submit"
            busy={busy}
            disabled={activeAccounts.length === 0 || retryWait.blocked}
          >
            {busy ? t.savingMovement : t.saveMovement}
          </Button>
        </div>
        <div role="status" aria-live="polite" className="visually-hidden">
          {busy ? t.savingMovement : ""}
        </div>
      </form>
    </Card>
  );
}
