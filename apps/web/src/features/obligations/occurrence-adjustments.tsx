import { type DialogHandle, Alert, Button } from "@amuniva/ui";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { PaymentIdentity } from "./payment-identity";
import { ApiError, type ApiSchemas } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { usePrivateAmount } from "../../layout/private-amount-field";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import type { ObligationOccurrence } from "../../lib/queries/obligations";
import { RetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import { parseAmountToMinor } from "../../lib/money";
import {
  adjustOccurrence,
  unlinkOccurrence,
  invalidateObligationFinance,
  obligationError,
} from "../../lib/commands/obligations";
import { formatCivilDate } from "../../lib/obligation-dates";
import { FieldFrame } from "./field-frame";
import { amountErrorMessage, useMutationError } from "./payment-errors";

export function AdjustOccurrenceDialog({
  spaceId,
  occurrence,
  account,
  onClose,
  onDone,
}: {
  spaceId: string;
  occurrence: ObligationOccurrence;
  account?: ApiSchemas["Account"];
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
  const amountInput = usePrivateAmount({
    value: amount,
    onChange: (event) => {
      setAmount(event.target.value);
      if (fieldError) setFieldError(undefined);
      setError(undefined);
    },
  });
  const inputRef = useRef<HTMLInputElement>(null);

  const mutation = useWriteMutation({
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
        className="finance-form planning-form"
        noValidate
        onSubmit={(event) => void submit(event)}
      >
        <PaymentIdentity account={account} />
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
              {...amountInput}
              inputMode="decimal"
              autoComplete="off"
              disabled={busy}
              aria-invalid={invalid || undefined}
              aria-describedby={describedBy}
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
  account,
  obligationName,
  onClose,
  onDone,
}: {
  spaceId: string;
  occurrence: ObligationOccurrence;
  account?: ApiSchemas["Account"];
  obligationName: string;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const queryClient = useQueryClient();
  const { retryWait, error, setError } = useMutationError();
  const [busy, setBusy] = useState(false);

  const mutation = useWriteMutation({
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
      <div className="payments-dialog-target planning-form">
        <PaymentIdentity account={account} name={obligationName} />
        <time dateTime={occurrence.dueDate}>
          {formatCivilDate(occurrence.dueDate, locale)}
        </time>
      </div>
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
