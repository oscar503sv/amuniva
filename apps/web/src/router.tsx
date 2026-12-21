import {
  watchHouseholdAccess,
  publishRevocation,
  revokeHousehold,
} from "./lib/household-revocation";
import { sharedExpenseKeys } from "./lib/queries/shared-expenses";
import { spacesKey, useHouseholdSpace } from "./lib/queries/spaces";
import {
  FormerBalances,
  HouseholdBalancesPage,
} from "./features/settlements/balances";
import { HouseholdPage } from "./features/household/household-page";
import {
  HouseholdInvitationPage,
  invitationTokenStorageKey,
} from "./features/household/invitation-page";
import { GoalsPage } from "./features/goals/goals-page";
import {
  InvalidSharedExpense,
  SharedExpenseDetailPage,
} from "./features/shared-expenses/expense-detail-page";
import { SharedExpensesPage } from "./features/shared-expenses/expenses-page";
import { SharedExpenseInboxPage } from "./features/shared-expenses/inbox-page";
import { PrivacyProvider } from "./lib/privacy";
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
import { AppNavigation } from "./layout/app-navigation";
import { PageHeader } from "./layout/page-header";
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
import { Alert, Avatar, Button, Card, Icon, LoadingState } from "@amuniva/ui";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { AuthPage, LanguageControl, PublicLayout } from "./auth";
import { MovementFormPage } from "./features/movement-form/MovementFormPage";
import { postAuth, updatePreferredLocale } from "./lib/api";
import type { Profile } from "./lib/api";
import { RequestError } from "./lib/request-error";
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
  validateSearch: (
    search: Record<string, unknown>,
  ): {
    redirect?: "/household-invitations";
  } => ({
    redirect:
      search.redirect === "/household-invitations"
        ? "/household-invitations"
        : undefined,
  }),
  component: function Login() {
    const { redirect } = login.useSearch();
    return <AuthPage key="login" mode="login" redirectTo={redirect} />;
  },
});

const householdInvitation = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/household-invitations",
  loader: async ({ context: { queryClient, getToken } }): Promise<Profile> => {
    try {
      return await queryClient.fetchQuery(profileQuery);
    } catch (error) {
      if (isUnauthenticated(error)) {
        const token = getToken();
        if (token) {
          try {
            window.sessionStorage.setItem(invitationTokenStorageKey, token);
          } catch {
            // Ignore storage failures; the link remains unusable without a session.
          }
        }
        throw redirect({
          to: "/login",
          search: { redirect: "/household-invitations" },
          replace: true,
        });
      }
      throw error;
    }
  },
  errorComponent: function InvitationError({ error }) {
    const router = useRouter();
    return <RequestError error={error} onRetry={() => router.invalidate()} />;
  },
  component: function HouseholdInvitationRoute() {
    const { getToken, clearToken } = householdInvitation.useRouteContext();
    const profile = householdInvitation.useLoaderData();
    return (
      <HouseholdInvitationPage
        profile={profile}
        getToken={getToken}
        clearToken={clearToken}
      />
    );
  },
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
  validateSearch: (
    search: Record<string, unknown>,
  ): { status?: "ARCHIVED"; create?: true } => ({
    create: search.create === true ? true : undefined,
    status: (search.status === "ARCHIVED" ? "ARCHIVED" : undefined) as
      "ARCHIVED" | undefined,
  }),
  component: function AccountsRoute() {
    const { status, create } = accounts.useSearch();
    const navigate = accounts.useNavigate();
    const { timeZone } = useCurrentProfile();
    return (
      <AccountsPage
        create={create}
        archived={status === "ARCHIVED"}
        timeZone={timeZone}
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
  validateSearch: (
    search: Record<string, unknown>,
  ): {
    movementId?: string;
    categoryId?: string;
    from?: string;
    to?: string;
  } => ({
    movementId:
      typeof search.movementId === "string" &&
      /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(search.movementId)
        ? search.movementId.toLowerCase()
        : undefined,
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
    const { movementId, ...filters } = activity.useSearch();
    return (
      <ActivityPage
        key={JSON.stringify([movementId, filters])}
        timeZone={timeZone}
        initialFilters={filters}
        initialMovementId={movementId}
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

const household = createRoute({
  getParentRoute: () => app,
  path: "household",
  component: function HouseholdRoute() {
    const profile = useCurrentProfile();
    return (
      <HouseholdPage
        timeZone={profile.timeZone}
        emailVerified={profile.emailVerified}
      />
    );
  },
});

const uuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const sharedExpenses = createRoute({
  getParentRoute: () => app,
  path: "household/expenses",
  component: function SharedExpensesRoute() {
    const { timeZone } = useCurrentProfile();
    return <SharedExpensesPage timeZone={timeZone} />;
  },
});

const sharedExpenseDetail = createRoute({
  getParentRoute: () => app,
  path: "household/expenses/$expenseId",
  component: function SharedExpenseDetailRoute() {
    const { expenseId } = sharedExpenseDetail.useParams();
    const { timeZone } = useCurrentProfile();
    return uuidPattern.test(expenseId) ? (
      <SharedExpenseDetailPage expenseId={expenseId} timeZone={timeZone} />
    ) : (
      <InvalidSharedExpense />
    );
  },
});

const householdBalances = createRoute({
  getParentRoute: () => app,
  path: "household/balances",
  component: function HouseholdBalancesRoute() {
    return <HouseholdBalancesPage timeZone={useCurrentProfile().timeZone} />;
  },
});

const personalInbox = createRoute({
  getParentRoute: () => app,
  path: "inbox",
  component: function PersonalInboxRoute() {
    return <SharedExpenseInboxPage timeZone={useCurrentProfile().timeZone} />;
  },
});

const sharedExpenseInbox = createRoute({
  getParentRoute: () => app,
  path: "household/inbox",
  component: SharedExpenseInboxPage,
});

const goals = createRoute({
  getParentRoute: () => app,
  path: "goals",
  validateSearch: (search: Record<string, unknown>) => ({
    create: search.create === true || search.create === "true" || undefined,
  }),
  component: function GoalsRoute() {
    const { timeZone } = useCurrentProfile();
    return <GoalsPage timeZone={timeZone} create={goals.useSearch().create} />;
  },
});

const goalDetail = createRoute({
  getParentRoute: () => app,
  path: "goals/$goalId",
  component: function GoalDetailRoute() {
    const { timeZone } = useCurrentProfile();
    const { goalId } = goalDetail.useParams();
    return <GoalsPage goalId={goalId} timeZone={timeZone} />;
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
    const titles = new Map<string, Message>([
      ["/login", "login"],
      ["/register", "register"],
      ["/forgot-password", "forgotTitle"],
      ["/verify-email", "verify"],
      ["/reset-password", "reset"],
      ["/household-invitations", "invitationPreviewTitle"],
      ["/app", "personal"],
      ["/app/accounts", "accounts"],
      ["/app/activity", "activity"],
      ["/app/budgets", "budgets"],
      ["/app/goals", "goals"],
      ["/app/household", "household"],
      ["/app/household/expenses", "sharedExpenses"],
      ["/app/household/inbox", "sharedInbox"],
      ["/app/household/balances", "balances"],
      ["/app/inbox", "settlementInbox"],
      ["/app/payments", "payments"],
      ["/app/movements/new", "movementTitle"],
      ["/app/settings/profile", "profileSettings"],
    ]);
    const title = pathname.startsWith("/app/accounts/")
      ? "accounts"
      : pathname.startsWith("/app/goals/")
        ? "goals"
        : pathname.startsWith("/app/household/expenses/")
          ? "sharedExpenseDetail"
          : (titles.get(pathname) ?? "notFound");
    document.title = `${t[title]} · ${t.brand}`;
  }, [locale, pathname, t]);
  return null;
}

function NotFound() {
  const { t } = useI18n();
  return (
    <PublicLayout>
      <PageHeader>{t.notFound}</PageHeader>
      <p className="page-description">{t.notFoundIntro}</p>
      <Link to="/">{t.home}</Link>
    </PublicLayout>
  );
}

function ProfilePending() {
  const { t } = useI18n();
  return (
    <PublicLayout>
      <h1>{t.personal}</h1>
      <LoadingState label={t.loading} />
    </PublicLayout>
  );
}

function ProfileError({ error }: { error: unknown }) {
  const router = useRouter();
  const { t } = useI18n();
  return (
    <PublicLayout>
      <PageHeader>{t.personal}</PageHeader>
      <RequestError error={error} onRetry={() => router.invalidate()} />
      <div className="auth-links">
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
  const [membershipLostPath, setMembershipLostPath] = useState<string>();
  const household = useHouseholdSpace();
  const menuId = useId();
  const accountMenu = useRef<HTMLDetailsElement>(null);
  const attachAccountMenu = useCallback((menu: HTMLDetailsElement | null) => {
    accountMenu.current = menu;
    function closeOnEscape(event: KeyboardEvent) {
      if (event.key !== "Escape" || !menu?.open) return;
      event.preventDefault();
      event.stopPropagation();
      menu.open = false;
      menu.querySelector("summary")?.focus();
    }
    menu?.addEventListener("keydown", closeOnEscape);
    return () => menu?.removeEventListener("keydown", closeOnEscape);
  }, []);
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  const showMembershipLost = membershipLostPath === pathname && !household.data;
  if (membershipLostPath && !showMembershipLost)
    setMembershipLostPath(undefined);
  useEffect(() => {
    if (accountMenu.current) accountMenu.current.open = false;
  }, [pathname]);
  useEffect(() => {
    return watchHouseholdAccess(
      queryClient,
      (spaceId) => {
        void (async () => {
          await revokeHousehold(queryClient, spaceId);
          const path = router.state.location.pathname;
          if (path === "/app/household" || path.startsWith("/app/household/")) {
            await navigate({ to: "/app", replace: true });
          }
          setMembershipLostPath(router.state.location.pathname);
        })();
      },
      () => {
        void (async () => {
          await navigate({ to: "/login", replace: true });
          await clearSessionCache(queryClient);
          router.clearCache();
        })();
      },
    );
  }, [navigate, queryClient, router]);

  useEffect(() => {
    function revalidate() {
      if (document.visibilityState !== "visible") return;
      void queryClient.invalidateQueries(
        { queryKey: spacesKey },
        { cancelRefetch: false },
      );
      void queryClient.invalidateQueries(
        { queryKey: sharedExpenseKeys.inbox },
        { cancelRefetch: false },
      );
    }
    window.addEventListener("focus", revalidate);
    document.addEventListener("visibilitychange", revalidate);
    return () => {
      window.removeEventListener("focus", revalidate);
      document.removeEventListener("visibilitychange", revalidate);
    };
  }, [queryClient]);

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
      publishRevocation(null);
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
      <PrivacyProvider
        key={profile.email}
        defaultHidden={profile.hideAmountsByDefault ?? false}
      >
        <AppNavigation
          timeZone={profile.timeZone}
          remindersEnabled={profile.remindersEnabled !== false}
          emailVerified={profile.emailVerified}
          userMenu={
            <details className="account-menu" ref={attachAccountMenu}>
              <summary aria-labelledby={`${menuId}-label ${menuId}-identity`}>
                <span className="visually-hidden" id={`${menuId}-label`}>
                  {t.accountMenu}
                </span>
                <Avatar
                  size="sm"
                  displayName={profile.displayName}
                  email={profile.email}
                  icon={profile.avatarIcon}
                  color={profile.avatarColor}
                />
                <span
                  className="account-menu-identity"
                  id={`${menuId}-identity`}
                >
                  <strong>{userName}</strong>
                  {userName !== profile.email && <span>{profile.email}</span>}
                </span>
                <Icon name="chevronDown" />
              </summary>
              <div className="account-menu-items">
                <Link
                  className="account-menu-link"
                  to="/app/settings/profile"
                  onClick={(event) => {
                    if (accountMenu.current) accountMenu.current.open = false;
                    event.currentTarget.closest("dialog")?.close();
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
          }
        >
          <div className="dashboard">
            <Alert>
              {failure && !logoutWait.wait ? t[failure] : undefined}
            </Alert>
            <RetryWait wait={logoutWait.wait} />
            <div role="status">
              {localeUpdate.isError &&
                !isUnauthenticated(localeUpdate.error) &&
                !localeWait.wait && (
                  <p className="page-description">{t.localeSaveFailed}</p>
                )}
            </div>
            <RetryWait wait={localeWait.wait} />
            <div
              className="household-membership-notice"
              data-visible={showMembershipLost || undefined}
            >
              <div role="status">
                {showMembershipLost ? t.settlementMembershipLost : ""}
              </div>
              {showMembershipLost && (
                <Button
                  variant="quiet"
                  onClick={() => {
                    setMembershipLostPath(undefined);
                    const main = document.getElementById("main-content");
                    (
                      main?.querySelector<HTMLElement>("h1[tabindex]") ?? main
                    )?.focus();
                  }}
                >
                  {t.settlementDismissNotice}
                </Button>
              )}
            </div>
            <Outlet />
          </div>
        </AppNavigation>
      </PrivacyProvider>
    </I18n>
  );
}

function Dashboard() {
  const profile = useCurrentProfile();
  const { t } = useI18n();
  return (
    <>
      <PageHeader>
        {profile.displayName
          ? t.profileGreeting.replace("{name}", () => profile.displayName ?? "")
          : t.personal}
      </PageHeader>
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
            <Avatar
              displayName={profile.displayName}
              email={profile.email}
              icon={profile.avatarIcon}
              color={profile.avatarColor}
            />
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
      <FormerBalances timeZone={profile.timeZone} />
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
  publicRoutes.addChildren([
    login,
    register,
    forgot,
    verify,
    reset,
    householdInvitation,
  ]),
  app.addChildren([
    overview,
    accounts,
    account,
    activity,
    budgets,
    goals,
    goalDetail,
    household,
    sharedExpenses,
    sharedExpenseDetail,
    sharedExpenseInbox,
    householdBalances,
    personalInbox,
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
