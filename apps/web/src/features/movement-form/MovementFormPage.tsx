import { useWriteMutation } from "../../lib/use-write-mutation";
import { errorMessage, isTransientWriteError } from "../../lib/errors";
import { personalWrite } from "../../lib/idempotent-write";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { PageHeader } from "../../layout/page-header";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { QueryState } from "../finance";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import {
  Alert,
  Button,
  Card,
  DateInput,
  Select,
  SegmentedControl,
  EmptyState,
} from "@amuniva/ui";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import type { Profile } from "../../lib/api";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import type { Category } from "../../lib/queries/categories";
import { usePersonalSpace } from "../../lib/queries/spaces";
import { isLoanAccountType } from "../loans";
import { isReceivableAccountType } from "../receivables";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import {
  formatMinorToDecimal,
  moneyStringToMinor,
  parseAmountToMinor,
} from "../../lib/money";
import {
  createInstallmentPurchase,
  createMovement,
} from "../../lib/commands/movements";
import {
  todayInTimeZone,
  validateEffectiveDate,
} from "../../lib/effective-date";
import {
  buildInstallmentPreview,
  nextCardInstallmentDate,
  normalizeRateE4,
  parseInstallmentCount,
  parseRateE4,
} from "./installment";
import {
  buildMovementPayload,
  isMovementType,
  MOVEMENT_TYPES,
} from "./payload";
import type {
  CreateInstallmentPurchaseRequest,
  CreateMovementRequest,
  MovementType,
  MovementValues,
} from "./payload";
import { formatCivilDate, isCivilDate } from "../../lib/obligation-dates";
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

type InstallmentFieldName =
  "installments" | "firstInstallmentDate" | "annualRate" | "installment";

type AnyFieldName = FieldName | InstallmentFieldName;

type FieldErrors = Partial<Record<AnyFieldName, Message>>;

type Submission =
  | { kind: "movement"; payload: CreateMovementRequest }
  | {
      kind: "installment";
      cardId: string;
      payload: CreateInstallmentPurchaseRequest;
    };

const FIELD_ORDER: readonly AnyFieldName[] = [
  "type",
  "accountId",
  "counterAccountId",
  "categoryId",
  "amount",
  "effectiveDate",
  "description",
  "installments",
  "firstInstallmentDate",
  "annualRate",
  "installment",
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
  LOAN: "accountTypeLoan",
  INFORMAL_DEBT: "accountTypeInformalDebt",
  RECEIVABLE: "accountTypeReceivable",
};

const SERVER_FIELD_MESSAGES: Record<AnyFieldName, Message> = {
  type: "invalidType",
  accountId: "invalidAccount",
  counterAccountId: "invalidDestination",
  categoryId: "invalidCategory",
  amount: "amountInvalid",
  effectiveDate: "dateInvalid",
  description: "descriptionInvalid",
  installments: "installmentsInvalid",
  firstInstallmentDate: "installmentsFirstDateInvalid",
  annualRate: "installmentsAnnualRateInvalid",
  installment: "installmentsInstallmentInvalid",
};

function isFieldName(value: string): value is AnyFieldName {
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
    <div className="ui-field">
      <label htmlFor={id}>{label}</label>
      {children({
        describedBy: [hintId, errorId].filter(Boolean).join(" ") || undefined,
        invalid: Boolean(error),
      })}
      {hint && (
        <span id={hintId} className="ui-field__hint">
          {hint}
        </span>
      )}
      <div aria-live="polite">
        {error && (
          <span id={errorId} className="ui-field__error">
            {error}
          </span>
        )}
      </div>
    </div>
  );
}

function isDestinationType(type: MovementType): boolean {
  return type === "TRANSFER" || type === "CARD_PAYMENT";
}

function isCategorizedType(type: MovementType): type is "EXPENSE" | "INCOME" {
  return type === "EXPENSE" || type === "INCOME";
}

function allowsAccount(account: Account, type: MovementType): boolean {
  if (account.status !== "ACTIVE") return false;
  if (isReceivableAccountType(account.type)) return false;
  if (type === "EXPENSE") {
    return (
      account.class === "ASSET" ||
      (account.class === "LIABILITY" && !isLoanAccountType(account.type))
    );
  }
  return account.class === "ASSET";
}

function MovementPageFrame({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  return (
    <div className="movement-page">
      <PageHeader actions={null} back="home">
        {t.movementTitle}
      </PageHeader>
      <PrivateMovementNotice />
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

  if (!spaceQuery.data) {
    return (
      <MovementPageFrame>
        <QueryState query={spaceQuery} layout="form" />
        {spaceQuery.isSuccess && <Alert>{t.movementNoPersonalSpace}</Alert>}
      </MovementPageFrame>
    );
  }

  return (
    <MovementPageFrame>
      {spaceQuery.isRefetchError && (
        <QueryState
          query={spaceQuery}
          layout="form"
          fallback="movementRefreshFailed"
        />
      )}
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

  if (!accountsQuery.data) {
    return (
      <QueryState
        query={accountsQuery}
        layout="form"
        loadingLabel={t.loadingMovementData}
      />
    );
  }

  return (
    <>
      {accountsQuery.isRefetchError && (
        <QueryState
          query={accountsQuery}
          layout="form"
          fallback="movementRefreshFailed"
        />
      )}
      <MovementFormContent
        space={space}
        accounts={accountsQuery.data}
        profile={profile}
        initialType={initialType}
        initialAccountId={initialAccountId}
      />
    </>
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
  const { hidden, renderMoney, visualMoney } = useMoneyFormat();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const baseId = useId();
  const initialResolvedType = isMovementType(initialType)
    ? initialType
    : "EXPENSE";
  const contextLoanId =
    initialResolvedType === "EXPENSE" && initialAccountId
      ? accounts.find(
          (account) =>
            account.id === initialAccountId &&
            account.status === "ACTIVE" &&
            isLoanAccountType(account.type),
        )?.id
      : undefined;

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
  const [installmentsEnabled, setInstallmentsEnabled] = useState(false);
  const [installmentCount, setInstallmentCount] = useState("3");
  const [firstInstallmentDate, setFirstInstallmentDate] = useState("");
  const [annualRate, setAnnualRate] = useState("");
  const [installmentAmount, setInstallmentAmount] = useState("");
  const [installmentTouched, setInstallmentTouched] = useState(false);

  const inFlight = useRef(false);
  const focusAmountOnReset = useRef(false);
  const pendingFocus = useRef<AnyFieldName | null>(null);

  const formRef = useRef<HTMLFormElement>(null);
  const accountRef = useRef<HTMLSelectElement>(null);
  const counterAccountRef = useRef<HTMLSelectElement>(null);
  const categoryRef = useRef<HTMLSelectElement>(null);
  const amountRef = useRef<HTMLInputElement>(null);
  const dateRef = useRef<HTMLInputElement>(null);
  const descriptionRef = useRef<HTMLTextAreaElement>(null);
  const installmentsRef = useRef<HTMLInputElement>(null);
  const firstInstallmentDateRef = useRef<HTMLInputElement>(null);
  const annualRateRef = useRef<HTMLInputElement>(null);
  const installmentAmountRef = useRef<HTMLInputElement>(null);

  const mutation = useWriteMutation({
    mutationFn: (submission: Submission) =>
      personalWrite(
        queryClient,
        space.id,
        submission.kind === "installment"
          ? `installment:${submission.cardId}`
          : `movement:${submission.payload.type}`,
        submission.payload,
        (key) =>
          submission.kind === "installment"
            ? createInstallmentPurchase(
                space.id,
                submission.cardId,
                submission.payload,
                key,
              )
            : createMovement(space.id, submission.payload, key),
      ),
  });

  const today = todayInTimeZone(profile.timeZone);
  const activeAccounts = accounts.filter(
    (account) => account.status === "ACTIVE",
  );

  const sourceOptions = activeAccounts.filter(
    (account) =>
      allowsAccount(account, values.type) ||
      (values.type === "EXPENSE" && account.id === contextLoanId),
  );
  const sourceAccount = sourceOptions.find(
    (account) => account.id === values.accountId,
  );
  function allowsDestination(account: Account, source: Account | undefined) {
    if (account.id === source?.id) return false;
    if (values.type === "TRANSFER" && account.class !== "ASSET") return false;
    if (values.type === "CARD_PAYMENT" && account.type !== "CREDIT_CARD")
      return false;
    if (!isDestinationType(values.type)) return false;
    return !source || account.currency === source.currency;
  }
  const destinationOptions = activeAccounts.filter((account) =>
    allowsDestination(account, sourceAccount),
  );
  const categoryOptions = (categoriesQuery.data ?? []).filter(
    (category: Category) => category.active && category.kind === categoryKind,
  );

  function accountOption(account: Account) {
    const name = `${account.name} · ${t[ACCOUNT_TYPE_MESSAGES[account.type]]}`;
    const balance = visualMoney(
      moneyStringToMinor(account.balance, account.currency),
      locale,
      account.currency,
    );
    const { earmarked, available } = account;
    const format = (amount: string) =>
      visualMoney(
        moneyStringToMinor(amount, account.currency),
        locale,
        account.currency,
      );
    return (
      <option
        key={account.id}
        value={account.id}
        aria-label={hidden ? `${name} · ${t.amountHidden}` : undefined}
      >
        {name} ·{" "}
        {values.type === "EXPENSE" && earmarked != null && available != null
          ? `${t.balance} ${balance} · ${t.goalEarmarked} ${format(earmarked)} · ${t.goalAvailable} ${format(available)}`
          : balance}
      </option>
    );
  }

  const parsedAmount = parseAmountToMinor(values.amount);
  const amountPreview = parsedAmount.ok
    ? renderMoney(
        parsedAmount.minor.toString(),
        locale,
        space.currencyCode || "USD",
      )
    : undefined;

  const installmentEligible =
    values.type === "EXPENSE" && sourceAccount?.type === "CREDIT_CARD";
  const installmentRate = parseRateE4(annualRate);
  const installmentCountValue = parseInstallmentCount(installmentCount.trim());
  const previewFirstDate =
    firstInstallmentDate.trim() !== "" &&
    isCivilDate(firstInstallmentDate.trim())
      ? firstInstallmentDate.trim()
      : nextCardInstallmentDate(
          today,
          sourceAccount?.creditCard?.paymentDueDay ?? null,
        );
  const suggestedMinor =
    installmentsEnabled &&
    installmentEligible &&
    parsedAmount.ok &&
    installmentRate.ok &&
    installmentCountValue !== undefined
      ? buildInstallmentPreview({
          totalMinor: parsedAmount.minor,
          count: installmentCountValue,
          rateE4: installmentRate.value,
          installmentMinor: null,
          firstDate: previewFirstDate,
        })?.installment
      : undefined;
  const displayedInstallment = installmentTouched
    ? installmentAmount
    : suggestedMinor !== undefined
      ? formatMinorToDecimal(suggestedMinor)
      : "";
  const parsedInstallmentInput = parseAmountToMinor(
    displayedInstallment.trim(),
  );
  const installmentPreview =
    installmentsEnabled &&
    installmentEligible &&
    parsedAmount.ok &&
    installmentRate.ok &&
    installmentCountValue !== undefined &&
    (firstInstallmentDate.trim() === "" ||
      isCivilDate(firstInstallmentDate.trim())) &&
    isCivilDate(previewFirstDate)
      ? buildInstallmentPreview({
          totalMinor: parsedAmount.minor,
          count: installmentCountValue,
          rateE4: installmentRate.value,
          installmentMinor:
            displayedInstallment.trim() !== "" && parsedInstallmentInput.ok
              ? parsedInstallmentInput.minor
              : null,
          firstDate: previewFirstDate,
        })
      : undefined;

  const focusField = useCallback((field: AnyFieldName) => {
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
      case "installments":
        installmentsRef.current?.focus();
        return;
      case "firstInstallmentDate":
        firstInstallmentDateRef.current?.focus();
        return;
      case "annualRate":
        annualRateRef.current?.focus();
        return;
      case "installment":
        installmentAmountRef.current?.focus();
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
    const nextAccount =
      field === "accountId"
        ? activeAccounts.find((account) => account.id === value)
        : undefined;
    setValues((previous) => {
      const next = { ...previous, [field]: value };
      if (
        field === "accountId" &&
        isDestinationType(previous.type) &&
        previous.counterAccountId &&
        !activeAccounts.some(
          (account) =>
            account.id === previous.counterAccountId &&
            allowsDestination(account, nextAccount),
        )
      ) {
        next.counterAccountId = "";
      }
      return next;
    });
    if (field === "accountId") {
      if (nextAccount?.type !== "CREDIT_CARD") {
        setInstallmentsEnabled(false);
        setInstallmentTouched(false);
      }
    }
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field];
      if (field === "accountId") {
        delete next.counterAccountId;
        if (
          activeAccounts.find((account) => account.id === value)?.type !==
          "CREDIT_CARD"
        ) {
          delete next.installments;
          delete next.firstInstallmentDate;
          delete next.annualRate;
          delete next.installment;
        }
      }
      return next;
    });
    setFormError(undefined);
    setRetryable(false);
  }

  function clearInstallmentErrors() {
    setErrors((previous) => {
      const next = { ...previous };
      delete next.installments;
      delete next.firstInstallmentDate;
      delete next.annualRate;
      delete next.installment;
      return next;
    });
  }

  function toggleInstallments(enabled: boolean) {
    if (inFlight.current) return;
    setInstallmentsEnabled(enabled);
    if (!enabled) setInstallmentTouched(false);
    clearInstallmentErrors();
    setFormError(undefined);
    setRetryable(false);
  }

  function updateInstallmentField(field: InstallmentFieldName, value: string) {
    if (inFlight.current) return;
    switch (field) {
      case "installments":
        setInstallmentCount(value);
        break;
      case "firstInstallmentDate":
        setFirstInstallmentDate(value);
        break;
      case "annualRate":
        setAnnualRate(value);
        break;
      case "installment":
        setInstallmentTouched(true);
        setInstallmentAmount(value);
        break;
    }
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field];
      return next;
    });
    setFormError(undefined);
    setRetryable(false);
  }

  function changeType(nextType: MovementType) {
    if (inFlight.current) return;
    if (nextType !== "EXPENSE") {
      setInstallmentsEnabled(false);
      setInstallmentTouched(false);
      clearInstallmentErrors();
    }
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
    { ok: true; submission: Submission } | { ok: false; errors: FieldErrors } {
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

    let installmentPayload: CreateInstallmentPurchaseRequest | undefined;
    if (installmentsEnabled && installmentEligible) {
      const firstDateTrimmed = firstInstallmentDate.trim();
      if (installmentCountValue === undefined) {
        next.installments = "installmentsInvalid";
      }
      if (!installmentRate.ok) {
        next.annualRate = "installmentsAnnualRateInvalid";
      }
      if (firstDateTrimmed !== "" && !isCivilDate(firstDateTrimmed)) {
        next.firstInstallmentDate = "installmentsFirstDateInvalid";
      }
      const installmentRaw = displayedInstallment.trim();
      const parsedInstallment = parseAmountToMinor(installmentRaw);
      if (installmentRaw !== "" && !parsedInstallment.ok) {
        next.installment = "installmentsInstallmentInvalid";
      }
      const installmentFieldsValid =
        !next.installments &&
        !next.annualRate &&
        !next.firstInstallmentDate &&
        !next.installment;
      if (
        parsed.ok &&
        installmentRate.ok &&
        installmentCountValue !== undefined &&
        installmentFieldsValid
      ) {
        const preview = buildInstallmentPreview({
          totalMinor: parsed.minor,
          count: installmentCountValue,
          rateE4: installmentRate.value,
          installmentMinor:
            installmentRaw !== "" && parsedInstallment.ok
              ? parsedInstallment.minor
              : null,
          firstDate:
            firstDateTrimmed !== ""
              ? firstDateTrimmed
              : nextCardInstallmentDate(
                  today,
                  sourceAccount?.creditCard?.paymentDueDay ?? null,
                ),
        });
        if (!preview) {
          next.installment = "installmentsPlanInvalid";
        } else {
          installmentPayload = {
            amount: parsed.canonical,
            installments: installmentCountValue,
            effectiveDate: values.effectiveDate,
            ...(firstDateTrimmed !== ""
              ? { firstInstallmentDate: firstDateTrimmed }
              : {}),
            ...(installmentRate.value !== null
              ? { annualRate: normalizeRateE4(installmentRate.value) }
              : {}),
            ...(installmentRaw !== ""
              ? { installment: formatMinorToDecimal(preview.installment) }
              : {}),
            ...(values.categoryId ? { categoryId: values.categoryId } : {}),
            ...(description !== "" ? { description } : {}),
          };
        }
      }
    }

    if (Object.keys(next).length > 0 || !parsed.ok) {
      return { ok: false, errors: next };
    }

    if (installmentPayload) {
      return {
        ok: true,
        submission: {
          kind: "installment",
          cardId: values.accountId,
          payload: installmentPayload,
        },
      };
    }
    return {
      ok: true,
      submission: {
        kind: "movement",
        payload: buildMovementPayload(values, parsed.canonical),
      },
    };
  }

  function handleError(error: unknown) {
    if (error instanceof ApiError) {
      if (error.status === 400 && error.code === "VALIDATION_FAILED") {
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
      if (error.code === "INSUFFICIENT_CASH") {
        setErrors({ accountId: "insufficientCashAccount" });
        setFormError("movementInsufficientCash");
        setRetryable(false);
        pendingFocus.current = "accountId";
        return;
      }
      if (isTransientWriteError(error)) {
        retryWait.block(error);
        setFormError(errorMessage(error, "serverError"));
        setRetryable(true);
        return;
      }
      setErrors({});
      if (error.status === 401) {
        // The shared MutationCache handler clears the cache and redirects.
        setRetryable(false);
        return;
      }
      if (error.status === 404) {
        setFormError("notFoundError");
      } else if (error.status === 409 || error.status === 422) {
        setFormError(errorMessage(error, "movementSaveFailed"));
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

    try {
      await mutation.mutateAsync(result.submission);
      setStatus("success");
      void invalidateSpaceFinance(queryClient, space.id);
    } catch (error) {
      handleError(error);
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  }

  function recordAnother() {
    resetInstallmentState();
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

  function resetInstallmentState() {
    setInstallmentsEnabled(false);
    setInstallmentCount("3");
    setFirstInstallmentDate("");
    setAnnualRate("");
    setInstallmentAmount("");
    setInstallmentTouched(false);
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
  const installmentsFieldId = `${baseId}-installments`;
  const firstInstallmentDateFieldId = `${baseId}-first-installment-date`;
  const annualRateFieldId = `${baseId}-annual-rate`;
  const installmentAmountFieldId = `${baseId}-installment-amount`;

  return (
    <Card className="movement-card">
      {activeAccounts.length === 0 && (
        <EmptyState
          icon="wallet"
          title={t.movementNoAccounts}
          description={t.accountsEmptyHint}
          action={
            <Link
              className="ui-button ui-button--primary"
              to="/app/accounts"
              search={{ status: undefined }}
            >
              {t.accounts}
            </Link>
          }
        />
      )}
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
          <legend className="visually-hidden">{t.movementTitle}</legend>
          <div className="movement-type">
            <SegmentedControl
              name="movement-type"
              label={t.movementType}
              value={values.type}
              options={MOVEMENT_TYPES.map((type) => ({
                value: type,
                label: t[TYPE_MESSAGES[type]],
              }))}
              errorId={errors.type ? `${baseId}-type-error` : undefined}
              onChange={changeType}
            />
            <div aria-live="polite">
              {errors.type && (
                <span id={`${baseId}-type-error`} className="ui-field__error">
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
                <Select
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
                  {sourceOptions.map(accountOption)}
                </Select>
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
                  <Select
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
                    {destinationOptions.map(accountOption)}
                  </Select>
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
                  <Select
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
                    {destinationOptions.map(accountOption)}
                  </Select>
                )}
              </FieldFrame>
            )}

            {isCategorizedType(values.type) && categoriesQuery.isError && (
              <QueryState
                query={categoriesQuery}
                fallback="categoriesLoadError"
              />
            )}
            {isCategorizedType(values.type) && (
              <FieldFrame
                id={categoryFieldId}
                label={t.category}
                error={errors.categoryId ? t[errors.categoryId] : undefined}
              >
                {({ describedBy, invalid }) => (
                  <Select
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
                  </Select>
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
                    {t.amountPreview} {amountPreview}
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
              <DateInput
                id={dateFieldId}
                ref={dateRef}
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

          {installmentEligible && (
            <div className="movement-installments">
              <label className="movement-installments__toggle">
                <input
                  id={`${baseId}-installments-enabled`}
                  type="checkbox"
                  name="installmentsEnabled"
                  checked={installmentsEnabled}
                  onChange={(event) => toggleInstallments(event.target.checked)}
                />
                <span>{t.installmentsToggle}</span>
              </label>
              {installmentsEnabled && (
                <fieldset className="movement-installments__fields">
                  <legend>{t.installmentsSection}</legend>
                  <div className="movement-installments__grid">
                    <FieldFrame
                      id={installmentsFieldId}
                      label={t.installmentsCount}
                      hint={t.installmentsCountHint}
                      error={
                        errors.installments ? t[errors.installments] : undefined
                      }
                    >
                      {({ describedBy, invalid }) => (
                        <input
                          id={installmentsFieldId}
                          ref={installmentsRef}
                          name="installments"
                          type="text"
                          inputMode="numeric"
                          autoComplete="off"
                          value={installmentCount}
                          aria-invalid={invalid || undefined}
                          aria-describedby={describedBy}
                          onChange={(event) =>
                            updateInstallmentField(
                              "installments",
                              event.target.value,
                            )
                          }
                        />
                      )}
                    </FieldFrame>
                    <FieldFrame
                      id={firstInstallmentDateFieldId}
                      label={t.installmentsFirstDate}
                      hint={t.installmentsFirstDateHint}
                      error={
                        errors.firstInstallmentDate
                          ? t[errors.firstInstallmentDate]
                          : undefined
                      }
                    >
                      {({ describedBy, invalid }) => (
                        <DateInput
                          id={firstInstallmentDateFieldId}
                          ref={firstInstallmentDateRef}
                          name="firstInstallmentDate"
                          min="1900-01-01"
                          value={firstInstallmentDate}
                          aria-invalid={invalid || undefined}
                          aria-describedby={describedBy}
                          onChange={(event) =>
                            updateInstallmentField(
                              "firstInstallmentDate",
                              event.target.value,
                            )
                          }
                        />
                      )}
                    </FieldFrame>
                    <FieldFrame
                      id={annualRateFieldId}
                      label={t.installmentsAnnualRate}
                      hint={t.installmentsAnnualRateHint}
                      error={
                        errors.annualRate ? t[errors.annualRate] : undefined
                      }
                    >
                      {({ describedBy, invalid }) => (
                        <input
                          id={annualRateFieldId}
                          ref={annualRateRef}
                          name="annualRate"
                          type="text"
                          inputMode="decimal"
                          autoComplete="off"
                          value={annualRate}
                          aria-invalid={invalid || undefined}
                          aria-describedby={describedBy}
                          onChange={(event) =>
                            updateInstallmentField(
                              "annualRate",
                              event.target.value,
                            )
                          }
                        />
                      )}
                    </FieldFrame>
                    <FieldFrame
                      id={installmentAmountFieldId}
                      label={t.installmentsInstallment}
                      hint={t.installmentsInstallmentHint}
                      error={
                        errors.installment ? t[errors.installment] : undefined
                      }
                    >
                      {({ describedBy, invalid }) => (
                        <input
                          id={installmentAmountFieldId}
                          ref={installmentAmountRef}
                          name="installment"
                          type="text"
                          inputMode="decimal"
                          autoComplete="off"
                          value={displayedInstallment}
                          aria-invalid={invalid || undefined}
                          aria-describedby={describedBy}
                          onChange={(event) =>
                            updateInstallmentField(
                              "installment",
                              event.target.value,
                            )
                          }
                        />
                      )}
                    </FieldFrame>
                  </div>
                  {suggestedMinor !== undefined && (
                    <p
                      className="movement-installments__suggested"
                      aria-live="polite"
                    >
                      {t.installmentsSuggested}:{" "}
                      {renderMoney(
                        suggestedMinor.toString(),
                        locale,
                        space.currencyCode || "USD",
                      )}
                    </p>
                  )}
                  {installmentPreview && (
                    <section
                      className="movement-installments__preview"
                      aria-labelledby={`${baseId}-installments-preview-title`}
                    >
                      <h2
                        id={`${baseId}-installments-preview-title`}
                        className="movement-installments__preview-title"
                      >
                        {t.installmentsPreviewTitle}
                      </h2>
                      <p className="movement-installments__note">
                        {t.installmentsPreviewNote}
                      </p>
                      <div
                        className="movement-installments__scroll"
                        role="region"
                        aria-labelledby={`${baseId}-installments-preview-title`}
                        // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- Allow keyboard scrolling of the table region.
                        tabIndex={0}
                      >
                        <table className="movement-installments__table">
                          <caption className="visually-hidden">
                            {t.installmentsPreviewTitle}
                          </caption>
                          <thead>
                            <tr>
                              <th scope="col">
                                {t.installmentsPreviewNumber.replace(
                                  "{number}",
                                  "#",
                                )}
                              </th>
                              <th scope="col">{t.effectiveDate}</th>
                              <th scope="col">{t.amount}</th>
                            </tr>
                          </thead>
                          <tbody>
                            {installmentPreview.rows.map((row) => (
                              <tr key={row.number}>
                                <td>
                                  {t.installmentsPreviewNumber.replace(
                                    "{number}",
                                    String(row.number),
                                  )}
                                </td>
                                <td>{formatCivilDate(row.date, locale)}</td>
                                <td className="finance-money">
                                  {renderMoney(
                                    row.amount.toString(),
                                    locale,
                                    space.currencyCode || "USD",
                                  )}
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    </section>
                  )}
                </fieldset>
              )}
            </div>
          )}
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
