import { ApiError as ClientError } from "@amuniva/api-client";
import { AccountPage, AccountsPage } from "./features/accounts/accounts";
import { ActivityPage } from "./features/activity/activity";
import { BudgetsPage } from "./features/budgets/budgets";
import { validateEffectiveDate } from "./features/movement-form/date";
import {
  isCivilDate,
  validOccurrenceRange,
} from "./features/obligations/dates";
import { PaymentsPage } from "./features/obligations/payments-page";
import { RemindersBell } from "./features/obligations/reminders-bell";
import type {
  PaymentsFilters,
  PaymentsTab,
} from "./features/obligations/payments-page";
import {
  ProfileSettings,
  profileEditKey,
} from "./features/profile/profile-page";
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
  useIsMutating,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  Alert,
  AppShell,
  Avatar,
  Button,
  Card,
  Icon,
  LoadingState,
} from "@amuniva/ui";
import { useEffect, useRef, useState } from "react";
import { AuthPage, Brand, LanguageControl, PublicLayout } from "./auth";
import { MovementFormPage } from "./features/movement-form/MovementFormPage";
import { postAuth, updatePreferredLocale } from "./lib/api";
import type { Profile } from "./lib/api";
import { errorMessage } from "./lib/errors";
import { I18n, useI18n } from "./lib/i18n";
import { browserLocale, messages } from "./lib/messages";
import type { Locale, Message } from "./lib/messages";
import { RetryWait, useRetryWait } from "./lib/retry-wait";
import { isUnauthenticated, profileKey, profileQuery } from "./lib/profile";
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
  const hasProfile = app.useMatch({
    shouldThrow: false,
    select: (match) => Boolean(match.loaderData),
  });
  return (
    <QueryClientProvider client={queryClient}>
      <I18n initial={initialLocale}>
        {!hasProfile && <RouteTitle />}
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
    const { timeZone } = useCurrentProfile();
    return <AccountPage accountId={accountId} timeZone={timeZone} />;
  },
});

const activity = createRoute({
  getParentRoute: () => app,
  path: "activity",
  validateSearch: (search: Record<string, unknown>) => ({
    categoryId:
      typeof search.categoryId === "string" &&
      /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(search.categoryId)
        ? search.categoryId
        : undefined,
    from:
      typeof search.from === "string" &&
      !validateEffectiveDate(search.from, "9999-12-31")
        ? search.from
        : undefined,
    to:
      typeof search.to === "string" &&
      !validateEffectiveDate(search.to, "9999-12-31")
        ? search.to
        : undefined,
  }),
  component: function ActivityRoute() {
    const { timeZone } = useCurrentProfile();
    const filters = activity.useSearch();
    return (
      <ActivityPage
        key={JSON.stringify(filters)}
        timeZone={timeZone}
        initialFilters={filters}
      />
    );
  },
});

const budgets = createRoute({
  getParentRoute: () => app,
  path: "budgets",
  component: function BudgetsRoute() {
    const { timeZone } = useCurrentProfile();
    return <BudgetsPage timeZone={timeZone} />;
  },
});

const payments = createRoute({
  getParentRoute: () => app,
  path: "payments",
  validateSearch: (search: Record<string, unknown>) => {
    const tab: PaymentsTab | undefined =
      search.tab === "upcoming" || search.tab === "obligations"
        ? search.tab
        : undefined;
    const status: PaymentsFilters["status"] =
      search.status === "PENDING" ||
      search.status === "PAID" ||
      search.status === "SKIPPED"
        ? search.status
        : undefined;
    const from =
      typeof search.from === "string" && isCivilDate(search.from)
        ? search.from
        : undefined;
    const to =
      typeof search.to === "string" && isCivilDate(search.to)
        ? search.to
        : undefined;
    const rangeValid = from && to ? validOccurrenceRange(from, to) : true;
    const showClosed: "1" | undefined =
      search.showClosed === "1" ? "1" : undefined;
    return {
      tab,
      status,
      showClosed,
      from: rangeValid ? from : undefined,
      to: rangeValid ? to : undefined,
    };
  },
  component: function PaymentsRoute() {
    const { timeZone } = useCurrentProfile();
    const search = payments.useSearch();
    const navigate = payments.useNavigate();
    return (
      <PaymentsPage
        timeZone={timeZone}
        tab={search.tab ?? "upcoming"}
        filters={{
          status: search.status,
          from: search.from,
          to: search.to,
          showClosed: search.showClosed === "1",
        }}
        onTabChange={(tab) =>
          void navigate({
            search: {
              ...search,
              tab: tab === "upcoming" ? undefined : tab,
            },
            replace: true,
          })
        }
        onFiltersChange={(filters) =>
          void navigate({
            search: {
              ...search,
              status: filters.status,
              from: filters.from,
              to: filters.to,
              showClosed: filters.showClosed ? "1" : undefined,
            },
            replace: true,
          })
        }
      />
    );
  },
});

function RouteTitle() {
  const { locale, t } = useI18n();
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  useEffect(() => {
    document.documentElement.lang = locale;
    const titles: Record<string, Message> = {
      "/login": "login",
      "/register": "register",
      "/forgot-password": "forgotTitle",
      "/verify-email": "verify",
      "/reset-password": "reset",
      "/app": "personal",
      "/app/accounts": "accounts",
      "/app/activity": "activity",
      "/app/budgets": "budgets",
      "/app/payments": "payments",
      "/app/movements/new": "movementTitle",
    };
    const title = pathname.startsWith("/app/accounts/")
      ? "accounts"
      : Object.hasOwn(titles, pathname)
        ? titles[pathname]
        : undefined;
    document.title = title ? `${t[title]} · ${t.brand}` : t.brand;
  }, [locale, pathname, t]);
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
      <LoadingState label={t.loading} />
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

function useCurrentProfile() {
  const loaderProfile = app.useLoaderData();
  return useQuery({
    ...profileQuery,
    initialData: loaderProfile,
    staleTime: Infinity,
  }).data;
}

const profileSettings = createRoute({
  getParentRoute: () => app,
  path: "settings/profile",
  component: function ProfileSettingsRoute() {
    return <ProfileSettings profile={useCurrentProfile()} />;
  },
});

function ProfilePage() {
  const router = useRouter();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const profile = useCurrentProfile();
  const editingProfile = useIsMutating({ mutationKey: profileEditKey }) > 0;
  const accountMenu = useRef<HTMLDetailsElement>(null);
  const accountTrigger = useRef<HTMLElement>(null);
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  useEffect(() => {
    if (accountMenu.current) accountMenu.current.open = false;
  }, [pathname]);
  useEffect(() => {
    const menu = accountMenu.current;
    function closeOnEscape(event: KeyboardEvent) {
      if (event.key === "Escape" && menu?.open) {
        menu.open = false;
        accountTrigger.current?.focus();
      }
    }
    menu?.addEventListener("keydown", closeOnEscape);
    return () => menu?.removeEventListener("keydown", closeOnEscape);
  }, []);
  const userName = profile.displayName ?? profile.email;
  const localeWait = useRetryWait();
  const logoutWait = useRetryWait();
  const localeUpdate = useMutation({
    mutationFn: updatePreferredLocale,
    onError: localeWait.block,
  });
  const locale = localeUpdate.isPending
    ? localeUpdate.variables
    : browserLocale(profile.preferredLocale);
  const t = messages[locale];

  function changeLocale(next: Locale) {
    if (
      next === locale ||
      sending.current ||
      editingProfile ||
      localeUpdate.isPending ||
      localeWait.blocked
    )
      return;
    localeWait.clear();
    localeUpdate.mutate(next, {
      onSuccess(updated) {
        void queryClient.cancelQueries({ queryKey: profileKey, exact: true });
        queryClient.setQueryData<Profile>(profileKey, (current) =>
          current
            ? { ...current, preferredLocale: updated.preferredLocale }
            : undefined,
        );
      },
    });
  }

  const sending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Message>();

  async function logout() {
    if (
      sending.current ||
      logoutWait.blocked ||
      localeUpdate.isPending ||
      editingProfile
    )
      return;
    logoutWait.clear();
    sending.current = true;
    setBusy(true);
    setFailure(undefined);
    try {
      await postAuth("logout");
      await navigate({ to: "/login", replace: true });
      await clearSessionCache(queryClient);
      router.clearCache();
    } catch (error) {
      logoutWait.block(error);
      setFailure(errorMessage(error));
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  return (
    <I18n initial={locale}>
      <RouteTitle />
      <AppShell
        brand={<Brand />}
        navigationLabel={t.navigation}
        skipLabel={t.skip}
        navigation={
          <>
            <Link
              to="/app"
              activeOptions={{ exact: true }}
              className="home-link"
            >
              <Icon name="home" />
              {t.home}
            </Link>
            <Link
              to="/app/accounts"
              search={{ status: undefined }}
              activeOptions={{ includeSearch: false }}
              className="home-link"
            >
              <Icon name="wallet" />
              {t.accounts}
            </Link>
            <Link
              to="/app/activity"
              search={{ categoryId: undefined, from: undefined, to: undefined }}
              activeOptions={{ includeSearch: false }}
              className="home-link"
            >
              <Icon name="activity" />
              {t.activity}
            </Link>
            <Link to="/app/budgets" className="home-link">
              <Icon name="budget" />
              {t.budgets}
            </Link>
            <Link
              to="/app/payments"
              search={{
                tab: undefined,
                status: undefined,
                showClosed: undefined,
                from: undefined,
                to: undefined,
              }}
              activeOptions={{ includeSearch: false }}
              className="home-link"
            >
              <Icon name="payments" />
              {t.payments}
            </Link>
            <Link
              to="/app/movements/new"
              className="home-link new-movement-link"
            >
              <Icon name="plus" />
              {t.newMovement}
            </Link>
          </>
        }
        actions={
          <div className="header-actions">
            <RemindersBell
              timeZone={profile.timeZone}
              remindersEnabled={profile.remindersEnabled !== false}
            />
            <details className="account-menu" ref={accountMenu}>
              <summary
                ref={accountTrigger}
                aria-label={`${t.accountMenu}: ${userName}`}
              >
                <Avatar
                  size="sm"
                  displayName={profile.displayName}
                  email={profile.email}
                  icon={profile.avatarIcon}
                  color={profile.avatarColor}
                />
                <span className="account-menu-name">{userName}</span>
                <Icon name="chevronDown" />
              </summary>
              <div className="account-menu-items">
                <Link
                  className="home-link"
                  to="/app/settings/profile"
                  onClick={() => {
                    if (accountMenu.current) accountMenu.current.open = false;
                  }}
                >
                  <Icon name="profile" />
                  {t.profileSettings}
                </Link>
                <LanguageControl
                  onChange={changeLocale}
                  disabled={
                    busy ||
                    editingProfile ||
                    localeUpdate.isPending ||
                    localeWait.blocked
                  }
                />
                <Button
                  variant="quiet"
                  icon="logout"
                  aria-label={t.logout}
                  busy={busy}
                  disabled={
                    editingProfile ||
                    localeUpdate.isPending ||
                    logoutWait.blocked
                  }
                  onClick={() => void logout()}
                >
                  {t.logout}
                </Button>
              </div>
            </details>
          </div>
        }
      >
        <div className="dashboard route-enter">
          <Alert>{failure && !logoutWait.wait ? t[failure] : undefined}</Alert>
          <RetryWait wait={logoutWait.wait} />
          <div role="status">
            {localeUpdate.isError &&
              !isUnauthenticated(localeUpdate.error) &&
              !localeWait.wait && (
                <p className="page-description">{t.localeSaveFailed}</p>
              )}
          </div>
          <RetryWait wait={localeWait.wait} />
          <Outlet />
        </div>
      </AppShell>
    </I18n>
  );
}

function Dashboard() {
  const profile = useCurrentProfile();
  const { t } = useI18n();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, []);
  return (
    <>
      <h1 ref={heading} tabIndex={-1}>
        {profile.displayName
          ? t.profileGreeting.replace("{name}", () => profile.displayName ?? "")
          : t.personal}
      </h1>
      <div className="dashboard-grid">
        <Card className="overview-card">
          <h2>{t.overview}</h2>
          <Overview
            timeZone={profile.timeZone}
            remindersEnabled={profile.remindersEnabled !== false}
          />
        </Card>
        <Card className="profile-card">
          <h2>
            <Icon name="profile" />
            {t.profile}
          </h2>
          {profile.displayName && (
            <p>
              <strong>{profile.displayName}</strong>
            </p>
          )}
          <p>{profile.email}</p>
          <p className="email-status" data-verified={profile.emailVerified}>
            <Icon name={profile.emailVerified ? "check" : "mail"} />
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
  getParentRoute: () => app,
  path: "movements/new",
  validateSearch: (search: Record<string, unknown>) => ({
    ...(typeof search.type === "string" ? { type: search.type } : {}),
    ...(typeof search.accountId === "string"
      ? { accountId: search.accountId }
      : {}),
  }),
  component: MovementNewPage,
});

function MovementNewPage() {
  const profile = useCurrentProfile();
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
  app.addChildren([
    overview,
    accounts,
    account,
    activity,
    budgets,
    payments,
    movementNew,
    profileSettings,
  ]),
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
      !(
        isUnauthenticated(error) ||
        (error instanceof ClientError &&
          (error.status === 401 || error.code === "UNAUTHENTICATED"))
      ) ||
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
