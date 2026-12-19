import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { RetryWait } from "../../lib/retry-wait";
import type { useRetryWait } from "../../lib/retry-wait";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Alert, Button, Field, Select, SkinPicker } from "@amuniva/ui";
import { useId, useRef, useState } from "react";
import type { RefObject, FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import { usdMinor } from "../../lib/format";
import { accountPath, accountsPath } from "../../lib/queries/accounts";

import { CreditCardVisual } from "./credit-card-visual";

export const accountTypes = [
  "CASH",
  "BANK",
  "OTHER_ASSET",
  "CREDIT_CARD",
  "OTHER_LIABILITY",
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
  account,
  onSaved,
  submittingRef,
  retryWait,
  attempt: savedAttempt,
}: {
  spaceId: string;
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
  const [fields, setFields] = useState<string[]>([]);
  const localAttempt = useRef<{ fingerprint: string; key: string } | undefined>(
    undefined,
  );
  const attempt = savedAttempt ?? localAttempt;
  const [appliedOpening, setAppliedOpening] = useState<string>();
  const openingEditable = account?.openingBalanceEditable === true;
  const mutation = useMutation({
    mutationFn: async (input: {
      create: ApiSchemas["CreateAccountRequest"];
      patch: ApiSchemas["PatchAccountRequest"];
      correction?: string;
    }) => {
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
              void client.invalidateQueries({ queryKey: ["finance", spaceId] });
            }
            throw error;
          }
        }
        return;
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
      await client.invalidateQueries({ queryKey: ["finance", spaceId] });
    },
    onError: (error) => {
      retryWait.block(error);
      if (error instanceof ApiError) {
        setFields(error.details.fields ?? []);
        if (error.code === "IDEMPOTENCY_KEY_REUSED")
          attempt.current = undefined;
      }
    },
  });

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submittingRef.current || retryWait.blocked) return;
    retryWait.clear();
    mutation.reset();
    const form = event.currentTarget;
    const data = new FormData(form);
    const value = (key: string) => String(data.get(key) ?? "");
    const name = value("name").trim().normalize("NFC");
    const openingBalance = value("openingBalance");
    const limit = value("creditLimit");
    const statement = value("statementDay");
    const due = value("dueDay");
    const invalid: string[] = [];
    if (!name || [...name].length > 60 || /[\p{C}\p{Zl}\p{Zp}]/u.test(name))
      invalid.push("name");
    if ((!account || openingEditable) && !validAmount(openingBalance))
      invalid.push("openingBalance");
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
      if (name !== account.name) patch.name = name;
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
    submittingRef.current = true;
    try {
      await mutation.mutateAsync(
        {
          create: {
            name,
            type,
            openingBalance,
            includeInOverview,
            ...(card && {
              creditCard: {
                color: color === "green" ? undefined : color,
                limit: limit || undefined,
                statementDay: statement ? Number(statement) : undefined,
                paymentDueDay: due ? Number(due) : undefined,
              },
            }),
          },
          patch,
          correction,
        },
        { onSuccess: onSaved },
      );
    } catch {
      // Error feedback is rendered from the mutation state.
    } finally {
      submittingRef.current = false;
    }
  }

  function fieldError(name: string, alias?: string) {
    if (!fields.some((field) => field === name || field === alias))
      return undefined;
    return isCardDayField(name) ? t.cardDayInvalid : t.invalidInput;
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
              if (selected) setType(selected);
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
      {(!account || openingEditable) && (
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
            currency={account?.currency ?? "USD"}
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
      <Button
        type="submit"
        busy={mutation.isPending}
        disabled={retryWait.blocked}
      >
        {account ? t.save : t.createAccount}
      </Button>
    </form>
  );
}
