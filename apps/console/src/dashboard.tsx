import { Button, Icon, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useI18n } from "./lib/i18n";
import { Link } from "@tanstack/react-router";
import type { ApiSchemas } from "@amuniva/api-client";
import { panel } from "./lib/catalogs/panel";
import { operations, me } from "./lib/queries";
import { ReadError } from "./lib/request-error";

function Metrics({ items }: { items: [string, string | number][] }) {
  return (
    <dl className="facts metric">
      {items.map(([key, value]) => (
        <div key={key}>
          <dt>{key}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Attention({ data }: { data: ApiSchemas["ConsoleOperations"] }) {
  const { t, locale } = useI18n();
  const copy = panel[locale];
  const can = useQueryClient().getQueryData(me.queryKey)?.permissions;
  const alerts = [
    {
      label: copy.mailFailed,
      value: data.mailFailed,
      link: <a href="#queue">{copy.queue}</a>,
    },
    {
      label: data.mailPending === 1 ? copy.lateOne : copy.late,
      value: data.oldestSeconds >= 900 ? data.mailPending : 0,
      link: <a href="#queue">{copy.queue}</a>,
    },
    {
      label: copy.open,
      value: data.unassigned,
      link: can?.includes("tickets.read") && (
        <Link to="/support" search={{ status: "OPEN", assignee: "unassigned" }}>
          {t.support}
        </Link>
      ),
    },
    {
      label: copy.soon,
      value: data.expiring,
      link: can?.includes("beta.manage") && (
        <Link to="/invitations" search={{ status: "PENDING" }}>
          {t.invitations}
        </Link>
      ),
    },
    {
      label: copy.expired,
      value: data.expired,
      link: can?.includes("beta.manage") && (
        <Link to="/invitations" search={{ status: "EXPIRED" }}>
          {t.invitations}
        </Link>
      ),
    },
    {
      label: copy.purgesFailed,
      value: data.purgesFailed,
      link: <a href="#queue">{copy.queue}</a>,
    },
  ].filter((a) => a.value);
  return (
    <section className={"attention" + (alerts.length ? " issues" : "")}>
      <h2>
        <Icon name="bell" />
        {copy.attention}
      </h2>
      {alerts.length > 0 ? (
        <ul>
          {alerts.map((a) => (
            <li key={a.label}>
              <Icon name="alert" />
              <strong>{a.value}</strong> {a.label}
              {a.link}
            </li>
          ))}
        </ul>
      ) : data.beta ? (
        <p>
          <Icon name="check" />
          {copy.clear}
        </p>
      ) : null}
      {!data.beta && <p>{copy.partial}</p>}
    </section>
  );
}

export function Dashboard() {
  const { t, locale } = useI18n();
  const query = useQuery(operations);
  if (query.isPending) return <LoadingState label={t.loading} layout="page" />;
  if (query.isError)
    return <ReadError error={query.error} retry={query.refetch} />;
  const data = query.data;
  const copy = panel[locale];
  const date = new Intl.DateTimeFormat(locale, {
    day: "numeric",
    month: "short",
    timeZone: "UTC",
  });
  const format = new Intl.RelativeTimeFormat(locale, { style: "short" });
  function elapsed(seconds: number, relative = false) {
    if (seconds < 60) return relative ? copy.now : "<1 min";
    const [value, unit] =
      seconds < 3600
        ? ([Math.floor(seconds / 60), "minute"] as const)
        : seconds < 86400
          ? ([Math.floor(seconds / 3600), "hour"] as const)
          : ([Math.floor(seconds / 86400), "day"] as const);
    return relative
      ? format.format(-value, unit)
      : new Intl.NumberFormat(locale, { style: "unit", unit }).format(value);
  }
  const max = Math.max(
    1,
    ...data.weeks.flatMap((w) => [w.signups, w.closures]),
  );
  return (
    <>
      <div className="heading">
        <h1>{t.panel}</h1>
        <Button
          variant="secondary"
          onClick={() => void query.refetch()}
          busy={query.isFetching}
        >
          {t.refresh}
        </Button>
      </div>
      <Attention data={data} />
      {data.beta && (
        <section className="progress">
          <h2>
            <Icon name="userPlus" />
            {copy.progress}
          </h2>
          <Metrics
            items={[
              [copy.sent, data.beta.sent],
              [copy.joined, data.beta.registered],
              [copy.verified, data.beta.verified],
              [copy.active, data.beta.active],
            ]}
          />
          <p>{copy.scope}</p>
        </section>
      )}
      <section>
        <h2>
          <Icon name="activity" />
          {copy.activity}
        </h2>
        <Metrics
          items={[
            [copy.activeUsers, data.activeUsers],
            [copy.activeHomes, data.activeHouseholds],
            [copy.exports, data.exports],
            ...(data.manualPlus === undefined
              ? []
              : [[t.manualPlus, data.manualPlus] as [string, number]]),
          ]}
        />
      </section>
      <section>
        <h2>
          <Icon name="calendar" />
          {copy.weeks}
        </h2>
        <p>{copy.weekInfo}</p>
        <table className="trend">
          <thead>
            <tr>
              <th scope="col">{copy.week}</th>
              <th scope="col">{copy.signups}</th>
              <th scope="col">{copy.closures}</th>
            </tr>
          </thead>
          <tbody>
            {data.weeks.map((w) => (
              <tr key={w.week}>
                <td data-label={copy.week}>
                  <time dateTime={w.week} title={w.week}>
                    {date.format(new Date(w.week))}
                  </time>
                </td>
                {[copy.signups, copy.closures].map((label, i) => {
                  const value = i === 0 ? w.signups : w.closures;
                  return (
                    <td key={label} data-label={label}>
                      <span className="bar">
                        <svg
                          aria-hidden="true"
                          viewBox="0 0 100 8"
                          preserveAspectRatio="none"
                        >
                          <rect width={(100 * value) / max} height="8" rx="1" />
                        </svg>
                        {value}
                      </span>
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </section>
      <section>
        <h2>
          <Icon name="inbox" />
          {copy.backlog}
        </h2>
        <Metrics
          items={[
            [t.ticketStates.OPEN, data.open],
            [t.ticketStates.PENDING, data.pending],
            [t.ticketStates.RESOLVED, data.resolved],
          ]}
        />
      </section>
      <section id="queue" tabIndex={-1}>
        <h2>
          <Icon name="mail" />
          {copy.queue}
        </h2>
        <Metrics
          items={[
            [copy.mailPending, data.mailPending],
            [copy.oldest, data.mailPending ? elapsed(data.oldestSeconds) : "—"],
            [copy.mailFailed, data.mailFailed],
            [
              copy.lastFailure,
              data.lastFailure
                ? elapsed(
                    (query.dataUpdatedAt - Date.parse(data.lastFailure)) / 1000,
                    true,
                  )
                : "—",
            ],
            [copy.purgesPending, data.purgesPending],
            [copy.purgesFailed, data.purgesFailed],
          ]}
        />
        <p>{copy.monitor}</p>
      </section>
    </>
  );
}
