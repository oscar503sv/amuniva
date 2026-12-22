import { Button, LoadingState } from "@amuniva/ui";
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
import { lazy, Suspense, useEffect } from "react";
import { logout } from "./lib/commands";
import { useI18n } from "./lib/i18n";
import { me } from "./lib/queries";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

import { Dashboard } from "./dashboard";
import { Roles, Audit } from "./administration";

const Login = lazy(async () => ({ default: (await import("./login")).Login }));

function Access() {
  const { t } = useI18n();
  const client = useQueryClient();
  const session = useQuery(me);
  const navigate = useNavigate();
  const path = useLocation({ select: (l) => l.pathname });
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
  if (!session.data)
    return (
      <Suspense fallback={<LoadingState label={t.loading} layout="page" />}>
        <Login />
      </Suspense>
    );
  const { permissions, role } = session.data;
  const canManage = permissions.includes("roles.manage");
  const canRead = permissions.includes("audit.read");
  const directory = permissions.includes("directory.read");
  const beta = permissions.includes("beta.manage");
  const tickets = permissions.includes("tickets.read");
  const denied =
    (path === "/invitations" && !beta) ||
    (path === "/support" && !tickets) ||
    (path === "/users" && !directory) ||
    (path === "/roles" && !canManage) ||
    (path === "/audit" && !canRead);
  return (
    <>
      <nav aria-label={t.console}>
        <Link to="/">{t.home}</Link>
        {beta && <Link to="/invitations">{t.invitations}</Link>}
        {tickets && <Link to="/support">{t.support}</Link>}
        {directory && <Link to="/users">{t.users}</Link>}
        {canManage && <Link to="/roles">{t.roles}</Link>}
        {canRead && <Link to="/audit">{t.audit}</Link>}
        <Button
          variant="secondary"
          disabled={exit.wait.blocked}
          busy={exit.isPending}
          onClick={() => exit.mutate()}
        >
          {t.logout}
        </Button>
      </nav>
      <RequestError error={exit.error} />
      <RetryWait seconds={exit.wait.seconds} />
      {denied ? (
        <p role="alert">{t.denied}</p>
      ) : path === "/" ? (
        <>
          <div className="heading">
            <h1>{t.panel}</h1>
            <span className="badge">{role}</span>
          </div>
          {permissions.includes("operations.read") && (
            <Dashboard key={session.data.userId} />
          )}
        </>
      ) : (
        <Outlet key={session.data.userId} />
      )}
    </>
  );
}

const root = createRootRoute({
  component: () => (
    <main>
      <Access />
    </main>
  ),
});
const home = createRoute({
  getParentRoute: () => root,
  path: "/",
  component: () => null,
});
const users = createRoute({
  getParentRoute: () => root,
  path: "/users",
  component: lazyRouteComponent(() => import("./users"), "Users"),
});
const support = createRoute({
  getParentRoute: () => root,
  path: "/support",
  component: lazyRouteComponent(() => import("./support"), "Support"),
});
const invitations = createRoute({
  getParentRoute: () => root,
  path: "/invitations",
  component: lazyRouteComponent(() => import("./invitations"), "Invitations"),
});
const assignments = createRoute({
  getParentRoute: () => root,
  path: "/roles",
  component: Roles,
});
const events = createRoute({
  getParentRoute: () => root,
  path: "/audit",
  component: Audit,
});
export function makeRouter() {
  return createRouter({
    routeTree: root.addChildren([
      home,
      support,
      users,
      invitations,
      assignments,
      events,
    ]),
  });
}
