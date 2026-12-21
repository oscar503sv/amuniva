import { Button, LoadingState } from "@amuniva/ui";
import { useQuery } from "@tanstack/react-query";
import { useI18n } from "./lib/i18n";
import { operations } from "./lib/queries";
import { RequestError } from "./lib/request-error";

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

export function Dashboard() {
  const { t, locale } = useI18n();
  const query = useQuery(operations);
  if (query.isPending) return <LoadingState label={t.loading} layout="page" />;
  if (query.isError)
    return <RequestError error={query.error} retry={query.refetch} />;
  const data = query.data;
  const max = Math.max(
    1,
    ...data.weeks.flatMap((w) => [w.signups, w.closures]),
  );
  return (
    <>
      <section>
        <div className="heading">
          <h2>{t.activity}</h2>
          <Button
            variant="secondary"
            onClick={() => void query.refetch()}
            busy={query.isFetching}
          >
            {t.refresh}
          </Button>
        </div>
        <Metrics
          items={[
            [t.activeUsers, data.activeUsers],
            [t.activeHomes, data.activeHouseholds],
            [t.exports, data.exports],
            [t.subscriptions, t.unavailable],
            ...(data.manualPlus === undefined
              ? []
              : [[t.manualPlus, data.manualPlus] as [string, number]]),
          ]}
        />
      </section>
      <section>
        <h2>{t.weeks}</h2>
        <p>{t.weekInfo}</p>
        <table className="trend">
          <thead>
            <tr>
              <th scope="col">{t.week}</th>
              <th scope="col">{t.signups}</th>
              <th scope="col">{t.closures}</th>
            </tr>
          </thead>
          <tbody>
            {data.weeks.map((w) => (
              <tr key={w.week}>
                <td data-label={t.week}>
                  <time dateTime={w.week}>{w.week}</time>
                </td>
                {[t.signups, t.closures].map((label, i) => {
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
        <h2>{t.backlog}</h2>
        <Metrics
          items={[
            [t.ticketStates.OPEN, data.open],
            [t.ticketStates.PENDING, data.pending],
            [t.ticketStates.RESOLVED, data.resolved],
          ]}
        />
      </section>
      <section>
        <h2>{t.queue}</h2>
        <Metrics
          items={[
            [t.mailPending, data.mailPending],
            [t.oldest, data.oldestSeconds],
            [t.mailFailed, data.mailFailed],
            [
              t.lastFailure,
              data.lastFailure
                ? new Date(data.lastFailure).toLocaleString(locale)
                : "—",
            ],
            [t.purgesPending, data.purgesPending],
            [t.purgesFailed, data.purgesFailed],
          ]}
        />
        <p>{t.monitor}</p>
      </section>
    </>
  );
}
