import { Button, Field, LoadingState, Select } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useRef, useState } from "react";
import type { ApiSchemas } from "@amuniva/api-client";
import { change } from "./lib/commands";
import { useI18n } from "./lib/i18n";
import { roles, audit, me } from "./lib/queries";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

export function BackLink({ destination }: { destination: "/" }) {
  const { t } = useI18n();
  return <Link to={destination}>← {t.back}</Link>;
}
const options: ApiSchemas["ConsoleRole"][] = [
  "Viewer",
  "Support",
  "Billing",
  "Admin",
  "Owner",
];

export function Roles() {
  const { t } = useI18n();
  const client = useQueryClient();
  const user = client.getQueryData(me.queryKey);
  const list = useQuery(roles);
  const form = useRef<HTMLFormElement>(null);
  const [confirm, setConfirm] = useState<string>();
  const update = useCommand(change, async () => {
    form.current?.reset();
    setConfirm(undefined);
    await client.invalidateQueries({ queryKey: roles.queryKey });
  });
  const disabled = update.isPending || update.wait.blocked;
  return (
    <>
      <BackLink destination="/" />
      <h1>{t.roles}</h1>
      <section>
        <p>{t.info}</p>
        <form
          className="assignment"
          ref={form}
          onSubmit={(e) => {
            e.preventDefault();
            if (disabled) return;
            const data = new FormData(e.currentTarget);
            const role = options.find((r) => r === data.get("role"));
            if (role) update.mutate({ email: String(data.get("email")), role });
          }}
        >
          <Field
            label={t.target}
            type="email"
            name="email"
            autoComplete="off"
            required
          />
          <label>
            {t.role}
            <Select name="role">
              {options.map((role) => (
                <option key={role}>{role}</option>
              ))}
            </Select>
          </label>
          <Button type="submit" disabled={disabled}>
            {t.grant}
          </Button>
        </form>
        <RequestError error={update.error} />
        <RetryWait seconds={update.wait.seconds} />
        {update.isSuccess && <p role="status">{t.updated}</p>}
      </section>
      <h2>{t.assigned}</h2>
      {list.isPending ? (
        <LoadingState label={t.loading} layout="list" />
      ) : list.isError ? (
        <RequestError error={list.error} retry={list.refetch} />
      ) : (
        <ul className="members">
          {list.data.map((item) => (
            <li key={item.userId}>
              <strong>{item.email}</strong>
              <span className="badge">{item.role}</span>
              {item.userId !== user?.userId &&
                (item.userId === confirm ? (
                  <>
                    <Button
                      disabled={disabled}
                      variant="danger"
                      onClick={() => update.mutate(item.userId)}
                    >
                      {t.confirm}
                    </Button>
                    <Button
                      variant="quiet"
                      onClick={() => setConfirm(undefined)}
                    >
                      {t.cancel}
                    </Button>
                  </>
                ) : (
                  <Button
                    aria-label={t.revoke + " " + item.email}
                    variant="secondary"
                    onClick={() => setConfirm(item.userId)}
                  >
                    {t.revoke}
                  </Button>
                ))}
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

export function Audit() {
  const { t, locale } = useI18n();
  const events = useQuery(audit);
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeStyle: "medium",
  });
  return (
    <>
      <BackLink destination="/" />
      <h1>{t.audit}</h1>
      {events.isPending ? (
        <LoadingState label={t.loading} layout="list" />
      ) : events.isError ? (
        <RequestError error={events.error} retry={events.refetch} />
      ) : events.data.length === 0 ? (
        <p>{t.empty}</p>
      ) : (
        <table>
          <caption>{t.latest}</caption>
          <thead>
            <tr>
              {[t.at, t.action, t.actor, t.subject, t.result].map((title) => (
                <th key={title} scope="col">
                  {title}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {events.data.map((event, i) => (
              <tr key={i}>
                <td data-label={t.at}>
                  <time dateTime={event.at}>
                    {date.format(new Date(event.at))}
                  </time>
                </td>
                <td data-label={t.action}>
                  {t.actions[event.action]} {event.role}
                  {event.reason && <div>{event.reason}</div>}
                </td>
                <td data-label={t.actor}>
                  {event.actor === "UNKNOWN" ? t.unknown : event.actor}
                </td>
                <td data-label={t.subject}>{event.target ?? "—"}</td>
                <td data-label={t.result}>
                  <span className={event.success ? "badge" : "badge failure"}>
                    {event.success ? t.ok : t.failure}
                  </span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  );
}
