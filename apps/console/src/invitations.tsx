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
  const [recipient, setRecipient] = useState("");
  const [cursor, setCursor] = useState<string>();
  const list = useQuery(invitations(cursor));
  const readWait = useRetryWait();
  const blockRead = useEffectEvent((error: unknown) => readWait.block(error));
  useEffect(() => {
    if (list.error) blockRead(list.error);
  }, [list.error]);
  const update = useCommand(
    changeInvitation,
    async (action) => {
      if (action === "invite") {
        form.current?.reset();
        setRecipient("");
      }
      if (action !== "cancel") setCursor(undefined);
      await client.invalidateQueries({ queryKey: betaKey });
    },
    (input) =>
      input.action === "invite"
        ? input.body.email.toLowerCase()
        : input.action + ":" + input.invitationId,
  );
  const sendWait = update.wait.secondsFor(recipient);
  const disabled = update.isPending || sendWait > 0;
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
            onChange={(event) => {
              setRecipient(event.currentTarget.value.trim().toLowerCase());
              if (update.isError) update.reset();
            }}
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
        <RetryWait seconds={sendWait} />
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
          {list.data.items.map((item) => {
            const resendWait = update.wait.secondsFor("resend:" + item.id);
            const cancelWait = update.wait.secondsFor("cancel:" + item.id);
            return (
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
                    disabled={update.isPending || resendWait > 0}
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
                    disabled={update.isPending || cancelWait > 0}
                    variant="quiet"
                    aria-label={copy.cancel + " " + item.email}
                    onClick={() =>
                      update.mutate({ action: "cancel", invitationId: item.id })
                    }
                  >
                    {copy.cancel}
                  </Button>
                )}
                {(item.status === "PENDING" || item.status === "EXPIRED") && (
                  <RetryWait seconds={Math.max(resendWait, cancelWait)} />
                )}
              </li>
            );
          })}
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
