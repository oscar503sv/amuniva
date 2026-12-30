import {
  Button,
  Dialog,
  DialogCancel,
  EmptyState,
  Field,
  LoadingState,
  Select,
} from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { invitationStates, invitationFilters } from "./lib/filters";
import { me } from "./lib/queries";
import { useRecord } from "./linked";
import { State } from "./common";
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
  const { status } = invitationFilters(useSearch({ strict: false }));
  const [page, setPage] = useState<{
    status: typeof status;
    cursor?: string;
  }>();
  const cursor = page?.status === status ? page?.cursor : undefined;
  const setCursor = (cursor?: string) => setPage({ status, cursor });
  const navigate = useNavigate();
  const list = useQuery(invitations(cursor, status));
  const [confirm, setConfirm] = useState<{
    id: string;
    email: string;
    status: string;
  }>();
  const directory = client
    .getQueryData(me.queryKey)
    ?.permissions.includes("directory.read");
  const { view, search, open, heading } = useRecord(copy.back);
  const readWait = useRetryWait();
  const blockRead = useEffectEvent((error: unknown) => readWait.block(error));
  useEffect(() => {
    if (list.error) blockRead(list.error);
  }, [list.error]);
  const update = useCommand(
    changeInvitation,
    async (action) => {
      setConfirm(undefined);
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
  useEffect(() => {
    if (update.data === "cancel") heading.current?.focus();
  }, [update.data, heading]);
  const sendWait = update.wait.secondsFor(recipient);
  const disabled = update.isPending || sendWait > 0;
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeStyle: "short",
  });
  if (view) return view;
  return (
    <>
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
        {!confirm && <RequestError error={update.error} />}
        <RetryWait seconds={sendWait} />
        <p role="status">
          {update.isSuccess &&
            (update.data === "cancel" ? copy.cancelled : copy.sent)}
        </p>
      </section>
      <div className="heading history">
        <h2 ref={heading} tabIndex={-1}>
          {copy.history}
        </h2>
        <search>
          <form
            className="inline-filter"
            onSubmit={(event) => {
              event.preventDefault();
              const data = new FormData(event.currentTarget);
              void navigate({
                to: "/invitations",
                search: invitationFilters({ status: data.get("status") }),
              });
            }}
          >
            <label>
              {t.status}
              <Select key={status} name="status" defaultValue={status ?? ""}>
                <option value="">{t.any}</option>
                {invitationStates.map((state) => (
                  <option key={state} value={state}>
                    {copy[state]}
                  </option>
                ))}
              </Select>
            </label>
            <Button
              type="submit"
              variant="secondary"
              disabled={readWait.blocked || update.isPending}
            >
              {t.filter}
            </Button>
          </form>
        </search>
      </div>
      <RequestError error={search.error} />
      <RetryWait seconds={search.wait.seconds} />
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
        <EmptyState
          icon="mail"
          title={copy.empty}
          action={
            status && (
              <Button
                variant="secondary"
                disabled={readWait.blocked}
                onClick={() => {
                  void navigate({ to: "/invitations", search: {} });
                }}
              >
                {t.reset}
              </Button>
            )
          }
        />
      ) : (
        <ul className="members">
          {list.data.items.map((item) => {
            const { userId } = item;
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
                <State value={item.status}>{copy[item.status]}</State>
                {directory && item.status === "ACCEPTED" && userId && (
                  <Button
                    variant="secondary"
                    icon="profile"
                    disabled={search.wait.blocked || search.isPending}
                    id={"invitation-" + item.id}
                    onClick={(event) => open(event.currentTarget.id, userId)}
                  >
                    {t.openUser}
                  </Button>
                )}
                {(item.status === "PENDING" || item.status === "EXPIRED") && (
                  <>
                    <Button
                      disabled={update.isPending || resendWait > 0}
                      variant="secondary"
                      aria-label={copy.resend + " " + item.email}
                      onClick={() =>
                        update.mutate({
                          action: "resend",
                          invitationId: item.id,
                        })
                      }
                    >
                      {copy.resend}
                    </Button>
                    <Button
                      disabled={update.isPending || cancelWait > 0}
                      variant="quiet"
                      aria-label={copy.cancel + " " + item.email}
                      onClick={() => {
                        update.reset();
                        setConfirm(item);
                      }}
                    >
                      {copy.cancel}
                    </Button>
                    <RetryWait seconds={Math.max(resendWait, cancelWait)} />
                  </>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {confirm && (
        <Dialog
          title={copy.cancel}
          closeLabel={t.cancel}
          onClose={() => setConfirm(undefined)}
          closeDisabled={update.isPending}
        >
          <p>
            {confirm.status === "EXPIRED" ? copy.expiredWarning : copy.warning}{" "}
            <strong>{confirm.email}</strong>.
          </p>
          <div className="choices">
            <DialogCancel>{copy.keep}</DialogCancel>
            <Button
              variant="danger"
              busy={update.isPending}
              disabled={update.wait.secondsFor("cancel:" + confirm.id) > 0}
              onClick={() =>
                update.mutate({ action: "cancel", invitationId: confirm.id })
              }
            >
              {copy.confirm}
            </Button>
          </div>
          <RequestError error={update.error} />
          <RetryWait seconds={update.wait.secondsFor("cancel:" + confirm.id)} />
        </Dialog>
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
