import { Button, EmptyState, LoadingState, Select } from "@amuniva/ui";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { State, Priority } from "./common";
import { states, ticketFilters } from "./lib/filters";
import { useI18n } from "./lib/i18n";
import { tickets, team, type Filters } from "./lib/queries/tickets";
import { ReadError } from "./lib/request-error";

export function TicketList({
  meId,
  manage,
  filters,
  setFilters,
}: {
  meId: string;
  manage: boolean;
  filters: Filters;
  setFilters: (filters: Filters) => void;
}) {
  const { t, locale } = useI18n();
  const staff = useQuery(team(meId, manage));
  const assignee =
    filters.assignee === "mine"
      ? meId
      : filters.assignee === "unassigned"
        ? "unassigned"
        : staff.data?.find((m) => m.filter === filters.assignee)?.userId;
  const unresolved = !!filters.assignee && !assignee;
  const query = useQuery({
    ...tickets({ ...filters, assignee }),
    enabled: !unresolved,
  });
  return (
    <section>
      <h2>{t.tickets}</h2>
      <search>
        <form
          className="assignment filters"
          onSubmit={(e) => {
            e.preventDefault();
            const data = new FormData(e.currentTarget);
            setFilters(ticketFilters(Object.fromEntries(data)));
          }}
        >
          <label>
            {t.status}
            <Select name="status" defaultValue={filters.status ?? ""}>
              <option value="">{t.any}</option>
              {states.map((s) => (
                <option key={s} value={s}>
                  {t.ticketStates[s]}
                </option>
              ))}
            </Select>
          </label>
          <label>
            {t.staff}
            <Select
              key={staff.data?.length}
              name="assignee"
              defaultValue={filters.assignee ?? ""}
            >
              <option value="">{t.any}</option>
              <option value="mine">{t.mine}</option>
              <option value="unassigned">{t.unassigned}</option>
              {staff.data
                ?.filter((m) => m.userId !== meId)
                .map((m) => (
                  <option key={m.userId} value={m.filter}>
                    {m.email} · {m.role}
                  </option>
                ))}
            </Select>
          </label>
          <Button type="submit">{t.filter}</Button>
        </form>
      </search>
      {staff.error && <ReadError error={staff.error} retry={staff.refetch} />}
      {unresolved && (!manage || !staff.isPending) ? (
        <>
          <p role="status">{t.unavailableFilter}</p>
          <Button variant="secondary" onClick={() => setFilters({})}>
            {t.reset}
          </Button>
        </>
      ) : query.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : query.isError ? (
        <ReadError error={query.error} retry={query.refetch} />
      ) : (
        <>
          {!query.data.items.length && (
            <EmptyState
              icon="inbox"
              title={t.emptyTickets}
              action={
                (filters.assignee || filters.status || filters.cursor) && (
                  <Button variant="secondary" onClick={() => setFilters({})}>
                    {t.reset}
                  </Button>
                )
              }
            />
          )}
          <ul className="members tickets">
            {query.data.items.map((item) => (
              <li key={item.id}>
                <Link
                  to="/support/$ticketId"
                  params={{ ticketId: item.id }}
                  search={filters}
                >
                  {item.subject}
                </Link>
                <State value={item.status}>{t.ticketStates[item.status]}</State>
                <Priority value={item.priority} />
                <span>
                  {item.assignee
                    ? (item.assigneeEmail ?? t.former)
                    : t.unassigned}
                </span>
                <time dateTime={item.createdAt}>
                  {new Date(item.createdAt).toLocaleDateString(locale)}
                </time>
              </li>
            ))}
          </ul>
          <div className="choices">
            {filters.cursor && (
              <Button
                variant="secondary"
                onClick={() => setFilters({ ...filters, cursor: undefined })}
              >
                {t.first}
              </Button>
            )}
            {query.data.next && (
              <Button
                variant="secondary"
                onClick={() =>
                  setFilters({ ...filters, cursor: query.data.next })
                }
              >
                {t.older}
              </Button>
            )}
          </div>
        </>
      )}
    </section>
  );
}
