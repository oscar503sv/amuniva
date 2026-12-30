import {
  Button,
  Dialog,
  DialogCancel,
  Field,
  LoadingState,
  Select,
} from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import type { ApiSchemas } from "@amuniva/api-client";
import { change } from "./lib/commands";
import { useI18n } from "./lib/i18n";
import { roles, audit, me } from "./lib/queries";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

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
  const [confirm, setConfirm] = useState<ApiSchemas["ConsoleAssignment"]>();
  const heading = useRef<HTMLHeadingElement>(null);
  const update = useCommand(change, async () => {
    form.current?.reset();
    if (confirm) {
      setConfirm(undefined);
      heading.current?.focus();
    }
    await client.invalidateQueries({ queryKey: roles.queryKey });
  });
  const disabled = update.isPending || update.wait.blocked;
  return (
    <>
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
        {!confirm && <RequestError error={update.error} />}
        <RetryWait seconds={update.wait.seconds} />
        <p role="status">{update.isSuccess && t.updated}</p>
      </section>
      <h2 ref={heading} tabIndex={-1}>
        {t.assigned}
      </h2>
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
              {item.userId !== user?.userId && (
                <Button
                  aria-label={t.revoke + " " + item.email}
                  variant="secondary"
                  onClick={() => {
                    update.reset();
                    setConfirm(item);
                  }}
                >
                  {t.revoke}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {confirm && (
        <Dialog
          title={t.revoke}
          closeLabel={t.cancel}
          onClose={() => setConfirm(undefined)}
          closeDisabled={update.isPending}
        >
          <p>
            <strong>{confirm.email}</strong> · {confirm.role}
          </p>
          <p>{t.info}</p>
          <div className="choices">
            <DialogCancel>{t.cancel}</DialogCancel>
            <Button
              busy={update.isPending}
              disabled={update.wait.blocked}
              variant="danger"
              onClick={() => update.mutate(confirm.userId)}
            >
              {t.confirm}
            </Button>
          </div>
          <RequestError error={update.error} />
          <RetryWait seconds={update.wait.seconds} />
        </Dialog>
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
                <th scope="row" data-label={t.at}>
                  <time dateTime={event.at}>
                    {date.format(new Date(event.at))}
                  </time>
                </th>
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
