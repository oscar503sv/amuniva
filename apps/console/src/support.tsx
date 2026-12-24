import type { ApiSchemas } from "@amuniva/api-client";
import { Button, Field, LoadingState, Select } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { BackLink, State, Priority } from "./common";
import { useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { useRecord } from "./linked";
import { uuid, ticketFilters } from "./lib/filters";
import {
  createTicket,
  updateTicket,
  type Update,
} from "./lib/commands/tickets";
import { useI18n, useTitle } from "./lib/i18n";
import { me } from "./lib/queries";
import { TicketList } from "./ticket-list";
import { ticket, team, type Filters } from "./lib/queries/tickets";
import { RequestError, ReadError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

type Status = ApiSchemas["TicketStatus"];
type Case = ApiSchemas["TicketDetail"];
const transitions: Record<Status, Status[]> = {
  OPEN: ["PENDING", "RESOLVED"],
  PENDING: ["OPEN", "RESOLVED"],
  RESOLVED: ["OPEN", "CLOSED"],
  CLOSED: [],
};

function value(data: FormData, key: string) {
  return String(data.get(key) ?? "").trim();
}

function Create({ open }: { open: (id: string) => void }) {
  const { t } = useI18n();
  useTitle(t.newTicket);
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
  const staff = useQuery(team(meId, manage));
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
            <label>
              {t.assignee}
              <Select
                name="assignee"
                required
                key={staff.data ? data.assignee : "loading"}
                defaultValue={data.assignee ?? ""}
                disabled={!staff.data}
              >
                <option value="">{t.choose}</option>
                {staff.data?.map((m) => (
                  <option key={m.userId} value={m.userId}>
                    {m.email} · {m.role}
                  </option>
                ))}
              </Select>
            </label>
            {staff.isPending && (
              <LoadingState label={t.loading} layout="list" />
            )}
            {staff.error && (
              <ReadError error={staff.error} retry={staff.refetch} />
            )}
            <div className="choices">
              <Button type="submit" disabled={blocked || !staff.data}>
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
  const { search, view, open, heading } = useRecord(t.backTicket);
  const directory = useQueryClient()
    .getQueryData(me.queryKey)
    ?.permissions.includes("directory.read");
  const data = query.data;
  const refresh = async () => {
    if (cursor) setCursor(undefined);
    else await query.refetch();
  };
  if (view) return view;
  return (
    <>
      <div className="heading">
        <Button variant="quiet" icon="previous" onClick={back}>
          {t.backTickets}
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
        <ReadError error={query.error} retry={query.refetch} />
      ) : (
        data && (
          <>
            <section>
              <h1 tabIndex={-1} ref={heading}>
                {data.subject}
              </h1>
              <dl className="facts">
                <div>
                  <dt>{t.ticketId}</dt>
                  <dd>{id}</dd>
                </div>
                <div>
                  <dt>{t.status}</dt>
                  <dd>
                    <State value={data.status}>
                      {t.ticketStates[data.status]}
                    </State>
                  </dd>
                </div>
                <div>
                  <dt>{t.priority}</dt>
                  <dd>
                    <Priority value={data.priority} />
                  </dd>
                </div>
                <div>
                  <dt>{t.staff}</dt>
                  <dd>
                    {data.assignee
                      ? (data.assigneeEmail ?? t.former)
                      : t.unassigned}
                  </dd>
                </div>
              </dl>
              {directory && (data.userId || data.householdId) && (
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
                            id={"ticket-record-" + i}
                            onClick={(event) =>
                              open(event.currentTarget.id, key, i === 1)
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
                      {t.actor} · {entry.actorEmail ?? t.former}
                    </p>
                    {entry.status && (
                      <State value={entry.status}>
                        {t.ticketStates[entry.status]}
                      </State>
                    )}
                    {entry.action === "TICKET_ASSIGN" && (
                      <p>
                        {entry.assignee
                          ? (entry.assigneeEmail ?? t.former)
                          : t.unassigned}
                      </p>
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

export function Support() {
  const { t } = useI18n();
  const actor = useQueryClient().getQueryData(me.queryKey);
  const navigate = useNavigate();
  const { ticketId: id } = useParams({ strict: false });
  const filters = ticketFilters(useSearch({ strict: false }));
  const setFilters = (search: Filters) =>
    void navigate({ to: "/support", search });
  const open = (ticketId: string) =>
    void navigate({
      to: "/support/$ticketId",
      params: { ticketId },
      search: filters,
    });
  const [create, setCreate] = useState(false);
  if (!actor?.permissions.includes("tickets.read"))
    return <p role="alert">{t.denied}</p>;
  const manage = actor.permissions.includes("tickets.manage");
  if (id && !uuid.test(id))
    return (
      <>
        <BackLink destination="/" />
        <p role="alert">{t.bad}</p>
      </>
    );
  if (id)
    return (
      <Detail
        key={id}
        id={id}
        meId={actor.userId}
        manage={manage}
        back={() => setFilters(filters)}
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
        <TicketList
          manage={manage}
          key={JSON.stringify(filters)}
          open={open}
          meId={actor.userId}
          filters={filters}
          setFilters={setFilters}
        />
      )}
    </>
  );
}
