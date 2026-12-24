import type { ApiSchemas } from "@amuniva/api-client";
import { Button, Field, LoadingState, Select } from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useState } from "react";
import { BackLink, State } from "./common";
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
  open?: (id: string) => void;
  busy: boolean;
}) {
  const { t } = useI18n();
  return (
    <section>
      <h2>{home.name}</h2>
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
              <td className="member-id" data-label={t.userId}>
                <span>{userId ?? t.deleted}</span>
                {userId && open && (
                  <Button
                    variant="quiet"
                    icon="profile"
                    disabled={busy}
                    aria-label={t.openUser + " · " + userId}
                    onClick={() => open(userId)}
                  >
                    {t.openUser}
                  </Button>
                )}
              </td>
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
  const { t } = useI18n();
  const profile = useQueryClient().getQueryData(me.queryKey);
  const [household, setHousehold] = useState(false);
  const [user, setUser] = useState<User | undefined>(
    initial && "userId" in initial ? initial : undefined,
  );
  const [home, setHome] = useState<Home | undefined>(
    initial && "householdId" in initial ? initial : undefined,
  );
  const [action, setAction] = useState<AccountAction>();
  const search = useCommand<User | Home, { query: string; household: boolean }>(
    lookup,
    (result) => {
      if ("userId" in result) setUser(result);
      else setHome(result);
    },
  );
  const resend = useCommand(manageUser, () => setAction(undefined));
  const change = useCommand(manageUser, (done) => {
    setAction(undefined);
    setUser((u) => {
      if (!u) return u;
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
  function find(query: string, byHousehold: boolean, keepUser = false) {
    if (searching) return;
    setHome(undefined);
    if (!keepUser) setUser(undefined);
    setAction(undefined);
    resend.reset();
    change.reset();
    search.mutate({ query, household: byHousehold });
  }
  const record = home ?? user;
  useTitle(home ? t.household : t.users);
  const plan = record && (
    <Suspense fallback={<LoadingState label={t.loading} layout="list" />}>
      <Plan
        key={home?.householdId ?? user?.userId}
        record={record}
        profile={profile}
        refresh={(id, byHome) => find(id, byHome, byHome)}
      />
    </Suspense>
  );
  return (
    <>
      {!initial && <BackLink destination="/" />}
      <h1>{home ? t.household : t.users}</h1>
      <section>
        <form
          className="assignment"
          onSubmit={(e) => {
            e.preventDefault();
            find(String(new FormData(e.currentTarget).get("query")), household);
          }}
        >
          <Field
            key={String(household)}
            label={household ? t.homeId : t.lookup}
            name="query"
            required
            autoComplete="off"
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
        <RequestError error={search.error} />
        <RetryWait seconds={search.wait.seconds} />
      </section>
      {search.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : home ? (
        <>
          {user && (
            <Button variant="quiet" onClick={() => setHome(undefined)}>
              ← {t.returnUser}
            </Button>
          )}
          <Household
            home={home}
            busy={searching}
            open={
              profile?.permissions.includes("directory.read")
                ? (id) => find(id, false)
                : undefined
            }
          />
          <section>{plan}</section>
        </>
      ) : (
        user && (
          <section>
            <h2>{user.email}</h2>
            {plan}
            <dl className="facts">
              <div>
                <dt>{t.userId}</dt>
                <dd>{user.userId}</dd>
              </div>
              <div>
                <dt>{t.status}</dt>
                <dd>
                  <State value={user.status}>{t.states[user.status]}</State>
                </dd>
              </div>
              <div>
                <dt>{t.created}</dt>
                <dd>
                  <DateValue value={user.createdAt} />
                </dd>
              </div>
              <div>
                <dt>{t.deletion}</dt>
                <dd>
                  <DateValue value={user.deletionScheduledAt} />
                </dd>
              </div>
              <div>
                <dt>{t.verified}</dt>
                <dd>{user.verified ? t.yes : t.no}</dd>
              </div>
              <div>
                <dt>{t.totp}</dt>
                <dd>{user.totp ? t.yes : t.no}</dd>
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
                <dt>{t.legal}</dt>
                <dd>{user.legalVersion ?? "—"}</dd>
              </div>
              <div>
                <dt>{t.accepted}</dt>
                <dd>
                  <DateValue value={user.acceptedAt} />
                </dd>
              </div>
            </dl>
            <h3>
              {t.households} ({user.households.length})
            </h3>
            <div className="choices">
              {user.households.map((h) => (
                <Button
                  key={h.householdId}
                  disabled={searching}
                  variant="secondary"
                  onClick={() => find(h.householdId, true, true)}
                >
                  {h.name}
                </Button>
              ))}
            </div>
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
                <h3>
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
            {(change.isSuccess || resend.isSuccess) && (
              <p role="status">{t.completed}</p>
            )}
            <RequestError error={command.error} />
            <RetryWait
              seconds={Math.max(resend.wait.seconds, change.wait.seconds)}
            />
          </section>
        )
      )}
    </>
  );
}
