import { ApiError as ClientError } from "@amuniva/api-client";
import { AccountPage, AccountsPage } from "./features/accounts/accounts";
import { ActivityPage } from "./features/activity/activity";
import { Overview } from "./features/overview";
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  Link,
  Outlet,
  redirect,
  useNavigate,
  useRouter,
  useRouterState,
} from "@tanstack/react-router";
import type { RouterHistory } from "@tanstack/react-router";
import {
  QueryCache,
  MutationCache,
  QueryClient,
  QueryClientProvider,
  useQueryClient,
} from "@tanstack/react-query";
import { Alert, AppShell, Button, Card, Skeleton } from "@amuniva/ui";
import { useEffect, useRef, useState } from "react";
import { AuthPage, Brand, LanguageControl, PublicLayout } from "./auth";
import { MovementFormPage } from "./features/movement-form/MovementFormPage";
import { postAuth } from "./lib/api";
import type { Profile } from "./lib/api";
import { errorMessage } from "./lib/errors";
import { I18n, useI18n } from "./lib/i18n";
import type { Locale, Message } from "./lib/messages";
import { isUnauthenticated, profileQuery } from "./lib/profile";
import { clearSessionCache } from "./lib/session-cache";

type Context = {
  queryClient: QueryClient;
  initialLocale: Locale;
  getToken: () => string | undefined;
  clearToken: () => void;
};

const root = createRootRouteWithContext<Context>()({
  component: Root,
  notFoundComponent: NotFound,
});

function Root() {
  const { queryClient, initialLocale } = root.useRouteContext();
  const activeLocale = useRouterState({
    select: (state) => {
      for (const match of state.matches) {
        const data = match.loaderData as
          { preferredLocale?: Locale } | undefined;
        if (data?.preferredLocale) return data.preferredLocale;
      }
      return undefined;
    },
  });
  return (
    <QueryClientProvider client={queryClient}>
      <I18n initial={activeLocale ?? initialLocale}>
        <RouteTitle />
        <Outlet />
      </I18n>
    </QueryClientProvider>
  );
}

const index = createRoute({
  getParentRoute: () => root,
  path: "/",
  beforeLoad: () => {
    throw redirect({ to: "/app", replace: true });
  },
});

const publicRoutes = createRoute({
  getParentRoute: () => root,
  id: "public",
  component: () => (
    <PublicLayout>
      <Outlet />
    </PublicLayout>
  ),
});

const login = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/login",
  component: () => <AuthPage key="login" mode="login" />,
});

const register = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/register",
  component: () => <AuthPage key="register" mode="register" />,
});

const forgot = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/forgot-password",
  component: () => <AuthPage key="forgot" mode="forgot" />,
});

const verify = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/verify-email",
  component: function Verify() {
    const { getToken, clearToken } = verify.useRouteContext();
    return (
      <AuthPage
        key="verify"
        mode="verify"
        getToken={getToken}
        clearToken={clearToken}
      />
    );
  },
});

const reset = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/reset-password",
  component: function Reset() {
    const { getToken, clearToken } = reset.useRouteContext();
    return (
      <AuthPage
        key="reset"
        mode="reset"
        getToken={getToken}
        clearToken={clearToken}
      />
    );
  },
});

export const app = createRoute({
  getParentRoute: () => root,
  path: "/app",
  loader: async ({ context: { queryClient } }): Promise<Profile> => {
    try {
      return await queryClient.fetchQuery(profileQuery);
    } catch (error) {
      if (!isUnauthenticated(error)) throw error;
      await clearSessionCache(queryClient);
      throw redirect({ to: "/login", replace: true });
    }
  },
  gcTime: 0,
  pendingMs: 0,
  pendingMinMs: 0,
  pendingComponent: ProfilePending,
  errorComponent: ProfileError,
  component: ProfilePage,
});

const overview = createRoute({
  getParentRoute: () => app,
  path: "/",
  component: Dashboard,
});

const accounts = createRoute({
  getParentRoute: () => app,
  path: "accounts",
  validateSearch: (search: Record<string, unknown>) => ({
    status: (search.status === "ARCHIVED" ? "ARCHIVED" : undefined) as
      "ARCHIVED" | undefined,
  }),
  component: function AccountsRoute() {
    const { status } = accounts.useSearch();
    const navigate = accounts.useNavigate();
    return (
      <AccountsPage
        archived={status === "ARCHIVED"}
        onStatus={(archived) =>
          void navigate({
            search: { status: archived ? "ARCHIVED" : undefined },
          })
        }
      />
    );
  },
});

const account = createRoute({
  getParentRoute: () => app,
  path: "accounts/$accountId",
  component: function AccountRoute() {
    const { accountId } = account.useParams();
    const { timeZone } = app.useLoaderData();
    return <AccountPage accountId={accountId} timeZone={timeZone} />;
  },
});

const activity = createRoute({
  getParentRoute: () => app,
  path: "activity",
  component: function ActivityRoute() {
    const { timeZone } = app.useLoaderData();
    return <ActivityPage timeZone={timeZone} />;
  },
});

function RouteTitle() {
  const { t } = useI18n();
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  useEffect(() => {
    const titles: Record<string, Message> = {
      "/login": "login",
      "/register": "register",
      "/forgot-password": "forgotTitle",
      "/verify-email": "verify",
      "/reset-password": "reset",
      "/app": "personal",
      "/app/accounts": "accounts",
      "/app/activity": "activity",
      "/app/movements/new": "movementTitle",
    };
    const title = pathname.startsWith("/app/accounts/")
      ? "accounts"
      : Object.hasOwn(titles, pathname)
        ? titles[pathname]
        : undefined;
    document.title = title ? `${t[title]} · ${t.brand}` : t.brand;
  }, [pathname, t]);
  return null;
}

function NotFound() {
  const { t } = useI18n();
  return (
    <PublicLayout>
      <h1>{t.notFound}</h1>
      <p className="page-description">{t.notFoundIntro}</p>
      <Link to="/">{t.home}</Link>
    </PublicLayout>
  );
}

function ProfilePending() {
  const { t } = useI18n();
  return (
    <PublicLayout>
      <div role="status" className="loading-card">
        <p>{t.loading}</p>
        <Skeleton />
        <Skeleton />
      </div>
    </PublicLayout>
  );
}

function ProfileError({ error }: { error: unknown }) {
  const router = useRouter();
  const { t } = useI18n();
  return (
    <PublicLayout>
      <h1>{t.personal}</h1>
      <Alert>{t[errorMessage(error)]}</Alert>
      <div className="auth-links">
        <Button variant="secondary" onClick={() => void router.invalidate()}>
          {t.retry}
        </Button>
        <Link to="/login">{t.login}</Link>
      </div>
    </PublicLayout>
  );
}

function ProfilePage() {
  const router = useRouter();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { t } = useI18n();
  const sending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Message>();

  async function logout() {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setFailure(undefined);
    try {
      await postAuth("logout");
      await navigate({ to: "/login", replace: true });
      await clearSessionCache(queryClient);
      router.clearCache();
    } catch (error) {
      setFailure(errorMessage(error));
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  return (
    <AppShell
      brand={<Brand />}
      navigationLabel={t.navigation}
      skipLabel={t.skip}
      navigation={
        <>
          <Link to="/app" activeOptions={{ exact: true }} className="home-link">
            <span aria-hidden="true" className="home-icon" />
            {t.home}
          </Link>
          <Link
            to="/app/accounts"
            search={{ status: undefined }}
            activeOptions={{ includeSearch: false }}
            className="home-link"
          >
            {t.accounts}
          </Link>
          <Link to="/app/activity" className="home-link">
            {t.activity}
          </Link>
        </>
      }
      actions={
        <div className="header-actions">
          <LanguageControl />
          <Button variant="secondary" busy={busy} onClick={() => void logout()}>
            {t.logout}
          </Button>
        </div>
      }
    >
      <div className="dashboard route-enter">
        <Alert>{failure ? t[failure] : undefined}</Alert>
        <Outlet />
      </div>
    </AppShell>
  );
}

function Dashboard() {
  const profile = app.useLoaderData();
  const { t } = useI18n();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, []);
  return (
    <>
      <h1 ref={heading} tabIndex={-1}>
        {t.personal}
      </h1>
      <div className="dashboard-grid">
        <Card className="overview-card">
          <h2>{t.overview}</h2>
          <Overview timeZone={profile.timeZone} />
        </Card>
        <Card className="profile-card">
          <h2>{t.profile}</h2>
          {profile.displayName && (
            <p>
              <strong>{profile.displayName}</strong>
            </p>
          )}
          <p>{profile.email}</p>
          <p className="email-status">
            {profile.emailVerified ? t.verifiedEmail : t.pendingEmail}
          </p>
          <dl>
            <dt>{t.timeZone}</dt>
            <dd>{profile.timeZone}</dd>
          </dl>
        </Card>
      </div>
    </>
  );
}

const movementNew = createRoute({
  getParentRoute: () => root,
  path: "/app/movements/new",
  validateSearch: (search: Record<string, unknown>) => ({
    ...(typeof search.type === "string" ? { type: search.type } : {}),
    ...(typeof search.accountId === "string"
      ? { accountId: search.accountId }
      : {}),
  }),
  loader: async ({ context: { queryClient } }): Promise<Profile> => {
    try {
      return await queryClient.fetchQuery(profileQuery);
    } catch (error) {
      if (!isUnauthenticated(error)) throw error;
      await clearSessionCache(queryClient);
      throw redirect({ to: "/login", replace: true });
    }
  },
  gcTime: 0,
  pendingMs: 0,
  pendingMinMs: 0,
  pendingComponent: ProfilePending,
  errorComponent: ProfileError,
  component: MovementNewPage,
});

function MovementNewPage() {
  const profile = movementNew.useLoaderData();
  const search = movementNew.useSearch();
  return (
    <MovementFormPage
      profile={profile}
      initialType={search.type}
      initialAccountId={search.accountId}
    />
  );
}

const routeTree = root.addChildren([
  index,
  publicRoutes.addChildren([login, register, forgot, verify, reset]),
  app.addChildren([overview, accounts, account, activity]),
  movementNew,
]);

export function makeRouter(
  initialLocale: Locale,
  history?: RouterHistory,
  linkToken?: { path: string; token: string },
) {
  const linkPath = linkToken?.path;
  let token = linkToken?.token;
  const clearToken = () => {
    token = undefined;
  };
  let redirecting = false;
  async function handleSessionError(error: unknown): Promise<void> {
    if (
      !(error instanceof ClientError) ||
      (error.status !== 401 && error.code !== "UNAUTHENTICATED") ||
      redirecting ||
      !router.state.matches.some((match) => match.routeId === app.id)
    )
      return;
    redirecting = true;
    try {
      await router.navigate({ to: "/login", replace: true });
    } finally {
      await clearSessionCache(queryClient);
      router.clearCache();
      redirecting = false;
    }
  }
  const queryClient = new QueryClient({
    queryCache: new QueryCache({
      onError: (error) => void handleSessionError(error),
    }),
    mutationCache: new MutationCache({
      onError: (error) => void handleSessionError(error),
    }),
  });
  const router = createRouter({
    routeTree,
    history,
    context: {
      queryClient,
      initialLocale,
      getToken: () => token,
      clearToken,
    },
  });
  router.subscribe("onResolved", ({ toLocation }) => {
    if (toLocation.pathname !== linkPath) clearToken();
  });
  return router;
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof makeRouter>;
  }
}
