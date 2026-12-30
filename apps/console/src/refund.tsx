import type { ApiSchemas } from "@amuniva/api-client";
import { Button, Select } from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { refund } from "./lib/commands/payments";
import { useI18n } from "./lib/i18n";
import { operations } from "./lib/queries";
import { payment } from "./lib/queries/payments";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";
import { useReveal } from "./common";
import { NoteField, noteText } from "./note-field";
import { DateValue, useCopy } from "./payment-format";

type Item = ApiSchemas["ConsolePayment"];
type Preview = NonNullable<Item["preview"]>;
const reasons = ["REQUEST", "DUPLICATE", "ERROR"] as const;

function Effect({ preview: v, review }: { preview: Preview; review: boolean }) {
  const copy = useCopy();
  return (
    <div className="payment-effect">
      <h3>{copy.effect}</h3>
      {!v.account ? (
        <p>{copy.noAccount}</p>
      ) : review ? (
        <p>{copy.noChange}</p>
      ) : (
        <>
          <p>{copy.removedNow}</p>
          {v.account !== "ACTIVE" && <p>{copy.inactive}</p>}
          {v.graceUntil && v.paidUntil ? (
            <dl className="facts">
              {v.nextStart && (
                <>
                  <div>
                    <dt>{copy.shifted}</dt>
                    <dd>{v.moved}</dd>
                  </div>
                  <div>
                    <dt>{copy.next}</dt>
                    <dd>
                      <DateValue at={v.nextStart} />
                    </dd>
                  </div>
                </>
              )}
              <div>
                <dt>{copy.until}</dt>
                <dd>
                  <DateValue at={v.paidUntil} />
                </dd>
              </div>
              <div>
                <dt>{copy.grace}</dt>
                <dd>
                  <DateValue at={v.graceUntil} />
                </dd>
              </div>
            </dl>
          ) : (
            <p>{copy.lost}</p>
          )}
          {!!v.moved && <p>{copy.notice}</p>}
          {v.gift && (
            <p>
              {copy.gift} {v.giftUntil && <DateValue at={v.giftUntil} />}
            </p>
          )}
        </>
      )}
    </div>
  );
}

export function RefundForm({
  item,
  preview,
  refresh,
}: {
  item: Item;
  preview: Preview;
  refresh: () => void;
}) {
  const { t } = useI18n();
  const copy = useCopy();
  const client = useQueryClient();
  const [expanded, setExpanded] = useState(false);
  const { panel, origin } = useReveal<HTMLButtonElement>(expanded);
  const [reason, setReason] =
    useState<ApiSchemas["ConsoleRefundReason"]>("REQUEST");
  const [done, setDone] = useState(false);
  const [exception, setException] = useState(false);
  const late = preview.late && reason === "REQUEST";
  const command = useCommand(refund, async () => {
    await Promise.all([
      client.invalidateQueries({ queryKey: payment(item.id).queryKey }),
      client.invalidateQueries({ queryKey: operations.queryKey }),
    ]);
  });
  const blocked = command.isPending || command.wait.blocked;
  return (
    <section>
      <h2 ref={panel} tabIndex={-1}>
        {copy.refund}
      </h2>
      <p>{copy.manual}</p>
      {!expanded ? (
        <Button
          ref={origin}
          variant="secondary"
          onClick={() => setExpanded(true)}
        >
          {copy.refund}
        </Button>
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!done || (late && !exception) || blocked) return;
            const note = noteText(new FormData(e.currentTarget)) || undefined;
            command.mutate({
              paymentId: item.id,
              body: {
                reason,
                note,
                version: preview.version,
                confirmation: late ? "WOMPI_REFUNDED_LATE" : "WOMPI_REFUNDED",
              },
            });
          }}
        >
          <Effect preview={preview} review={!!item.review} />
          <label>
            {copy.reason}
            <Select
              disabled={blocked}
              value={reason}
              onChange={(e) => {
                setReason(
                  reasons.find((r) => r === e.target.value) ?? "REQUEST",
                );
                setDone(false);
                setException(false);
              }}
            >
              {reasons.map((r) => (
                <option key={r} value={r}>
                  {copy[r]}
                </option>
              ))}
            </Select>
          </label>
          {late && (
            <label className="refund-check">
              <input
                type="checkbox"
                required
                disabled={blocked}
                checked={exception}
                onChange={(e) => setException(e.target.checked)}
              />
              <span>
                {copy.late} {copy.exception}
              </span>
            </label>
          )}
          {item.userId && (
            <NoteField label={copy.note} hint={t.privacy} disabled={blocked} />
          )}
          <strong>{copy.irreversible}</strong>
          <label className="refund-check">
            <input
              type="checkbox"
              required
              disabled={blocked}
              checked={done}
              onChange={(e) => setDone(e.target.checked)}
            />
            {copy.done}
          </label>
          <RequestError error={command.error} />
          <RetryWait seconds={command.wait.seconds} />
          <div className="choices">
            <Button
              type="submit"
              busy={command.isPending}
              disabled={blocked || !done || (late && !exception)}
            >
              {copy.confirm}
            </Button>
            <Button
              variant="quiet"
              disabled={blocked}
              onClick={() => {
                setExpanded(false);
                setDone(false);
                setException(false);
                command.reset();
              }}
            >
              {t.cancel}
            </Button>
            {command.error && (
              <Button variant="secondary" disabled={blocked} onClick={refresh}>
                {copy.refresh}
              </Button>
            )}
          </div>
        </form>
      )}
    </section>
  );
}
