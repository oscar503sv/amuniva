import { Button, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createRootRoute,
  createRouter,
  createRoute,
  Link,
  Outlet,
  useLocation,
  useNavigate,
} from "@tanstack/react-router";
import { useEffect } from "react";
import { logout } from "./lib/commands";
import { useI18n } from "./lib/i18n";
import { me } from "./lib/queries";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";
import { Login } from "./login";
import { Users } from "./users";
import { Roles, Audit } from "./administration";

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
  if (!session.data) return <Login />;
  const { permissions, role } = session.data;
  const canManage = permissions.includes("roles.manage");
  const canRead = permissions.includes("audit.read");
  const directory = permissions.includes("directory.read");
  const denied =
    (path === "/users" && !directory) ||
    (path === "/roles" && !canManage) ||
    (path === "/audit" && !canRead);
  return (
    <>
      <nav aria-label={t.console}>
        <Link to="/">{t.home}</Link>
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
          <h1>{t.access}</h1>
          <section>
            <p>
              {t.role} <strong className="badge">{role}</strong>
            </p>
            <h2>{t.permissions}</h2>
            <ul>
              <li>{t.self}</li>
              {directory && <li>{t.users}</li>}
              {canManage && <li>{t.roles}</li>}
              {canRead && <li>{t.audit}</li>}
            </ul>
          </section>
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
  component: Users,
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
    routeTree: root.addChildren([home, users, assignments, events]),
  });
}
