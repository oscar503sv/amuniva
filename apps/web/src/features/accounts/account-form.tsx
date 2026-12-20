import { FinanceDialogActions } from "../finance";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { RetryWait } from "../../lib/retry-wait";
import type { useRetryWait } from "../../lib/retry-wait";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  Alert,
  Button,
  DateInput,
  Field,
  Select,
  SkinPicker,
} from "@amuniva/ui";
import { useId, useRef, useState } from "react";
import type { RefObject, FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { usdMinor } from "../../lib/format";
import {
  accountPath,
  accountsPath,
  useAccounts,
} from "../../lib/queries/accounts";
import { todayInTimeZone } from "../movement-form/date";
import {
  parseAmountToMinor,
  parseNonNegativeAmountToMinor,
} from "../movement-form/amount";
import { FieldFrame } from "../obligations/field-frame";
import {
  createObligation,
  invalidateObligationFinance,
} from "../obligations/commands";
import type { CreateObligationRequest } from "../obligations/commands";
import { CreditCardVisual } from "./credit-card-visual";
import {
  isLoanAccountType,
  normalizeLoanText,
  normalizeRate,
  validCreditor,
  validLoanStartDate,
  validPaymentDay,
  validRate,
  validTerm,
} from "../loans/form";
import { loanActionError } from "../loans/errors";
import {
  isReceivableAccountType,
  normalizeReceivableText,
  validDebtor,
  validReceivableExpectedDate,
  validReceivableNote,
} from "../receivables/form";

export const accountTypes = [
  "CASH",
  "BANK",
  "OTHER_ASSET",
  "RECEIVABLE",
  "CREDIT_CARD",
  "OTHER_LIABILITY",
  "LOAN",
  "INFORMAL_DEBT",
] as const;

function validAmount(value: string) {
  return (
    /^[0-9]+(?:\.[0-9]{1,2})?$/.test(value) &&
    usdMinor(value) <= 100_000_000_000_000n
  );
}

const cardDayPattern = /^(?:[1-9]|[12][0-9]|3[01])$/;

function isCardDayField(field: string) {
  return (
    field === "statementDay" ||
    field === "dueDay" ||
    field === "creditCard.statementDay" ||
    field === "creditCard.paymentDueDay"
  );
}

export function AccountForm({
  spaceId,
  timeZone,
  currency,
  account,
  onSaved,
  submittingRef,
  retryWait,
  attempt: savedAttempt,
}: {
  spaceId: string;
  timeZone: string;
  currency?: string;
  account?: ApiSchemas["Account"];
  onSaved: () => void;
  submittingRef: RefObject<boolean>;
  retryWait: ReturnType<typeof useRetryWait>;
  attempt?: RefObject<{ fingerprint: string; key: string } | undefined>;
}) {
  const { t, locale } = useI18n();
  const client = useQueryClient();
  const cardDayHelpFieldId = useId();
  const cardDayHelpId = `${cardDayHelpFieldId}-hint`;
  const loanIdPrefix = useId();
  const loanFieldId = (field: string) => `${loanIdPrefix}-${field}`;
  const today = todayInTimeZone(timeZone);
  const displayCurrency = account?.currency ?? currency ?? "USD";
  const [type, setType] = useState<ApiSchemas["Account"]["type"]>(
    account?.type ?? "CASH",
  );
  const [name, setName] = useState(account?.name ?? "");
  const [balance, setBalance] = useState(account?.balance ?? "");
  const [creditLimit, setCreditLimit] = useState(
    account?.creditCard?.limit ?? "",
  );
  const [statementDay, setStatementDay] = useState(
    String(account?.creditCard?.statementDay ?? ""),
  );
  const [dueDay, setDueDay] = useState(
    String(account?.creditCard?.paymentDueDay ?? ""),
  );
  const [color, setColor] = useState<ApiSchemas["CardColor"]>(
    account?.creditCard?.color ?? "green",
  );
  const [loanCreditor, setLoanCreditor] = useState("");
  const [loanOriginal, setLoanOriginal] = useState("");
  const [loanRate, setLoanRate] = useState("");
  const [loanTerm, setLoanTerm] = useState("");
  const [loanInstallment, setLoanInstallment] = useState("");
  const [loanPaymentDay, setLoanPaymentDay] = useState("");
  const [loanStartDate, setLoanStartDate] = useState(today);
  const [loanFunding, setLoanFunding] = useState<"disbursement" | "existing">(
    "disbursement",
  );
  const [disbursementAccountId, setDisbursementAccountId] = useState("");
  const [receivableDebtor, setReceivableDebtor] = useState("");
  const [receivableOriginal, setReceivableOriginal] = useState("");
  const [receivableExpectedDate, setReceivableExpectedDate] = useState("");
  const [receivableNote, setReceivableNote] = useState("");
  const [receivableFunding, setReceivableFunding] = useState<
    "source" | "existing"
  >("source");
  const [receivableSourceAccountId, setReceivableSourceAccountId] =
    useState("");
  const [createLoanObligation, setCreateLoanObligation] = useState(
    type === "LOAN",
  );
  const [pendingObligation, setPendingObligation] = useState<{
    body: CreateObligationRequest;
    key: string;
    error?: Message;
  }>();
  const [obligationBusy, setObligationBusy] = useState(false);
  const [fields, setFields] = useState<string[]>([]);
  const localAttempt = useRef<{ fingerprint: string; key: string } | undefined>(
    undefined,
  );
  const attempt = savedAttempt ?? localAttempt;
  const [appliedOpening, setAppliedOpening] = useState<string>();
  const openingEditable = account?.openingBalanceEditable === true;
  const isLoanCreation = !account && isLoanAccountType(type);
  const isReceivableCreation = !account && isReceivableAccountType(type);
  const assetAccountsQuery = useAccounts(
    spaceId,
    "ACTIVE",
    (isLoanCreation && loanFunding === "disbursement") ||
      (isReceivableCreation && receivableFunding === "source"),
  );
  const assetAccounts = (assetAccountsQuery.data ?? []).filter(
    (item) =>
      item.status === "ACTIVE" &&
      item.class === "ASSET" &&
      !isReceivableAccountType(item.type),
  );
  const offerObligation =
    isLoanCreation &&
    parseAmountToMinor(loanInstallment.trim()).ok &&
    validPaymentDay(loanPaymentDay.trim()) !== undefined;

  const mutation = useMutation({
    mutationFn: async (input: {
      create: ApiSchemas["CreateAccountRequest"];
      patch: ApiSchemas["PatchAccountRequest"];
      correction?: string;
    }): Promise<ApiSchemas["Account"] | undefined> => {
      if (account) {
        const path = { spaceId, accountId: account.id };
        if (input.correction !== undefined) {
          const fingerprint = JSON.stringify([
            spaceId,
            account.id,
            usdMinor(input.correction).toString(),
          ]);
          if (attempt.current?.fingerprint !== fingerprint) {
            attempt.current = { fingerprint, key: crypto.randomUUID() };
          }
          await unwrap(
            await apiClient.POST(`${accountPath}/opening-balance-correction`, {
              params: {
                path,
                header: { "Idempotency-Key": attempt.current.key },
              },
              body: { openingBalance: input.correction },
            }),
          );
          setAppliedOpening(input.correction);
          attempt.current = undefined;
        }
        if (Object.keys(input.patch).length) {
          try {
            await unwrap(
              await apiClient.PATCH(accountPath, {
                params: { path },
                body: input.patch,
              }),
            );
          } catch (error) {
            if (input.correction !== undefined) {
              void invalidateSpaceFinance(client, spaceId);
            }
            throw error;
          }
        }
        return undefined;
      }
      const fingerprint = JSON.stringify(input.create);
      if (attempt.current?.fingerprint !== fingerprint) {
        attempt.current = { fingerprint, key: crypto.randomUUID() };
      }
      return unwrap(
        await apiClient.POST(accountsPath, {
          params: {
            path: { spaceId },
            header: { "Idempotency-Key": attempt.current.key },
          },
          body: input.create,
        }),
      );
    },
    onSuccess: async () => {
      attempt.current = undefined;
      await invalidateSpaceFinance(client, spaceId);
    },
    onError: (error) => {
      retryWait.block(error);
      if (error instanceof ApiError) {
        const serverFields = error.details.fields ?? [];
        setFields(
          serverFields.map((field) => {
            if (field.startsWith("loan.")) return field.slice("loan.".length);
            if (field.startsWith("receivable."))
              return field.slice("receivable.".length);
            return field;
          }),
        );
        if (error.code === "IDEMPOTENCY_KEY_REUSED")
          attempt.current = undefined;
      }
    },
  });

  async function runObligation(body: CreateObligationRequest, key: string) {
    if (obligationBusy || retryWait.blocked) return;
    retryWait.clear();
    setObligationBusy(true);
    setPendingObligation((previous) =>
      previous ? { ...previous, body, key, error: undefined } : previous,
    );
    try {
      await createObligation(spaceId, body, key);
      await invalidateObligationFinance(client, spaceId);
      setPendingObligation(undefined);
      onSaved();
    } catch (failure) {
      let nextKey = key;
      let message: Message = "loanServerError";
      if (failure instanceof ApiError) {
        if (
          failure.code === "IDEMPOTENCY_KEY_REUSED" ||
          failure.status === 400
        ) {
          nextKey = crypto.randomUUID();
        }
        if (failure.status === 429) {
          retryWait.block(failure);
          message = "rateLimited";
        } else if (
          failure.status === 503 ||
          failure.code === "TRANSIENT_CONFLICT"
        ) {
          message = "loanTransientError";
        } else if (failure.status >= 500) {
          message = "loanServerError";
        } else {
          message = loanActionError(failure);
        }
      } else {
        message = "loanNetworkError";
      }
      setPendingObligation({ body, key: nextKey, error: message });
    } finally {
      setObligationBusy(false);
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (
      submittingRef.current ||
      retryWait.blocked ||
      pendingObligation ||
      obligationBusy
    )
      return;
    retryWait.clear();
    mutation.reset();
    const form = event.currentTarget;
    const data = new FormData(form);
    const value = (key: string) => String(data.get(key) ?? "");
    const nameValue = value("name").trim().normalize("NFC");
    const openingBalance = value("openingBalance");
    const limit = value("creditLimit");
    const statement = value("statementDay");
    const due = value("dueDay");
    const invalid: string[] = [];
    if (
      !nameValue ||
      [...nameValue].length > 60 ||
      /[\p{C}\p{Zl}\p{Zp}]/u.test(nameValue)
    )
      invalid.push("name");
    if (isLoanCreation) {
      if (!validCreditor(loanCreditor)) invalid.push("creditor");
      if (!parseAmountToMinor(loanOriginal.trim()).ok)
        invalid.push("originalAmount");
      const rateRaw = loanRate.trim();
      if (rateRaw) {
        if (!validRate(rateRaw)) invalid.push("annualRate");
      } else if (type === "LOAN") {
        invalid.push("annualRate");
      }
      const termRaw = loanTerm.trim();
      if (termRaw) {
        if (validTerm(termRaw) === undefined) invalid.push("termMonths");
      } else if (type === "LOAN") {
        invalid.push("termMonths");
      }
      if (
        loanInstallment.trim() &&
        !parseAmountToMinor(loanInstallment.trim()).ok
      )
        invalid.push("installment");
      const dayRaw = loanPaymentDay.trim();
      if (dayRaw) {
        if (validPaymentDay(dayRaw) === undefined) invalid.push("paymentDay");
      } else if (type === "LOAN") {
        invalid.push("paymentDay");
      }
      if (!loanStartDate) {
        if (type === "LOAN") invalid.push("startDate");
      } else if (!validLoanStartDate(loanStartDate)) {
        invalid.push("startDate");
      } else if (loanFunding === "disbursement" && loanStartDate > today) {
        invalid.push("startDate");
      }
      if (loanFunding === "disbursement") {
        if (
          !disbursementAccountId ||
          !assetAccounts.some((item) => item.id === disbursementAccountId)
        )
          invalid.push("disbursementAccountId");
      } else if (!parseNonNegativeAmountToMinor(openingBalance.trim()).ok) {
        invalid.push("openingBalance");
      }
    } else if (isReceivableCreation) {
      if (!validDebtor(receivableDebtor)) invalid.push("debtor");
      const originalParsed = parseAmountToMinor(receivableOriginal.trim());
      if (!originalParsed.ok) invalid.push("originalAmount");
      if (
        receivableExpectedDate &&
        !validReceivableExpectedDate(receivableExpectedDate)
      )
        invalid.push("expectedDate");
      if (receivableNote.trim() && !validReceivableNote(receivableNote))
        invalid.push("note");
      if (receivableFunding === "source") {
        if (
          !receivableSourceAccountId ||
          !assetAccounts.some((item) => item.id === receivableSourceAccountId)
        )
          invalid.push("sourceAccountId");
      } else {
        const openingParsed = parseNonNegativeAmountToMinor(
          openingBalance.trim(),
        );
        if (
          !openingParsed.ok ||
          (originalParsed.ok && openingParsed.minor > originalParsed.minor)
        )
          invalid.push("openingBalance");
      }
    } else if ((!account || openingEditable) && !validAmount(openingBalance)) {
      invalid.push("openingBalance");
    }
    if (limit && !validAmount(limit)) invalid.push("creditLimit");
    for (const [key, day] of [
      ["statementDay", statement],
      ["dueDay", due],
    ] as const) {
      if (day && !cardDayPattern.test(day)) invalid.push(key);
    }
    setFields(invalid);
    if (invalid[0]) {
      (form.elements.namedItem(invalid[0]) as HTMLElement | null)?.focus();
      return;
    }
    const includeInOverview = data.has("includeInOverview");
    const card = type === "CREDIT_CARD";
    const patch: ApiSchemas["PatchAccountRequest"] = {};
    if (account) {
      if (nameValue !== account.name) patch.name = nameValue;
      if (includeInOverview !== account.includeInOverview) {
        patch.includeInOverview = includeInOverview;
      }
      if (card) {
        if (color !== (account.creditCard?.color ?? "green"))
          patch.cardColor = color;
        const previousLimit = account.creditCard?.limit ?? null;
        if (
          limit
            ? previousLimit === null ||
              usdMinor(previousLimit) !== usdMinor(limit)
            : previousLimit !== null
        ) {
          patch.creditLimit = limit || null;
        }
        if (statement !== String(account.creditCard?.statementDay ?? "")) {
          patch.statementDay = statement ? Number(statement) : null;
        }
        if (due !== String(account.creditCard?.paymentDueDay ?? "")) {
          patch.dueDay = due ? Number(due) : null;
        }
      }
    }
    const correction =
      account &&
      openingEditable &&
      usdMinor(openingBalance) !== usdMinor(appliedOpening ?? account.balance)
        ? openingBalance
        : undefined;

    const originalParsed = parseAmountToMinor(loanOriginal.trim());
    const installmentParsed = parseAmountToMinor(loanInstallment.trim());
    const paymentDayValue = validPaymentDay(loanPaymentDay.trim());
    const termValue = validTerm(loanTerm.trim());
    const receivableOriginalParsed = parseAmountToMinor(
      receivableOriginal.trim(),
    );
    const receivableOpeningParsed = parseNonNegativeAmountToMinor(
      openingBalance.trim(),
    );
    const openingCanonical = isLoanCreation
      ? loanFunding === "disbursement"
        ? "0"
        : (() => {
            const parsed = parseNonNegativeAmountToMinor(openingBalance.trim());
            return parsed.ok ? parsed.canonical : openingBalance.trim();
          })()
      : isReceivableCreation
        ? receivableFunding === "source"
          ? "0"
          : receivableOpeningParsed.ok
            ? receivableOpeningParsed.canonical
            : openingBalance.trim()
        : openingBalance;
    const receivable: ApiSchemas["ReceivableInput"] | undefined =
      isReceivableCreation
        ? {
            debtor: normalizeReceivableText(receivableDebtor),
            originalAmount: receivableOriginalParsed.ok
              ? receivableOriginalParsed.canonical
              : receivableOriginal.trim(),
            ...(receivableExpectedDate
              ? { expectedDate: receivableExpectedDate }
              : {}),
            ...(receivableNote.trim()
              ? { note: normalizeReceivableText(receivableNote) }
              : {}),
            ...(receivableFunding === "source"
              ? { sourceAccountId: receivableSourceAccountId }
              : {}),
          }
        : undefined;
    const loan: ApiSchemas["LoanInput"] | undefined = isLoanCreation
      ? {
          creditor: normalizeLoanText(loanCreditor),
          originalAmount: originalParsed.ok
            ? originalParsed.canonical
            : loanOriginal.trim(),
          ...(loanRate.trim()
            ? { annualRate: normalizeRate(loanRate.trim()) }
            : {}),
          ...(termValue !== undefined ? { termMonths: termValue } : {}),
          ...(installmentParsed.ok
            ? { installment: installmentParsed.canonical }
            : {}),
          ...(paymentDayValue !== undefined
            ? { paymentDay: paymentDayValue }
            : {}),
          ...(loanStartDate ? { startDate: loanStartDate } : {}),
          ...(loanFunding === "disbursement" ? { disbursementAccountId } : {}),
        }
      : undefined;
    const obligationBody: CreateObligationRequest | undefined =
      isLoanCreation &&
      createLoanObligation &&
      installmentParsed.ok &&
      paymentDayValue !== undefined
        ? {
            name: nameValue,
            expectedAmount: installmentParsed.canonical,
            categoryId: null,
            suggestedAccountId: null,
            loanAccountId: undefined,
            recurrence: {
              frequency: "MONTHLY",
              interval: 1,
              dayOfMonth: paymentDayValue,
            },
            startDate: today,
            endDate: null,
            status: "ACTIVE",
            reminderEnabled: false,
            reminderDays: null,
          }
        : undefined;

    submittingRef.current = true;
    try {
      const created = await mutation.mutateAsync({
        create: {
          name: nameValue,
          type,
          openingBalance: openingCanonical,
          includeInOverview,
          ...(card && {
            creditCard: {
              color: color === "green" ? undefined : color,
              limit: limit || undefined,
              statementDay: statement ? Number(statement) : undefined,
              paymentDueDay: due ? Number(due) : undefined,
            },
          }),
          ...(loan && { loan }),
          ...(receivable && { receivable }),
        },
        patch,
        correction,
      });
      if (created && obligationBody) {
        await runObligation(
          { ...obligationBody, loanAccountId: created.id },
          crypto.randomUUID(),
        );
      } else {
        onSaved();
      }
    } catch {
      // Error feedback is rendered from the mutation state.
    } finally {
      submittingRef.current = false;
    }
  }

  function fieldError(name: string, alias?: string) {
    if (!fields.some((field) => field === name || field === alias))
      return undefined;
    if (isCardDayField(name)) return t.cardDayInvalid;
    if (isLoanCreation) {
      if (name === "creditor") return t.loanCreditorInvalid;
      if (name === "originalAmount") return t.loanOriginalAmountInvalid;
      if (name === "annualRate") return t.loanAnnualRateInvalid;
      if (name === "termMonths") return t.loanTermMonthsInvalid;
      if (name === "installment") return t.loanInstallmentInvalid;
      if (name === "paymentDay") return t.loanPaymentDayInvalid;
      if (name === "startDate")
        return loanFunding === "disbursement" &&
          loanStartDate > today &&
          loanStartDate >= "1900-01-01"
          ? t.loanStartDateFuture
          : t.loanStartDateInvalid;
      if (name === "disbursementAccountId") return t.loanDisbursementRequired;
      if (name === "openingBalance") return t.loanOpeningInvalid;
    }
    if (isReceivableCreation) {
      if (name === "debtor") return t.receivableDebtorInvalid;
      if (name === "originalAmount") return t.receivableOriginalInvalid;
      if (name === "expectedDate") return t.receivableExpectedDateInvalid;
      if (name === "note") return t.receivableNoteInvalid;
      if (name === "sourceAccountId") return t.receivableSourceRequired;
      if (name === "openingBalance") return t.receivableOpeningInvalid;
    }
    return t.invalidInput;
  }

  function saveError() {
    if (!mutation.isError || retryWait.wait) return undefined;
    const code =
      mutation.error instanceof ApiError ? mutation.error.code : undefined;
    if (code === "OPENING_BALANCE_NOT_EDITABLE")
      return t.openingCorrectionConflict;
    if (code === "IDEMPOTENCY_KEY_REUSED") return t.accountRequestConflict;
    if (appliedOpening !== undefined) return t.openingCorrectionPartial;
    if (fields.length) {
      return fields.every(isCardDayField) ? undefined : t.invalidInput;
    }
    return t.genericError;
  }

  if (pendingObligation) {
    return (
      <>
        <Alert>
          {t.loanObligationFailed}
          {pendingObligation.error ? ` ${t[pendingObligation.error]}` : ""}
        </Alert>
        <RetryWait wait={retryWait.wait} />
        <Button
          variant="secondary"
          busy={obligationBusy}
          disabled={retryWait.blocked}
          onClick={() =>
            void runObligation(pendingObligation.body, pendingObligation.key)
          }
        >
          {t.loanRetryObligation}
        </Button>
      </>
    );
  }

  return (
    <form
      className="finance-form"
      noValidate
      onSubmit={(event) => void submit(event)}
    >
      <Field
        name="name"
        label={t.accountName}
        required
        value={name}
        onChange={(event) => setName(event.target.value)}
        error={fieldError("name")}
      />
      {!account && (
        <label>
          {t.accountType}
          <Select
            name="type"
            value={type}
            aria-invalid={!!fieldError("type")}
            onChange={(event) => {
              const selected = accountTypes.find(
                (option) => option === event.target.value,
              );
              if (selected) {
                setType(selected);
                if (selected === "LOAN") {
                  setCreateLoanObligation(true);
                  setLoanFunding("disbursement");
                } else if (selected === "INFORMAL_DEBT") {
                  setCreateLoanObligation(false);
                }
              }
            }}
          >
            {accountTypes.map((option) => (
              <option value={option} key={option}>
                {t[option]}
              </option>
            ))}
          </Select>
        </label>
      )}
      {isLoanCreation && (
        <fieldset className="payments-fieldset loan-form-section">
          <legend>{t.loanSection}</legend>
          <div className="loan-form-grid">
            <Field
              id={loanFieldId("creditor")}
              name="creditor"
              label={t.loanCreditor}
              autoComplete="off"
              maxLength={120}
              required
              value={loanCreditor}
              onChange={(event) => setLoanCreditor(event.target.value)}
              error={fieldError("creditor")}
            />
            <Field
              id={loanFieldId("originalAmount")}
              name="originalAmount"
              label={`${t.loanOriginalAmount} (${displayCurrency})`}
              inputMode="decimal"
              autoComplete="off"
              required
              value={loanOriginal}
              onChange={(event) => setLoanOriginal(event.target.value)}
              error={fieldError("originalAmount")}
            />
            <Field
              id={loanFieldId("annualRate")}
              name="annualRate"
              label={t.loanAnnualRate}
              inputMode="decimal"
              autoComplete="off"
              hint={t.loanAnnualRateHint}
              required={type === "LOAN"}
              value={loanRate}
              onChange={(event) => setLoanRate(event.target.value)}
              error={fieldError("annualRate")}
            />
            <Field
              id={loanFieldId("termMonths")}
              name="termMonths"
              label={t.loanTermMonths}
              inputMode="numeric"
              autoComplete="off"
              hint={t.loanTermMonthsHint}
              required={type === "LOAN"}
              value={loanTerm}
              onChange={(event) => setLoanTerm(event.target.value)}
              error={fieldError("termMonths")}
            />
            <Field
              id={loanFieldId("installment")}
              name="installment"
              label={`${t.loanInstallment} (${displayCurrency})`}
              inputMode="decimal"
              autoComplete="off"
              value={loanInstallment}
              onChange={(event) => setLoanInstallment(event.target.value)}
              error={fieldError("installment")}
            />
            <Field
              id={loanFieldId("paymentDay")}
              name="paymentDay"
              label={t.loanPaymentDay}
              inputMode="numeric"
              autoComplete="off"
              hint={t.loanPaymentDayHint}
              required={type === "LOAN"}
              value={loanPaymentDay}
              onChange={(event) => setLoanPaymentDay(event.target.value)}
              error={fieldError("paymentDay")}
            />
            <FieldFrame
              id={loanFieldId("startDate")}
              label={t.loanStartDate}
              error={fieldError("startDate")}
            >
              {({ describedBy, invalid }) => (
                <DateInput
                  id={loanFieldId("startDate")}
                  name="startDate"
                  min="1900-01-01"
                  max={loanFunding === "disbursement" ? today : undefined}
                  value={loanStartDate}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) => setLoanStartDate(event.target.value)}
                />
              )}
            </FieldFrame>
          </div>
          <fieldset className="loan-funding">
            <legend>{t.loanFundingTitle}</legend>
            <label className="finance-checkbox">
              <input
                type="radio"
                name="loanFunding"
                value="disbursement"
                checked={loanFunding === "disbursement"}
                onChange={() => setLoanFunding("disbursement")}
              />
              {t.loanFundingDisbursement}
            </label>
            <label className="finance-checkbox">
              <input
                type="radio"
                name="loanFunding"
                value="existing"
                checked={loanFunding === "existing"}
                onChange={() => setLoanFunding("existing")}
              />
              {t.loanFundingExisting}
            </label>
          </fieldset>
          {loanFunding === "disbursement" ? (
            <>
              <FieldFrame
                id={loanFieldId("disbursementAccountId")}
                label={t.loanDisbursementAccount}
                error={fieldError("disbursementAccountId")}
              >
                {({ describedBy, invalid }) => (
                  <Select
                    id={loanFieldId("disbursementAccountId")}
                    name="disbursementAccountId"
                    value={disbursementAccountId}
                    aria-invalid={invalid || undefined}
                    aria-describedby={describedBy}
                    onChange={(event) =>
                      setDisbursementAccountId(event.target.value)
                    }
                  >
                    <option value="">
                      {t.loanDisbursementAccountPlaceholder}
                    </option>
                    {assetAccounts.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.name}
                      </option>
                    ))}
                  </Select>
                )}
              </FieldFrame>
              <p className="loan-hint">{t.loanDisbursementHelp}</p>
            </>
          ) : (
            <>
              <Field
                id={loanFieldId("openingBalance")}
                name="openingBalance"
                inputMode="decimal"
                required
                label={`${t.loanOpeningBalance} (${displayCurrency})`}
                value={balance}
                onChange={(event) => setBalance(event.target.value)}
                error={fieldError("openingBalance")}
              />
              <p className="loan-hint">{t.loanExistingHelp}</p>
            </>
          )}
          {offerObligation && (
            <>
              <label className="finance-checkbox">
                <input
                  name="createLoanObligation"
                  type="checkbox"
                  checked={createLoanObligation}
                  onChange={(event) =>
                    setCreateLoanObligation(event.target.checked)
                  }
                />
                {t.loanCreateObligation}
              </label>
              <p className="loan-hint">{t.loanCreateObligationHelp}</p>
            </>
          )}
        </fieldset>
      )}
      {isReceivableCreation && (
        <fieldset className="payments-fieldset loan-form-section">
          <legend>{t.receivableSection}</legend>
          <div className="loan-form-grid">
            <Field
              id={loanFieldId("debtor")}
              name="debtor"
              label={t.receivableDebtor}
              autoComplete="off"
              maxLength={120}
              required
              value={receivableDebtor}
              onChange={(event) => setReceivableDebtor(event.target.value)}
              error={fieldError("debtor")}
            />
            <Field
              id={loanFieldId("originalAmount")}
              name="originalAmount"
              label={`${t.receivableOriginalAmount} (${displayCurrency})`}
              inputMode="decimal"
              autoComplete="off"
              required
              value={receivableOriginal}
              onChange={(event) => setReceivableOriginal(event.target.value)}
              error={fieldError("originalAmount")}
            />
            <FieldFrame
              id={loanFieldId("expectedDate")}
              label={t.receivableExpectedDate}
              error={fieldError("expectedDate")}
            >
              {({ describedBy, invalid }) => (
                <DateInput
                  id={loanFieldId("expectedDate")}
                  name="expectedDate"
                  min="1900-01-01"
                  max="9999-12-31"
                  value={receivableExpectedDate}
                  aria-invalid={invalid || undefined}
                  aria-describedby={describedBy}
                  onChange={(event) =>
                    setReceivableExpectedDate(event.target.value)
                  }
                />
              )}
            </FieldFrame>
            <Field
              id={loanFieldId("note")}
              name="note"
              label={t.receivableNote}
              autoComplete="off"
              maxLength={500}
              value={receivableNote}
              onChange={(event) => setReceivableNote(event.target.value)}
              error={fieldError("note")}
            />
          </div>
          <fieldset className="loan-funding">
            <legend>{t.receivableFundingTitle}</legend>
            <label className="finance-checkbox">
              <input
                type="radio"
                name="receivableFunding"
                value="source"
                checked={receivableFunding === "source"}
                onChange={() => setReceivableFunding("source")}
              />
              {t.receivableFundingSource}
            </label>
            <label className="finance-checkbox">
              <input
                type="radio"
                name="receivableFunding"
                value="existing"
                checked={receivableFunding === "existing"}
                onChange={() => setReceivableFunding("existing")}
              />
              {t.receivableFundingExisting}
            </label>
          </fieldset>
          {receivableFunding === "source" ? (
            <>
              <FieldFrame
                id={loanFieldId("sourceAccountId")}
                label={t.receivableSourceAccount}
                error={fieldError("sourceAccountId")}
              >
                {({ describedBy, invalid }) => (
                  <Select
                    id={loanFieldId("sourceAccountId")}
                    name="sourceAccountId"
                    value={receivableSourceAccountId}
                    aria-invalid={invalid || undefined}
                    aria-describedby={describedBy}
                    onChange={(event) =>
                      setReceivableSourceAccountId(event.target.value)
                    }
                  >
                    <option value="">
                      {t.receivableSourceAccountPlaceholder}
                    </option>
                    {assetAccounts.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.name}
                      </option>
                    ))}
                  </Select>
                )}
              </FieldFrame>
              <p className="loan-hint">{t.receivableFundingSourceHelp}</p>
            </>
          ) : (
            <>
              <Field
                id={loanFieldId("openingBalance")}
                name="openingBalance"
                inputMode="decimal"
                required
                label={`${t.receivableOpeningBalance} (${displayCurrency})`}
                value={balance}
                onChange={(event) => setBalance(event.target.value)}
                error={fieldError("openingBalance")}
              />
              <p className="loan-hint">{t.receivableFundingExistingHelp}</p>
            </>
          )}
        </fieldset>
      )}
      {!isLoanCreation &&
        !isReceivableCreation &&
        (!account || openingEditable) && (
          <Field
            name="openingBalance"
            required
            inputMode="decimal"
            label={t.openingBalance}
            value={balance}
            onChange={(event) => setBalance(event.target.value)}
            error={fieldError("openingBalance")}
          />
        )}
      {account && !openingEditable && (
        <p>
          {account.status === "ARCHIVED"
            ? t.openingArchivedHelp
            : t.openingMovementsHelp}
        </p>
      )}
      {type === "CREDIT_CARD" && (
        <>
          <Field
            name="creditLimit"
            label={t.creditLimit}
            inputMode="decimal"
            value={creditLimit}
            onChange={(event) => setCreditLimit(event.target.value)}
            error={fieldError("creditLimit", "creditCard.limit")}
          />
          <Field
            name="statementDay"
            label={t.statementDay}
            inputMode="numeric"
            value={statementDay}
            onChange={(event) => setStatementDay(event.target.value)}
            error={fieldError("statementDay", "creditCard.statementDay")}
            aria-describedby={cardDayHelpId}
          />
          <Field
            id={cardDayHelpFieldId}
            name="dueDay"
            label={t.dueDay}
            inputMode="numeric"
            hint={t.cardDayHelp}
            value={dueDay}
            onChange={(event) => setDueDay(event.target.value)}
            error={fieldError("dueDay", "creditCard.paymentDueDay")}
          />
          <SkinPicker
            name="cardColor"
            label={t.cardColor}
            locale={locale}
            value={color}
            onChange={(selected) => setColor(selected ?? "green")}
            error={fieldError("cardColor", "creditCard.color")}
          />
          <CreditCardVisual
            name={name.trim()}
            currency={displayCurrency}
            color={color}
            debt={
              validAmount(balance) || (account && !openingEditable)
                ? usdMinor(balance)
                : null
            }
            limit={
              creditLimit && validAmount(creditLimit)
                ? usdMinor(creditLimit)
                : null
            }
            statementDay={
              cardDayPattern.test(statementDay) ? Number(statementDay) : null
            }
            paymentDueDay={cardDayPattern.test(dueDay) ? Number(dueDay) : null}
          />
        </>
      )}
      <label className="finance-checkbox">
        <input
          name="includeInOverview"
          type="checkbox"
          defaultChecked={account?.includeInOverview ?? true}
        />
        {t.includeOverview}
      </label>
      <Alert>{saveError()}</Alert>
      <RetryWait wait={retryWait.wait} />
      <FinanceDialogActions>
        <Button
          type="submit"
          busy={mutation.isPending || obligationBusy}
          disabled={retryWait.blocked}
        >
          {account ? t.save : t.createAccount}
        </Button>
      </FinanceDialogActions>
    </form>
  );
}
