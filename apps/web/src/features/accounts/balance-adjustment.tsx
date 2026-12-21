import { useWriteMutation } from "../../lib/use-write-mutation";
import type { useSubmission } from "../../lib/use-write-mutation";
import { personalWrite } from "../../lib/idempotent-write";
import { FinanceDialogActions } from "../finance";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { Alert, Button, DateInput, Field } from "@amuniva/ui";
import { useId, useState } from "react";
import type { FormEvent } from "react";
import { usdMinor } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { RetryWait } from "../../lib/retry-wait";
import type { useRetryWait } from "../../lib/retry-wait";
import {
  MIN_EFFECTIVE_DATE,
  todayInTimeZone,
  validateEffectiveDate,
} from "../../lib/effective-date";

export function BalanceAdjustmentForm({
  account,
  spaceId,
  timeZone,
  submission,
  wait,
  onSaved,
}: {
  account: ApiSchemas["Account"];
  spaceId: string;
  timeZone: string;
  submission: ReturnType<typeof useSubmission>;
  wait: ReturnType<typeof useRetryWait>;
  onSaved: () => void;
}) {
  const { locale, t } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const client = useQueryClient();
  const [actual, setActual] = useState("");
  const [date, setDate] = useState(() => todayInTimeZone(timeZone));
  const [note, setNote] = useState("");
  const previewId = useId();
  const today = todayInTimeZone(timeZone);
  const current = usdMinor(account.balance);
  const decimal = actual.trim().replace(",", ".");
  const actualMinor = /^-?[0-9]+(?:\.[0-9]{1,2})?$/.test(decimal)
    ? usdMinor(decimal)
    : undefined;
  const difference =
    actualMinor === undefined ? undefined : actualMinor - current;
  const balanceFloorInvalid =
    (account.type === "CASH" || account.type === "RECEIVABLE") &&
    actualMinor !== undefined &&
    actualMinor < 0n;
  const balanceFloorMessage =
    account.type === "RECEIVABLE"
      ? t.adjustmentReceivableInvalid
      : t.adjustmentCashInvalid;
  const amountInvalid =
    actualMinor === undefined ||
    actualMinor < -(2n ** 63n) ||
    actualMinor >= 2n ** 63n ||
    (difference !== undefined &&
      (difference > 100_000_000_000_000n ||
        difference < -100_000_000_000_000n));
  const dateInvalid = !!date && validateEffectiveDate(date, today) !== null;

  const mutation = useWriteMutation({
    mutationFn: async (body: ApiSchemas["BalanceAdjustmentRequest"]) => {
      return personalWrite(
        client,
        spaceId,
        `balance-adjustment:${account.id}`,
        { ...body, actualBalance: usdMinor(body.actualBalance).toString() },
        async (key) =>
          unwrap(
            await apiClient.POST(
              "/api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment",
              {
                body,
                params: {
                  path: { spaceId, accountId: account.id },
                  header: { "Idempotency-Key": key },
                },
              },
            ),
          ),
      );
    },
    onError: (error) => {
      wait.block(error);
      if (error instanceof ApiError && error.status === 409) {
        void invalidateSpaceFinance(client, spaceId);
      }
    },
    onSuccess: async () => {
      await invalidateSpaceFinance(client, spaceId);
      onSaved();
    },
    onSettled: submission.finish,
  });

  const blocked =
    submission.busy ||
    wait.blocked ||
    account.status !== "ACTIVE" ||
    account.openingBalanceEditable ||
    amountInvalid ||
    balanceFloorInvalid ||
    dateInvalid ||
    difference === 0n;

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (blocked || !submission.begin()) return;
    wait.clear();
    mutation.mutate({
      actualBalance: decimal,
      ...(date && { effectiveDate: date }),
      ...(note.trim() && { note: note.trim().normalize("NFC") }),
    });
  }

  const code =
    mutation.error instanceof ApiError ? mutation.error.code : undefined;
  const error =
    code === "ACCOUNT_ARCHIVED"
      ? t.adjustmentArchived
      : code === "BALANCE_UNCHANGED"
        ? t.adjustmentUnchanged
        : code === "BALANCE_ADJUSTMENT_UNAVAILABLE"
          ? t.adjustmentUnavailable
          : code === "IDEMPOTENCY_KEY_REUSED"
            ? t.accountRequestConflict
            : code === "INSUFFICIENT_CASH"
              ? t.adjustmentCashInvalid
              : code === "RECEIVABLE_OVERPAYMENT"
                ? t.adjustmentReceivableInvalid
                : t.genericError;
  return (
    <form className="finance-form" onSubmit={submit}>
      <p>
        {t.adjustmentCurrent}{" "}
        <strong>
          {renderMoney(current.toString(), locale, account.currency)}
        </strong>
      </p>
      <Field
        label={
          account.class === "LIABILITY" ? t.adjustmentDebt : t.adjustmentActual
        }
        hint={account.class === "LIABILITY" ? t.adjustmentDebtHint : undefined}
        error={
          balanceFloorInvalid
            ? balanceFloorMessage
            : actual && amountInvalid
              ? t.adjustmentInvalid
              : undefined
        }
        name="actualBalance"
        inputMode="decimal"
        autoComplete="off"
        value={actual}
        onChange={(event) => setActual(event.target.value)}
        aria-describedby={previewId}
        required
      />
      <p
        id={previewId}
        className="balance-adjustment-preview"
        role="status"
        aria-atomic="true"
      >
        {!amountInvalid &&
          !balanceFloorInvalid &&
          difference !== undefined &&
          (difference === 0n ? (
            t.adjustmentUnchanged
          ) : (
            <>
              {t.adjustmentPreview}{" "}
              <strong>
                {renderMoney(
                  difference.toString(),
                  locale,
                  account.currency,
                  true,
                )}
              </strong>
            </>
          ))}
      </p>
      <label>
        {t.adjustmentDate}
        <DateInput
          name="effectiveDate"
          min={MIN_EFFECTIVE_DATE}
          max={today}
          value={date}
          onChange={(event) => setDate(event.target.value)}
        />
      </label>
      <Field
        label={t.adjustmentNote}
        name="note"
        value={note}
        maxLength={500}
        onChange={(event) => setNote(event.target.value)}
      />
      <Alert>{mutation.isError && !wait.wait ? error : undefined}</Alert>
      <RetryWait wait={wait.wait} />
      <FinanceDialogActions>
        <Button type="submit" busy={submission.busy} disabled={blocked}>
          {t.adjustBalance}
        </Button>
      </FinanceDialogActions>
    </form>
  );
}
