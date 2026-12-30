import { Button, Icon, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createRootRoute,
  createRouter,
  createRoute,
  Link,
  lazyRouteComponent,
  Outlet,
  useLocation,
  useNavigate,
} from "@tanstack/react-router";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { logout } from "./lib/commands";
import { useI18n, useTitle } from "./lib/i18n";
import { me } from "./lib/queries";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

import { ticketFilters, invitationFilters } from "./lib/filters";
import type { ApiSchemas } from "@amuniva/api-client";

const sections = [
  ["/", "home", "home", "operations.read"],
  ["/invitations", "invitations", "mail", "beta.manage"],
  ["/support", "support", "inbox", "tickets.read"],
  ["/payments", "payments", "card", "payments.read"],
  ["/users", "users", "household", "directory.read"],
  ["/roles", "roles", "lock", "roles.manage"],
  ["/audit", "audit", "activity", "audit.read"],
] as const;

function Navigation({
  profile,
  path,
}: {
  profile: ApiSchemas["ConsoleProfile"];
  path: string;
}) {
  const { t } = useI18n();
  const [expanded, show] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  function escape(event: React.KeyboardEvent) {
    if (event.key === "Escape" && expanded) {
      show(false);
      trigger.current?.focus();
    }
  }
  return (
    <nav aria-label={t.console}>
      <button
        ref={trigger}
        onKeyDown={escape}
        className="menu"
        type="button"
        aria-controls="sections"
        aria-expanded={expanded}
        onClick={() => show(!expanded)}
      >
        <Icon name={expanded ? "close" : "menu"} />
        {t.menu}
      </button>
      <div id="sections">
        {sections.map(
          ([to, label, icon, permission]) =>
            profile.permissions.includes(permission) && (
              <Link
                key={to}
                to={to}
                onKeyDown={escape}
                aria-current={path === to ? "page" : undefined}
                activeOptions={{ exact: to === "/", includeSearch: false }}
                onClick={() => show(false)}
              >
                <Icon name={icon} />
                {t[label]}
              </Link>
            ),
        )}
      </div>
    </nav>
  );
}

function Workspace({ profile }: { profile: ApiSchemas["ConsoleProfile"] }) {
  const { t } = useI18n();
  const path = useLocation({ select: (l) => l.pathname });
  const current = sections.find(
    ([to]) => path === to || path.startsWith(to + "/"),
  );
  const allowed = current && profile.permissions.includes(current[3]);
  useTitle(
    !allowed
      ? t.denied
      : path === "/"
        ? t.panel
        : path.startsWith("/support/")
          ? t.caseTitle
          : t[current[1]],
  );
  const main = useRef<HTMLElement>(null);
  const previousPath = useRef(path);
  useEffect(() => {
    if (path === previousPath.current) return;
    previousPath.current = path;
    main.current?.focus({ preventScroll: true });
  }, [path]);
  return (
    <div className="workspace">
      <Navigation profile={profile} path={current?.[0] ?? ""} key={path} />
      <main ref={main} id="content" tabIndex={-1}>
        {allowed ? <Outlet /> : <p role="alert">{t.denied}</p>}
      </main>
    </div>
  );
}

const Login = lazy(async () => ({ default: (await import("./login")).Login }));

function Access() {
  const { t, locale, toggle } = useI18n();
  const client = useQueryClient();
  const session = useQuery(me);
  const navigate = useNavigate();

  // Recheck after inactivity without a polling loop that would keep the session alive.
  useEffect(() => {
    if (!session.data) return;
    const timer = setTimeout(
      () => {
        void client.invalidateQueries({ queryKey: me.queryKey });
      },
      15 * 60 * 1000,
    );
    return () => clearTimeout(timer);
  }, [client, session.data, session.dataUpdatedAt]);
  const exit = useCommand(logout, async () => {
    await client.cancelQueries();
    client.clear();
    client.setQueryData(me.queryKey, null);
    await navigate({ to: "/", replace: true });
  });
  if (session.isPending)
    return <LoadingState label={t.loading} layout="page" />;
  if (session.isError)
    return <RequestError error={session.error} retry={session.refetch} />;
  const profile = session.data;
  return (
    <>
      {profile && (
        <a className="skip" href="#content">
          {t.skip}
        </a>
      )}
      <header className="topbar">
        <div>
          <strong>{t.brand}</strong>
          <span>{t.console}</span>
        </div>
        <button
          type="button"
          lang={locale === "es" ? "en" : "es"}
          onClick={toggle}
        >
          <Icon name="globe" />
          {t.lang}
        </button>
        {profile && (
          <>
            <span className="badge">{profile.role}</span>
            <Button
              icon="logout"
              variant="secondary"
              disabled={exit.wait.blocked}
              busy={exit.isPending}
              onClick={() => exit.mutate()}
            >
              {t.logout}
            </Button>
          </>
        )}
      </header>
      <RequestError error={exit.error} />
      <RetryWait seconds={exit.wait.seconds} />
      {profile ? (
        <Workspace key={profile.userId} profile={profile} />
      ) : (
        <main>
          <Suspense fallback={<LoadingState label={t.loading} layout="page" />}>
            <Login />
          </Suspense>
        </main>
      )}
    </>
  );
}
const root = createRootRoute({ component: Access });
const home = createRoute({
  getParentRoute: () => root,
  path: "/",
  component: lazyRouteComponent(() => import("./dashboard"), "Dashboard"),
});
const users = createRoute({
  getParentRoute: () => root,
  path: "/users",
  component: lazyRouteComponent(() => import("./users"), "Users"),
});
const payments = createRoute({
  getParentRoute: () => root,
  path: "/payments",
  component: lazyRouteComponent(() => import("./payments"), "Payments"),
});
const payment = createRoute({
  getParentRoute: () => root,
  path: "/payments/$paymentId",
  component: lazyRouteComponent(() => import("./payments"), "Payments"),
});
const support = createRoute({
  getParentRoute: () => root,
  path: "/support/$ticketId",
  validateSearch: ticketFilters,
  component: lazyRouteComponent(() => import("./support"), "Support"),
});
const list = createRoute({
  getParentRoute: () => root,
  path: "/support",
  validateSearch: ticketFilters,
  component: lazyRouteComponent(() => import("./support"), "Support"),
});
const invitations = createRoute({
  getParentRoute: () => root,
  path: "/invitations",
  validateSearch: invitationFilters,
  component: lazyRouteComponent(() => import("./invitations"), "Invitations"),
});
const assignments = createRoute({
  getParentRoute: () => root,
  path: "/roles",
  component: lazyRouteComponent(() => import("./administration"), "Roles"),
});
const events = createRoute({
  getParentRoute: () => root,
  path: "/audit",
  component: lazyRouteComponent(() => import("./administration"), "Audit"),
});
export function makeRouter() {
  return createRouter({
    defaultPendingComponent: Pending,
    routeTree: root.addChildren([
      home,
      list,
      support,
      payments,
      payment,
      users,
      invitations,
      assignments,
      events,
    ]),
  });
}

function Pending() {
  const { t } = useI18n();
  return <LoadingState layout="page" label={t.loading} />;
}
