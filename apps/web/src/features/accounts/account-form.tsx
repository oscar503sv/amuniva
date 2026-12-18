import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { RetryWait } from "../../lib/retry-wait";
import type { useRetryWait } from "../../lib/retry-wait";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Alert, Button, Field } from "@amuniva/ui";
import { useRef, useState } from "react";
import type { RefObject, FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import { usdMinor } from "../../lib/format";
import { accountPath, accountsPath } from "../../lib/queries/accounts";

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
  const { t } = useI18n();
  const client = useQueryClient();
  const [type, setType] = useState<ApiSchemas["Account"]["type"]>(
    account?.type ?? "CASH",
  );
  const [fields, setFields] = useState<string[]>([]);
  const localAttempt = useRef<{ fingerprint: string; key: string } | undefined>(
    undefined,
  );
  const attempt = savedAttempt ?? localAttempt;
  const mutation = useMutation({
    mutationFn: async (input: {
      create: ApiSchemas["CreateAccountRequest"];
      patch: ApiSchemas["PatchAccountRequest"];
    }) => {
      if (account)
        return unwrap(
          await apiClient.PATCH(accountPath, {
            params: { path: { spaceId, accountId: account.id } },
            body: input.patch,
          }),
        );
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
      if (error instanceof ApiError) setFields(error.details.fields ?? []);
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
    if (!account && !validAmount(openingBalance))
      invalid.push("openingBalance");
    if (limit && !validAmount(limit)) invalid.push("creditLimit");
    for (const [key, day] of [
      ["statementDay", statement],
      ["dueDay", due],
    ] as const) {
      if (day && !/^(?:[1-9]|1[0-9]|2[0-8])$/.test(day)) invalid.push(key);
    }
    setFields(invalid);
    if (invalid[0]) {
      (form.elements.namedItem(invalid[0]) as HTMLElement | null)?.focus();
      return;
    }
    const includeInOverview = data.has("includeInOverview");
    const card = type === "CREDIT_CARD";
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
                limit: limit || undefined,
                statementDay: statement ? Number(statement) : undefined,
                paymentDueDay: due ? Number(due) : undefined,
              },
            }),
          },
          patch: {
            name,
            includeInOverview,
            ...(card && {
              creditLimit: limit || null,
              statementDay: statement ? Number(statement) : null,
              dueDay: due ? Number(due) : null,
            }),
          },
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
    return fields.some((field) => field === name || field === alias)
      ? t.invalidInput
      : undefined;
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
        defaultValue={account?.name}
        error={fieldError("name")}
      />
      {!account && (
        <>
          <label>
            {t.accountType}
            <select
              className="ui-control"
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
            </select>
          </label>
          <Field
            name="openingBalance"
            required
            inputMode="decimal"
            label={t.openingBalance}
            error={fieldError("openingBalance")}
          />
        </>
      )}
      {type === "CREDIT_CARD" && (
        <>
          <Field
            name="creditLimit"
            label={t.creditLimit}
            inputMode="decimal"
            defaultValue={account?.creditCard?.limit ?? ""}
            error={fieldError("creditLimit", "creditCard.limit")}
          />
          <Field
            name="statementDay"
            label={t.statementDay}
            inputMode="numeric"
            defaultValue={account?.creditCard?.statementDay ?? ""}
            error={fieldError("statementDay", "creditCard.statementDay")}
          />
          <Field
            name="dueDay"
            label={t.dueDay}
            inputMode="numeric"
            defaultValue={account?.creditCard?.paymentDueDay ?? ""}
            error={fieldError("dueDay", "creditCard.paymentDueDay")}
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
      <Alert>
        {mutation.isError && !retryWait.wait
          ? fields.length
            ? t.invalidInput
            : t.genericError
          : undefined}
      </Alert>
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
