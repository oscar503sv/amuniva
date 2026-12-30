import {
  Alert,
  Button,
  DateInput,
  Field,
  type DialogHandle,
} from "@amuniva/ui";
import { useId, useRef, useState } from "react";
import { eventLabels } from "../../lib/catalogs/events";
import { useI18n } from "../../lib/i18n";
import { parseAmountToMinor } from "../../lib/money";
import { PlusLink } from "../../lib/plus-link";
import { useMoneyFormat } from "../../lib/privacy";
import type { EventBudget } from "../../lib/queries/events";
import { RetryWait } from "../../lib/retry-wait";
import type { useEventWrite } from "../../lib/use-event-write";
import { FinanceDialog, FinanceDialogActions } from "../finance";

export type Write = ReturnType<typeof useEventWrite>;
export type Edit =
  { kind: "create" } | { kind: "update" | "delete"; event: EventBudget };

export function Feedback({ write }: { write: Write }) {
  return (
    <>
      <Alert>{write.message}</Alert>
      {write.limitReached && <PlusLink />}
      <RetryWait wait={write.wait} />
    </>
  );
}

export function Editor({
  edit,
  write,
  onClose,
  afterSave,
}: {
  edit: Edit;
  write: Write;
  onClose: () => void;
  afterSave: (id?: string) => void;
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const { hidden } = useMoneyFormat();
  const dialog = useRef<DialogHandle>(null);
  const event = edit.kind === "create" ? undefined : edit.event;
  const [target, setTarget] = useState(hidden ? "" : (event?.target ?? ""));
  const [invalid, setInvalid] = useState(false);
  const [start, setStart] = useState(event?.startDate ?? "");
  const id = useId();
  const title =
    edit.kind === "delete" ? t.budgetDelete : event ? l.edit : t.budgetCreate;
  const confirm = edit.kind === "delete";
  const done = (item?: EventBudget) =>
    dialog.current?.close(() => afterSave(item?.id));
  return (
    <FinanceDialog
      title={title}
      ref={dialog}
      closeDisabled={write.isPending}
      onClose={onClose}
      focusKey={title}
    >
      <form
        className="finance-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (write.isPending || write.blocked || write.conflict) return;
          if (edit.kind === "delete") {
            write.mutate(
              { kind: "delete", event: edit.event },
              { onSuccess: () => done() },
            );
            return;
          }
          const data = new FormData(e.currentTarget);
          const amount = parseAmountToMinor(
            (hidden && event && !target ? event.target : target).trim(),
          );
          if (!amount.ok) {
            setInvalid(true);
            e.currentTarget
              .querySelector<HTMLInputElement>('[name="target"]')
              ?.focus();
            return;
          }
          const body = {
            name: String(data.get("name")).trim(),
            startDate: start,
            endDate: String(data.get("endDate")),
            target: amount.canonical,
          };
          write.mutate(
            event
              ? {
                  kind: "update",
                  event,
                  body: { ...body, status: event.status },
                }
              : { kind: "create", body },
            { onSuccess: done },
          );
        }}
      >
        {confirm ? (
          <>
            <strong>{event?.name}</strong>
            <p>{l.confirm}</p>
          </>
        ) : (
          <>
            <Field
              label={l.name}
              name="name"
              required
              maxLength={60}
              pattern=".*\S.*"
              defaultValue={event?.name}
            />
            <div className="ui-field">
              <label htmlFor={id + "start"}>{l.start}</label>
              <DateInput
                id={id + "start"}
                required
                min="1900-01-01"
                max="9999-12-31"
                value={start}
                onChange={(e) => setStart(e.target.value)}
              />
            </div>
            <div className="ui-field">
              <label htmlFor={id + "end"}>{l.end}</label>
              <DateInput
                id={id + "end"}
                name="endDate"
                required
                min={start || "1900-01-01"}
                max="9999-12-31"
                defaultValue={event?.endDate}
              />
            </div>
            <p className="budget-hint">{l.dates}</p>
            <Field
              label={`${l.target} (${t.usdCurrency})`}
              placeholder="$0.00"
              name="target"
              inputMode="decimal"
              required={!hidden || !event}
              hint={hidden && event ? t.budgetReplace : undefined}
              value={target}
              error={invalid ? t.budgetInvalidAmount : undefined}
              onChange={(e) => {
                setTarget(e.target.value);
                setInvalid(false);
              }}
            />
          </>
        )}
        <Feedback write={write} />
        <FinanceDialogActions>
          <Button
            type="submit"
            variant={confirm ? "danger" : "primary"}
            busy={write.isPending}
            disabled={write.blocked || write.conflict}
          >
            {edit.kind === "update" ? t.save : title}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
