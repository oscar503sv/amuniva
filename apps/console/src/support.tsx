import type { ApiSchemas } from "@amuniva/api-client";
import { Button, Field, LoadingState, Select } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { BackLink } from "./administration";
import { lookup } from "./lib/commands";
import {
  createTicket,
  updateTicket,
  type Update,
} from "./lib/commands/tickets";
import { useI18n } from "./lib/i18n";
import { me } from "./lib/queries";
import { tickets, ticket, type Filters } from "./lib/queries/tickets";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";
import { Users } from "./users";

type Status = ApiSchemas["TicketStatus"];
type Case = ApiSchemas["TicketDetail"];
const transitions: Record<Status, Status[]> = {
  OPEN: ["PENDING", "RESOLVED"],
  PENDING: ["OPEN", "RESOLVED"],
  RESOLVED: ["OPEN", "CLOSED"],
  CLOSED: [],
};
const states: Status[] = ["OPEN", "PENDING", "RESOLVED", "CLOSED"];

function value(data: FormData, key: string) {
  return String(data.get(key) ?? "").trim();
}

function Create({ open }: { open: (id: string) => void }) {
  const { t } = useI18n();
  const command = useCommand(createTicket, ({ id }) => open(id));
  const blocked = command.isPending || command.wait.blocked;
  return (
    <section>
      <h2>{t.newTicket}</h2>
      <p id="privacy">{t.privacy}</p>
      <form
        className="ticket-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (blocked) return;
          const data = new FormData(e.currentTarget);
          command.mutate({
            subject: value(data, "subject"),
            priority: value(data, "priority") === "HIGH" ? "HIGH" : "NORMAL",
            userId: value(data, "userId") || undefined,
            householdId: value(data, "householdId") || undefined,
          });
        }}
      >
        <Field
          label={t.ticketSubject}
          aria-describedby="privacy"
          name="subject"
          maxLength={120}
          required
          autoComplete="off"
          spellCheck={false}
        />
        <label>
          {t.priority}
          <Select name="priority">
            <option value="NORMAL">{t.normal}</option>
            <option value="HIGH">{t.high}</option>
          </Select>
        </label>
        <Field
          label={t.userId}
          hint={t.optional}
          name="userId"
          maxLength={36}
          autoComplete="off"
          spellCheck={false}
        />
        <Field
          label={t.homeId}
          hint={t.optional}
          name="householdId"
          maxLength={36}
          autoComplete="off"
          spellCheck={false}
        />
        <Button type="submit" disabled={blocked}>
          {t.createTicket}
        </Button>
        <RequestError error={command.error} />
        <RetryWait seconds={command.wait.seconds} />
      </form>
    </section>
  );
}

function Editor({
  data,
  manage,
  meId,
  refresh,
}: {
  data: Case;
  manage: boolean;
  meId: string;
  refresh: () => Promise<void>;
}) {
  const { t } = useI18n();
  const note = useRef<HTMLFormElement>(null);
  const command = useCommand(
    async (input: Update) => {
      await updateTicket(data.id, input);
      return input;
    },
    async (input) => {
      if ("note" in input) note.current?.reset();
      await refresh();
    },
  );
  const blocked = command.isPending || command.wait.blocked;
  const send = (input: Update) => {
    if (!blocked) command.mutate(input);
  };
  return (
    <section>
      <h2>{t.note}</h2>
      <p id="privacy">{t.privacy}</p>
      <form
        ref={note}
        className="ticket-form"
        onSubmit={(e) => {
          e.preventDefault();
          send({ note: value(new FormData(e.currentTarget), "note") });
        }}
      >
        <Field
          label={t.note}
          name="note"
          aria-describedby="privacy"
          required
          maxLength={1000}
          spellCheck={false}
          autoComplete="off"
        />
        <Button disabled={blocked} type="submit">
          {t.addNote}
        </Button>
      </form>
      {manage && (
        <>
          <form
            className="ticket-form"
            onSubmit={(e) => {
              e.preventDefault();
              const next = transitions[data.status].find(
                (s) => s === value(new FormData(e.currentTarget), "status"),
              );
              if (next) send({ status: next });
            }}
          >
            <label>
              {t.status}
              <Select key={data.status} name="status">
                {transitions[data.status].map((s) => (
                  <option key={s} value={s}>
                    {t.ticketStates[s]}
                  </option>
                ))}
              </Select>
            </label>
            <Button type="submit" disabled={blocked}>
              {t.changeStatus}
            </Button>
          </form>
          <form
            className="ticket-form"
            onSubmit={(e) => {
              e.preventDefault();
              const id = value(new FormData(e.currentTarget), "assignee");
              if (id) send({ assignee: id });
            }}
          >
            <Field
              name="assignee"
              label={t.assignee}
              required
              maxLength={36}
              autoComplete="off"
              spellCheck={false}
            />
            <div className="choices">
              <Button type="submit" disabled={blocked}>
                {t.assign}
              </Button>
              {data.assignee !== meId && (
                <Button
                  disabled={blocked}
                  variant="secondary"
                  onClick={() => send({ assignee: meId })}
                >
                  {t.assignMe}
                </Button>
              )}
              {data.assignee && (
                <Button
                  disabled={blocked}
                  variant="secondary"
                  onClick={() => send({ assignee: "" })}
                >
                  {t.removeAssignment}
                </Button>
              )}
            </div>
          </form>
        </>
      )}
      <RequestError error={command.error} />
      <RetryWait seconds={command.wait.seconds} />
      {command.isSuccess && <p role="status">{t.completed}</p>}
    </section>
  );
}

function Detail({
  id,
  back,
  manage,
  meId,
}: {
  id: string;
  back: () => void;
  manage: boolean;
  meId: string;
}) {
  const { t, locale } = useI18n();
  const [cursor, setCursor] = useState<string>();
  const query = useQuery(ticket(id, cursor));
  const [record, setRecord] = useState<
    ApiSchemas["ConsoleUser"] | ApiSchemas["ConsoleHousehold"]
  >();
  const search = useCommand<
    Awaited<ReturnType<typeof lookup>>,
    Parameters<typeof lookup>[0]
  >(lookup, (result) => setRecord(result));
  const data = query.data;
  const refresh = async () => {
    if (cursor) setCursor(undefined);
    else await query.refetch();
  };
  if (record)
    return (
      <>
        <Button variant="quiet" onClick={() => setRecord(undefined)}>
          ← {t.backTicket}
        </Button>
        <Users initial={record} />
      </>
    );
  return (
    <>
      <div className="heading">
        <Button variant="quiet" onClick={back}>
          ← {t.backTickets}
        </Button>
        <Button
          variant="secondary"
          busy={query.isFetching}
          onClick={() => void refresh()}
        >
          {t.refresh}
        </Button>
      </div>
      {query.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : query.isError ? (
        <RequestError error={query.error} retry={query.refetch} />
      ) : (
        data && (
          <>
            <section>
              <h1>{data.subject}</h1>
              <dl className="facts">
                <div>
                  <dt>{t.ticketId}</dt>
                  <dd>{id}</dd>
                </div>
                <div>
                  <dt>{t.status}</dt>
                  <dd className="badge">{t.ticketStates[data.status]}</dd>
                </div>
                <div>
                  <dt>{t.priority}</dt>
                  <dd>{data.priority === "HIGH" ? t.high : t.normal}</dd>
                </div>
                <div>
                  <dt>{t.staff}</dt>
                  <dd>{data.assignee ?? t.unassigned}</dd>
                </div>
              </dl>
              {(data.userId || data.householdId) && (
                <>
                  <h2>{t.linked}</h2>
                  <div className="choices">
                    {[data.userId, data.householdId].map(
                      (key, i) =>
                        key && (
                          <Button
                            key={i}
                            variant="secondary"
                            disabled={search.wait.blocked || search.isPending}
                            onClick={() =>
                              search.mutate({ query: key, household: i === 1 })
                            }
                          >
                            {i === 0 ? t.userId : t.homeId} · {key}
                          </Button>
                        ),
                    )}
                  </div>
                  <RequestError error={search.error} />
                  <RetryWait seconds={search.wait.seconds} />
                </>
              )}
            </section>
            {data.status !== "CLOSED" && (
              <Editor
                manage={manage}
                meId={meId}
                data={data}
                refresh={refresh}
              />
            )}
            <section>
              <h2>{t.history}</h2>
              <ol className="timeline">
                {data.history.map((entry) => (
                  <li key={entry.id}>
                    <strong>{t.actions[entry.action]}</strong> ·{" "}
                    <time dateTime={entry.at}>
                      {new Date(entry.at).toLocaleString(locale)}
                    </time>
                    <p>
                      {t.actor} · {entry.actor}
                    </p>
                    {entry.status && (
                      <span className="badge">
                        {t.ticketStates[entry.status]}
                      </span>
                    )}
                    {entry.action === "TICKET_ASSIGN" && (
                      <p>{entry.assignee ?? t.unassigned}</p>
                    )}
                    {entry.note && <p>{entry.note}</p>}
                  </li>
                ))}
              </ol>
              <div className="choices">
                {cursor && (
                  <Button
                    variant="secondary"
                    onClick={() => setCursor(undefined)}
                  >
                    {t.first}
                  </Button>
                )}
                {data.next && (
                  <Button
                    variant="secondary"
                    onClick={() => setCursor(data.next)}
                  >
                    {t.older}
                  </Button>
                )}
              </div>
            </section>
          </>
        )
      )}
    </>
  );
}

function List({
  open,
  meId,
  filters,
  setFilters,
}: {
  open: (id: string) => void;
  meId: string;
  filters: Filters;
  setFilters: (filters: Filters) => void;
}) {
  const { t, locale } = useI18n();
  const [staff, setStaff] = useState(
    filters.assignee &&
      filters.assignee !== meId &&
      filters.assignee !== "unassigned"
      ? "other"
      : (filters.assignee ?? ""),
  );
  const query = useQuery(tickets(filters));
  return (
    <section>
      <h2>{t.tickets}</h2>
      <form
        className="assignment"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          setFilters({
            status: states.find((s) => s === data.get("status")),
            assignee:
              staff === "other" ? value(data, "assignee") : staff || undefined,
          });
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
          <Select value={staff} onChange={(e) => setStaff(e.target.value)}>
            <option value="">{t.any}</option>
            <option value={meId}>{t.mine}</option>
            <option value="unassigned">{t.unassigned}</option>
            <option value="other">{t.selectedStaff}</option>
          </Select>
        </label>
        {staff === "other" && (
          <Field
            label={t.assignee}
            name="assignee"
            pattern="[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
            defaultValue={
              filters.assignee === "unassigned" ? "" : filters.assignee
            }
            maxLength={36}
            required
            autoComplete="off"
            spellCheck={false}
          />
        )}
        <Button type="submit">{t.filter}</Button>
      </form>
      {query.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : query.isError ? (
        <RequestError error={query.error} retry={query.refetch} />
      ) : (
        <>
          {!query.data.items.length && <p>{t.emptyTickets}</p>}
          <ul className="members">
            {query.data.items.map((item) => (
              <li key={item.id}>
                <Button variant="secondary" onClick={() => open(item.id)}>
                  {item.subject}
                </Button>
                <span className="badge">{t.ticketStates[item.status]}</span>
                <span>{item.priority === "HIGH" ? t.high : t.normal}</span>
                <span>{item.assignee ?? t.unassigned}</span>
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

export function Support() {
  const { t } = useI18n();
  const actor = useQueryClient().getQueryData(me.queryKey);
  const [id, open] = useState<string>();
  const [filters, setFilters] = useState<Filters>({});
  const [create, setCreate] = useState(false);
  if (!actor?.permissions.includes("tickets.read"))
    return <p role="alert">{t.denied}</p>;
  const manage = actor.permissions.includes("tickets.manage");
  if (id)
    return (
      <Detail
        key={id}
        id={id}
        meId={actor.userId}
        manage={manage}
        back={() => open(undefined)}
      />
    );
  return (
    <>
      <BackLink destination="/" />
      <div className="heading">
        <h1>{t.support}</h1>
        {manage && (
          <Button
            variant={create ? "secondary" : "primary"}
            onClick={() => setCreate(!create)}
          >
            {create ? t.cancel : t.newTicket}
          </Button>
        )}
      </div>
      {create && manage ? (
        <Create
          open={(key) => {
            setCreate(false);
            open(key);
          }}
        />
      ) : (
        <List
          open={open}
          meId={actor.userId}
          filters={filters}
          setFilters={setFilters}
        />
      )}
    </>
  );
}
