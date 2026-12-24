import { type ApiSchemas } from "@amuniva/api-client";
import { Button, Select, Alert } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useId, useState } from "react";
import { eventLabels } from "../../lib/catalogs/events";
import { eventContribution } from "../../lib/event-expenses";
import { useI18n } from "../../lib/i18n";
import { useEvent, useEvents } from "../../lib/queries/events";
import { RetryWait } from "../../lib/retry-wait";
import { useEventWrite } from "../../lib/use-event-write";
import { QueryState } from "../finance";

export function MovementEvent({
  spaceId,
  movement,
}: {
  spaceId: string;
  movement: ApiSchemas["Movement"];
}) {
  const { locale, t } = useI18n();
  const l = eventLabels[locale];
  const eligible = eventContribution(movement) > 0n;
  const current = movement.eventBudgetId;
  const active = useEvents(spaceId, "ACTIVE", eligible);
  const linked = useEvent(spaceId, current);
  const write = useEventWrite(spaceId);
  const id = useId();
  const [next, setNext] = useState("");
  if (!eligible && !current) return null;
  const choices = active.data?.filter((x) => x.id !== current);
  const disabled = write.isPending || write.blocked;
  return (
    <div className="finance-form">
      {current && (
        <>
          <QueryState query={linked} />
          {linked.data && (
            <Link
              className="movement-related"
              to="/app/budgets"
              search={{ events: current }}
            >
              {l.event} · {linked.data.name}
            </Link>
          )}
          <Button
            variant="quiet"
            disabled={disabled}
            onClick={() =>
              write.mutate({
                kind: "remove",
                budgetId: current,
                transactionId: movement.id,
              })
            }
          >
            {t.budgetRemove} · {l.event}
          </Button>
        </>
      )}
      {eligible && <QueryState query={active} />}
      {eligible && !!choices?.length && (
        <form
          className="finance-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (!disabled && next)
              write.mutate(
                { kind: "assign", transactionId: movement.id, budgetId: next },
                { onSuccess: () => setNext("") },
              );
          }}
        >
          <div className="ui-field">
            <label htmlFor={id}>{l.event}</label>
            <Select
              id={id}
              value={next}
              onChange={(e) => setNext(e.target.value)}
              disabled={disabled}
              required
            >
              <option value="">{l.assign}…</option>
              {choices.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
          </div>
          <Button
            type="submit"
            variant="secondary"
            disabled={disabled || !next}
          >
            {current ? l.move : l.assign}
          </Button>
        </form>
      )}
      <Alert>{write.message}</Alert>
      <RetryWait wait={write.wait} />
      <Alert tone="success">{write.isSuccess ? l.changed : undefined}</Alert>
    </div>
  );
}
