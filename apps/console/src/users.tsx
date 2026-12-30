import type { ApiSchemas } from "@amuniva/api-client";
import { Button, Field, Icon, LoadingState, Select } from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import {
  lazy,
  Suspense,
  useEffect,
  useEffectEvent,
  useRef,
  useState,
} from "react";
import { State, useReveal } from "./common";
import { usersCopy } from "./lib/catalogs/users";
import { lookup, manageUser, type AccountAction } from "./lib/commands";
import { useI18n, useTitle } from "./lib/i18n";
import { me } from "./lib/queries";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

const Plan = lazy(() => import("./plan"));
type User = ApiSchemas["ConsoleUser"];
type Home = ApiSchemas["ConsoleHousehold"];

function DateValue({ value }: { value?: string }) {
  const { locale } = useI18n();
  return value ? (
    <time dateTime={value}>
      {new Intl.DateTimeFormat(locale, {
        dateStyle: "medium",
        timeStyle: "short",
      }).format(new Date(value))}
    </time>
  ) : (
    <>—</>
  );
}

function Household({
  home,
  open,
  busy,
}: {
  home: Home;
  open?: (id: string, origin: string) => void;
  busy: boolean;
}) {
  const { t } = useI18n();
  return (
    <section>
      <h2 id="record-title" tabIndex={-1}>
        {home.name}
      </h2>
      <dl className="facts">
        <div>
          <dt>{t.homeId}</dt>
          <dd>{home.householdId}</dd>
        </div>
        <div>
          <dt>{t.activeMemberships}</dt>
          <dd>{home.members.filter((m) => m.status === "ACTIVE").length}</dd>
        </div>
        <div>
          <dt>{t.created}</dt>
          <dd>
            <DateValue value={home.createdAt} />
          </dd>
        </div>
      </dl>
      <table>
        <caption>
          {t.members} ({home.members.length})
        </caption>
        <thead>
          <tr>
            {[t.userId, t.role, t.joined, t.status].map((label) => (
              <th key={label} scope="col">
                {label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {home.members.map(({ userId, ...member }, i) => (
            <tr key={userId ?? i}>
              <th scope="row" className="member-id" data-label={t.userId}>
                <span>{userId ?? t.deleted}</span>
                {userId && open && (
                  <Button
                    variant="quiet"
                    icon="profile"
                    disabled={busy}
                    aria-label={t.openUser + " · " + userId}
                    id={"member-" + i}
                    onClick={(event) => open(userId, event.currentTarget.id)}
                  >
                    {t.openUser}
                  </Button>
                )}
              </th>
              <td data-label={t.role}>{t.states[member.role]}</td>
              <td data-label={t.joined}>
                <DateValue value={member.joinedAt} />
              </td>
              <td data-label={t.status}>{t.states[member.status]}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

export function Users({ initial }: { initial?: User | Home } = {}) {
  const { t, locale } = useI18n();
  const copy = usersCopy[locale];
  const profile = useQueryClient().getQueryData(me.queryKey);
  const [household, setHousehold] = useState(false);
  const [record, setRecord] = useState<User | Home | undefined>(initial);
  const [previous, setPrevious] = useState<{
    record: User | Home;
    origin: string;
  }>();
  const home = record && "householdId" in record ? record : undefined;
  const user = record && "userId" in record ? record : undefined;
  const [action, setAction] = useState<AccountAction>();
  const { panel, origin } = useReveal<HTMLHeadingElement>(action);
  const search = useCommand(lookup);
  const focus = useRef(initial ? "record-title" : "");
  useEffect(() => {
    if (!search.isPending && focus.current) {
      const target = document.getElementById(focus.current);
      const destination =
        target && !target.matches(":disabled")
          ? target
          : document.getElementById("record-title");
      destination?.focus();
      focus.current = "";
    }
  }, [record, search.isPending]);
  const resend = useCommand(manageUser, () => setAction(undefined));
  const change = useCommand(manageUser, (done) => {
    setAction(undefined);
    setRecord((u) => {
      if (!u || !("userId" in u)) return u;
      return {
        ...u,
        sessions: 0,
        status: done === "SUSPEND" ? "SUSPENDED" : "ACTIVE",
      };
    });
  });
  // A verification cooldown must not prevent a security action.
  const command = action === "RESEND_VERIFICATION" ? resend : change;
  const searching =
    search.isPending || search.wait.blocked || command.isPending;
  const blocked = command.isPending || command.wait.blocked;
  const actions: AccountAction[] = [];
  if (user && user.status !== "CLOSED") {
    if (
      profile?.permissions.includes("users.support") &&
      user.status === "ACTIVE"
    ) {
      if (user.sessions) actions.push("REVOKE_SESSIONS");
      if (!user.verified) actions.push("RESEND_VERIFICATION");
    }
    if (
      profile?.permissions.includes("users.moderate") &&
      profile.userId !== user.userId &&
      !user.consoleOwner
    )
      actions.push(user.status === "ACTIVE" ? "SUSPEND" : "REACTIVATE");
  }
  function resetActions() {
    setAction(undefined);
    resend.reset();
    change.reset();
  }
  const router = useRouter();
  const clear = useEffectEvent(() => {
    search.reset();
    resetActions();
    setPrevious(undefined);
    setRecord(undefined);
  });
  useEffect(() => {
    if (!initial) return router.subscribe("onBeforeNavigate", () => clear());
  }, [router, initial]);

  function find(
    query: string,
    byHousehold: boolean,
    options?: { origin: string } | { refresh: true },
  ) {
    if (searching) return;
    resetActions();
    search.mutate(
      { query, household: byHousehold },
      {
        onSuccess(result) {
          if (!options) setPrevious(undefined);
          else if ("origin" in options && record)
            setPrevious({ record, origin: options.origin });
          focus.current = "record-title";
          setRecord(result);
        },
        onError() {
          if (options && "origin" in options) focus.current = options.origin;
        },
      },
    );
  }
  function back() {
    if (!previous) return;
    resetActions();
    search.reset();
    focus.current = previous.origin;
    setRecord(previous.record);
    setPrevious(undefined);
  }
  useTitle(home ? t.household : t.users);
  const plan = record && (
    <Suspense fallback={<LoadingState label={t.loading} layout="list" />}>
      <Plan
        key={home?.householdId ?? user?.userId}
        record={record}
        profile={profile}
        refresh={(id, byHome) => find(id, byHome, { refresh: true })}
      >
        {user && profile?.permissions.includes("payments.read") && (
          <Link
            className="ui-button ui-button--secondary"
            to="/payments"
            state={{ paymentUser: user.userId }}
          >
            <span className="ui-button__label">
              <Icon name="card" />
              {t.payments}
            </span>
          </Link>
        )}
      </Plan>
    </Suspense>
  );
  return (
    <>
      <h1>{home ? t.household : t.users}</h1>
      <section>
        <search>
          <form
            className="assignment"
            onSubmit={(e) => {
              e.preventDefault();
              find(
                String(new FormData(e.currentTarget).get("query")),
                household,
              );
            }}
          >
            <Field
              key={String(household)}
              label={household ? t.homeId : t.lookup}
              name="query"
              required
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              maxLength={254}
            />
            <label>
              {t.by}
              <Select
                value={household ? "home" : "user"}
                onChange={(e) => setHousehold(e.target.value === "home")}
              >
                <option value="user">{t.users}</option>
                <option value="home">{t.household}</option>
              </Select>
            </label>
            <Button type="submit" disabled={searching}>
              {t.search}
            </Button>
          </form>
        </search>
        <RequestError error={search.error} />
        <RetryWait seconds={search.wait.seconds} />
      </section>
      {previous && (
        <Button
          variant="quiet"
          disabled={search.isPending || command.isPending}
          icon="previous"
          onClick={back}
        >
          {"userId" in previous.record ? t.returnUser : t.returnHome}
        </Button>
      )}
      {search.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : home ? (
        <>
          <Household
            home={home}
            busy={searching}
            open={
              profile?.permissions.includes("directory.read")
                ? (id, origin) => find(id, false, { origin })
                : undefined
            }
          />
          <section>{plan}</section>
        </>
      ) : (
        user && (
          <>
            <section>
              <div className="heading">
                <div>
                  <h2 id="record-title" tabIndex={-1}>
                    {user.email}
                  </h2>
                  <p className="record-id">
                    {t.userId} · <span>{user.userId}</span>
                  </p>
                </div>
                <State value={user.status}>{t.states[user.status]}</State>
              </div>
              {plan}
              <div className="record-groups">
                <div>
                  <h3>{copy.account}</h3>
                  <dl>
                    <div>
                      <dt>{t.created}</dt>
                      <dd>
                        <DateValue value={user.createdAt} />
                      </dd>
                    </div>
                    <div>
                      <dt>{t.legal}</dt>
                      <dd>{user.legalVersion ?? "—"}</dd>
                    </div>
                    <div>
                      <dt>{t.accepted}</dt>
                      <dd>
                        <DateValue value={user.acceptedAt} />
                      </dd>
                    </div>
                    <div>
                      <dt>{t.deletion}</dt>
                      <dd>
                        <DateValue value={user.deletionScheduledAt} />
                      </dd>
                    </div>
                  </dl>
                </div>
                <div>
                  <h3>{copy.access}</h3>
                  <dl>
                    <div>
                      <dt>{t.verified}</dt>
                      <dd>{user.verified ? t.yes : t.no}</dd>
                    </div>
                    <div>
                      <dt>{t.lastLogin}</dt>
                      <dd>
                        <DateValue value={user.lastLogin} />
                      </dd>
                    </div>
                    <div>
                      <dt>{t.sessions}</dt>
                      <dd>{user.sessions}</dd>
                    </div>
                    <div>
                      <dt>{t.totp}</dt>
                      <dd>{user.totp ? t.yes : t.no}</dd>
                    </div>
                  </dl>
                </div>
              </div>
            </section>
            <section>
              <h2>
                {t.households} ({user.households.length})
              </h2>
              {user.households.length ? (
                <div className="choices">
                  {user.households.map((h, i) => (
                    <Button
                      key={h.householdId}
                      disabled={searching}
                      variant="secondary"
                      icon="household"
                      id={"home-" + i}
                      onClick={(event) =>
                        find(h.householdId, true, {
                          origin: event.currentTarget.id,
                        })
                      }
                    >
                      {h.name}
                    </Button>
                  ))}
                </div>
              ) : (
                <p>{copy.noHomes}</p>
              )}
            </section>
            {(actions.length > 0 || change.isSuccess || resend.isSuccess) && (
              <section>
                <h2 ref={origin} tabIndex={-1}>
                  {copy.actions}
                </h2>
                {action ? (
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      if (!blocked)
                        command.mutate({
                          action,
                          userId: user.userId,
                          reason: String(
                            new FormData(e.currentTarget).get("reason") ?? "",
                          ).trim(),
                        });
                    }}
                  >
                    <h3 ref={panel} tabIndex={-1}>
                      {t.actions[action]} · {user.email}
                    </h3>
                    {action === "SUSPEND" && <p>{t.warning}</p>}
                    {(action === "SUSPEND" || action === "REACTIVATE") && (
                      <Field
                        label={t.reason}
                        name="reason"
                        hint={t.reasonHint}
                        autoComplete="off"
                        required
                        minLength={3}
                        maxLength={120}
                        pattern="[^@]+"
                      />
                    )}
                    <div className="choices">
                      <Button
                        type="submit"
                        variant={action === "SUSPEND" ? "danger" : "primary"}
                        disabled={blocked}
                      >
                        {t.confirmAction}
                      </Button>
                      <Button
                        variant="quiet"
                        disabled={command.isPending}
                        onClick={() => {
                          setAction(undefined);
                          command.reset();
                        }}
                      >
                        {t.cancel}
                      </Button>
                    </div>
                  </form>
                ) : (
                  <div className="choices">
                    {actions.map((key) => (
                      <Button
                        key={key}
                        variant={key === "SUSPEND" ? "danger" : "secondary"}
                        disabled={
                          key === "RESEND_VERIFICATION"
                            ? resend.wait.blocked
                            : change.wait.blocked
                        }
                        onClick={() => {
                          resend.reset();
                          change.reset();
                          setAction(key);
                        }}
                      >
                        {t.actions[key]}
                      </Button>
                    ))}
                  </div>
                )}
                <p role="status">
                  {(change.isSuccess || resend.isSuccess) && t.completed}
                </p>
                <RequestError error={command.error} />
                <RetryWait
                  seconds={Math.max(resend.wait.seconds, change.wait.seconds)}
                />
              </section>
            )}
          </>
        )
      )}
    </>
  );
}
