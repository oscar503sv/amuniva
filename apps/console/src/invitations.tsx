import { Button, Field, LoadingState, Select } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { BackLink } from "./administration";
import { beta } from "./lib/catalogs/beta";
import { changeInvitation } from "./lib/commands/beta";
import { useI18n } from "./lib/i18n";
import { invitations, betaKey } from "./lib/queries/beta";
import { RequestError } from "./lib/request-error";
import { RetryWait, useRetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

export function Invitations() {
  const { locale, t } = useI18n();
  const copy = beta[locale];
  const client = useQueryClient();
  const form = useRef<HTMLFormElement>(null);
  const [cursor, setCursor] = useState<string>();
  const list = useQuery(invitations(cursor));
  const readWait = useRetryWait();
  const blockRead = useEffectEvent((error: unknown) => readWait.block(error));
  useEffect(() => {
    if (list.error) blockRead(list.error);
  }, [list.error]);
  const update = useCommand(changeInvitation, async (action) => {
    if (action === "invite") form.current?.reset();
    if (action !== "cancel") setCursor(undefined);
    await client.invalidateQueries({ queryKey: betaKey });
  });
  const disabled = update.isPending || update.wait.blocked || readWait.blocked;
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeStyle: "short",
  });
  return (
    <>
      <BackLink destination="/" />
      <h1>{t.invitations}</h1>
      <section>
        <p>{copy.intro}</p>
        <form
          ref={form}
          className="assignment"
          onSubmit={(event) => {
            event.preventDefault();
            if (disabled) return;
            const values = new FormData(event.currentTarget);
            update.mutate({
              action: "invite",
              body: {
                email: String(values.get("email")).trim(),
                locale: values.get("locale") === "en" ? "en" : "es",
              },
            });
          }}
        >
          <Field
            label={t.email}
            type="email"
            name="email"
            autoComplete="off"
            required
          />
          <label>
            {copy.language}
            <Select name="locale" defaultValue={locale}>
              <option value="es">{copy.es}</option>
              <option value="en">{copy.en}</option>
            </Select>
          </label>
          <Button type="submit" disabled={disabled}>
            {copy.invite}
          </Button>
        </form>
        <RequestError error={update.error} />
        <RetryWait seconds={update.wait.seconds} />
        {update.isSuccess && (
          <p role="status">
            {update.data === "cancel" ? copy.cancelled : copy.sent}
          </p>
        )}
      </section>
      <h2>{copy.history}</h2>
      {list.isPending ? (
        <LoadingState layout="list" label={t.loading} />
      ) : list.isError ? (
        <>
          <RequestError
            error={list.error}
            retry={readWait.blocked ? undefined : list.refetch}
          />
          <RetryWait seconds={readWait.seconds} />
        </>
      ) : list.data.items.length === 0 ? (
        <p>{copy.empty}</p>
      ) : (
        <ul className="members">
          {list.data.items.map((item) => (
            <li key={item.id}>
              <div>
                <strong>{item.email}</strong>
                <div>
                  {copy[item.locale]} · {copy.expires}{" "}
                  <time dateTime={item.expiresAt}>
                    {date.format(new Date(item.expiresAt))}
                  </time>
                </div>
              </div>
              <span className="badge">{copy[item.status]}</span>
              {(item.status === "PENDING" || item.status === "EXPIRED") && (
                <Button
                  disabled={disabled}
                  variant="secondary"
                  aria-label={copy.resend + " " + item.email}
                  onClick={() =>
                    update.mutate({ action: "resend", invitationId: item.id })
                  }
                >
                  {copy.resend}
                </Button>
              )}
              {item.status === "PENDING" && (
                <Button
                  disabled={disabled}
                  variant="quiet"
                  aria-label={copy.cancel + " " + item.email}
                  onClick={() =>
                    update.mutate({ action: "cancel", invitationId: item.id })
                  }
                >
                  {copy.cancel}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {cursor && (
        <Button
          variant="secondary"
          disabled={readWait.blocked}
          onClick={() => setCursor(undefined)}
        >
          {t.first}
        </Button>
      )}
      {list.data?.next && (
        <Button
          variant="secondary"
          disabled={readWait.blocked}
          onClick={() => setCursor(list.data.next)}
        >
          {t.older}
        </Button>
      )}
    </>
  );
}
