import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import {
  type DialogHandle,
  Alert,
  Button,
  DateInput,
  Field,
} from "@amuniva/ui";
import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import type { Receivable } from "../../lib/queries/receivables";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import { parseAmountToMinor } from "../../lib/money";
import { FieldFrame } from "../obligations";
import {
  invalidateReceivableFinance,
  updateReceivable,
} from "../../lib/commands/receivables";
import { receivableActionError } from "./errors";
import {
  normalizeReceivableText,
  validDebtor,
  validReceivableExpectedDate,
  validReceivableNote,
} from "./form";

type FieldName = "debtor" | "originalAmount" | "expectedDate" | "note";
type FieldErrors = Partial<Record<FieldName, Message>>;

const FIELD_ORDER: readonly FieldName[] = [
  "debtor",
  "originalAmount",
  "expectedDate",
  "note",
];

export function ReceivableEditDialog({
  spaceId,
  receivable,
  onClose,
  onDone,
}: {
  spaceId: string;
  receivable: Receivable;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const baseId = useId();
  const retryWait = useRetryWait();
  const [values, setValues] = useState({
    debtor: receivable.debtor,
    originalAmount: receivable.originalAmount,
    expectedDate: receivable.expectedDate ?? "",
    note: receivable.note ?? "",
  });
  const [errors, setErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<{
    message: Message;
    retryable: boolean;
  }>();
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const pendingFocus = useRef<string | null>(null);

  useEffect(() => {
    const field = pendingFocus.current;
    if (!field) return;
    pendingFocus.current = null;
    document.getElementById(`${baseId}-${field}`)?.focus();
  }, [errors, busy, baseId]);

  function update(field: keyof typeof values, value: string) {
    if (inFlight.current || values[field] === value) return;
    setValues((previous) => ({ ...previous, [field]: value }));
    setErrors((previous) => {
      const next = { ...previous };
      delete next[field as FieldName];
      return next;
    });
    setFormError(undefined);
  }

  function focusFirst(current: FieldErrors) {
    const first = FIELD_ORDER.find((field) => current[field]);
    if (first) pendingFocus.current = first;
  }

  function validate():
    | { ok: true; body: ApiSchemas["PatchReceivableRequest"] }
    | { ok: false; errors: FieldErrors } {
    const next: FieldErrors = {};
    const body: ApiSchemas["PatchReceivableRequest"] = {};
    const debtor = normalizeReceivableText(values.debtor);
    if (!validDebtor(values.debtor)) {
      next.debtor = "receivableDebtorInvalid";
    } else if (debtor !== receivable.debtor) {
      body.debtor = debtor;
    }
    const original = parseAmountToMinor(values.originalAmount.trim());
    if (!original.ok) {
      next.originalAmount = "receivableOriginalInvalid";
    } else {
      const current = parseAmountToMinor(receivable.originalAmount);
      if (!current.ok || current.canonical !== original.canonical) {
        body.originalAmount = original.canonical;
      }
    }
    const expectedRaw = values.expectedDate.trim();
    if (!expectedRaw) {
      if (receivable.expectedDate !== null) body.expectedDate = null;
    } else if (!validReceivableExpectedDate(expectedRaw)) {
      next.expectedDate = "receivableExpectedDateInvalid";
    } else if (expectedRaw !== receivable.expectedDate) {
      body.expectedDate = expectedRaw;
    }
    const noteRaw = values.note.trim();
    if (!noteRaw) {
      if (receivable.note !== null) body.note = null;
    } else if (!validReceivableNote(values.note)) {
      next.note = "receivableNoteInvalid";
    } else {
      const note = normalizeReceivableText(values.note);
      if (note !== receivable.note) body.note = note;
    }
    if (Object.keys(next).length > 0) return { ok: false, errors: next };
    return { ok: true, body };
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
    if (Object.keys(result.body).length === 0) {
      dialogRef.current?.close(() => onDone("receivableEditSaved"));
      return;
    }
    inFlight.current = true;
    setBusy(true);
    setErrors({});
    setFormError(undefined);
    try {
      await updateReceivable(spaceId, receivable.accountId, result.body);
      await invalidateReceivableFinance(queryClient, spaceId);
      dialogRef.current?.close(() => onDone("receivableEditSaved"));
    } catch (failure) {
      if (failure instanceof ApiError) {
        if (failure.status === 400 && failure.code === "VALIDATION_FAILED") {
          const mapped: FieldErrors = {};
          const fields = failure.details.fields;
          if (Array.isArray(fields)) {
            for (const field of fields) {
              if (field === "debtor") mapped.debtor = "receivableDebtorInvalid";
              if (field === "originalAmount")
                mapped.originalAmount = "receivableOriginalInvalid";
              if (field === "expectedDate")
                mapped.expectedDate = "receivableExpectedDateInvalid";
              if (field === "note") mapped.note = "receivableNoteInvalid";
            }
          }
          setErrors(mapped);
          setFormError({ message: "invalidInput", retryable: false });
          focusFirst(mapped);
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

  const dialogTitle = t.receivableEditTitle;

  return (
    <FinanceDialog
      ref={dialogRef}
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
          <Field
            id={`${baseId}-debtor`}
            label={t.receivableDebtor}
            autoComplete="off"
            maxLength={120}
            value={values.debtor}
            error={errors.debtor ? t[errors.debtor] : undefined}
            onChange={(event) => update("debtor", event.target.value)}
          />
          <Field
            id={`${baseId}-originalAmount`}
            label={`${t.receivableOriginalAmount} (${receivable.currency})`}
            inputMode="decimal"
            autoComplete="off"
            value={values.originalAmount}
            error={errors.originalAmount ? t[errors.originalAmount] : undefined}
            onChange={(event) => update("originalAmount", event.target.value)}
          />
          <FieldFrame
            id={`${baseId}-expectedDate`}
            label={t.receivableExpectedDate}
            error={errors.expectedDate ? t[errors.expectedDate] : undefined}
          >
            {({ describedBy, invalid }) => (
              <DateInput
                id={`${baseId}-expectedDate`}
                min="1900-01-01"
                max="9999-12-31"
                value={values.expectedDate}
                aria-invalid={invalid || undefined}
                aria-describedby={describedBy}
                onChange={(event) => update("expectedDate", event.target.value)}
              />
            )}
          </FieldFrame>
          <Field
            id={`${baseId}-note`}
            label={t.receivableNote}
            autoComplete="off"
            maxLength={500}
            value={values.note}
            error={errors.note ? t[errors.note] : undefined}
            onChange={(event) => update("note", event.target.value)}
          />
        </fieldset>
        <FinanceDialogActions>
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t.save}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
