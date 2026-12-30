import { activityId, budgetSearch } from "./lib/budget-search";
import { createHouseholdRoutes } from "./household-routes";
import { ApiError as ClientError } from "@amuniva/api-client";
import {
  saveInvitationToken,
  invitationRedirect,
} from "./lib/queries/household-invitations";
import { lazyPage, PageLoadError, RoutePending } from "./lib/lazy-page";
import { validateEffectiveDate } from "./lib/effective-date";
import { isCivilDate, validOccurrenceRange } from "./lib/obligation-dates";
import {
  NotFound,
  ProfilePending,
  ProfileError,
  InvitationError,
} from "./layout/public-states";
import type {
  PaymentsFilters,
  PaymentsTab,
} from "./features/obligations/payments-page";
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  Outlet,
  redirect,
} from "@tanstack/react-router";
import type { RouterHistory } from "@tanstack/react-router";
import {
  QueryCache,
  MutationCache,
  QueryClient,
  QueryClientProvider,
  useQuery,
} from "@tanstack/react-query";
import { RouteTitle } from "./layout/route-title";
import { requiresLegal } from "./lib/errors";
import { AuthPage } from "./auth";
import { PublicLayout, TitledPublicLayout } from "./layout/public-layout";
import type { Profile } from "./lib/api";
import { I18n } from "./lib/i18n";
import type { Locale } from "./lib/messages";
import { isUnauthenticated, profileQuery, ProfileChanged } from "./lib/profile";
import { clearSessionCache, sessionGeneration } from "./lib/session-cache";

type Context = {
  queryClient: QueryClient;
  initialLocale: Locale;
  getToken: () => string | undefined;
  clearToken: () => void;
};

const root = createRootRouteWithContext<Context>()({
  component: Root,
  pendingComponent: () => null,
  notFoundComponent: NotFound,
});

function Root() {
  const { queryClient, initialLocale } = root.useRouteContext();
  const invitation = householdInvitation.useMatch({ shouldThrow: false });
  const invitationLocale = invitation?.loaderData?.preferredLocale;
  const gate = acceptance.useMatch({ shouldThrow: false });
  const hasProfile = app.useMatch({
    shouldThrow: false,
    select: (match) => Boolean(match.loaderData),
  });
  return (
    <QueryClientProvider client={queryClient}>
      <I18n key={invitationLocale} initial={invitationLocale ?? initialLocale}>
        {!gate && !hasProfile && <RouteTitle />}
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
  validateSearch: invitationRedirect,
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
      if (error instanceof ProfileChanged) {
        await clearSessionCache(queryClient);
        throw redirect({ to: "/login", replace: true });
      }
      if (isUnauthenticated(error) || requiresLegal(error)) {
        await clearSessionCache(queryClient);
        const token = getToken();
        if (token) {
          saveInvitationToken(token);
        }
        throw redirect({
          to: requiresLegal(error) ? "/legal-acceptance" : "/login",
          search: { redirect: "/household-invitations" },
          replace: true,
        });
      }
      throw error;
    }
  },
  errorComponent: InvitationError,
  component: lazyPage(
    () => import("./features/household/invitation-page"),
    function HouseholdInvitationRoute({ HouseholdInvitationPage }) {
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
  ),
});

const terms = createRoute({
  getParentRoute: () => root,
  path: "/terms",
  component: lazyPage(
    () => import("./legal/document"),
    ({ LegalDocument }) => <LegalDocument kind="terms" />,
  ),
});
const privacy = createRoute({
  getParentRoute: () => root,
  path: "/privacy",
  component: lazyPage(
    () => import("./legal/document"),
    ({ LegalDocument }) => <LegalDocument kind="privacy" />,
  ),
});
const acceptance = createRoute({
  getParentRoute: () => root,
  path: "/legal-acceptance",
  pendingComponent: () => (
    <TitledPublicLayout>
      <RoutePending />
    </TitledPublicLayout>
  ),
  errorComponent: ({ error }) => (
    <TitledPublicLayout>
      <PageLoadError error={error} />
    </TitledPublicLayout>
  ),
  validateSearch: invitationRedirect,
  component: lazyPage(
    () => import("./features/profile/legal-acceptance"),
    function Gate({ LegalAcceptance }) {
      const { redirect } = acceptance.useSearch();
      return <LegalAcceptance destination={redirect ?? "/app"} />;
    },
  ),
});

const register = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/register",
  validateSearch: invitationRedirect,
  component: lazyPage(
    () => import("./registration"),
    ({ Registration }) => <Registration />,
  ),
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

const deletionScheduled = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/account-deletion",
  component: lazyPage(
    () => import("./features/profile/deletion-scheduled"),
    ({ DeletionScheduled }) => <DeletionScheduled />,
  ),
});

const confirmEmailChange = createRoute({
  getParentRoute: () => publicRoutes,
  path: "/confirm-email-change",
  component: lazyPage(
    () => import("./features/profile/confirm-email-change"),
    function ConfirmChange({ ConfirmEmailChange }) {
      const { getToken, clearToken } = confirmEmailChange.useRouteContext();
      return <ConfirmEmailChange getToken={getToken} clearToken={clearToken} />;
    },
  ),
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
  // Intent loads the component chunks only. Revalidate the session on real
  // navigations, including transitions that retain the parent match.
  preload: false,
  shouldReload: true,
  loader: async ({ context: { queryClient } }) => {
    const generation = sessionGeneration(queryClient);
    try {
      const profile = await queryClient.fetchQuery(profileQuery);
      return { profile, generation };
    } catch (error) {
      if (requiresLegal(error)) {
        await clearSessionCache(queryClient);
        throw redirect({ to: "/legal-acceptance", replace: true });
      }
      if (!(error instanceof ProfileChanged) && !isUnauthenticated(error))
        throw error;
      await clearSessionCache(queryClient);
      throw redirect({ to: "/login", replace: true });
    }
  },
  gcTime: 0,
  pendingMs: 0,
  pendingMinMs: 0,
  pendingComponent: ProfilePending,
  errorComponent: ProfileError,
  component: lazyPage(
    () => import("./layout/app-shell"),
    ({ AppShell }) => <AppShell />,
  ),
});

const overview = createRoute({
  getParentRoute: () => app,
  path: "/",
  component: lazyPage(
    () => import("./features/dashboard"),
    ({ Dashboard }) => <Dashboard />,
  ),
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
  component: lazyPage(
    () => import("./features/accounts/accounts"),
    function AccountsRoute({ AccountsPage }) {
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
  ),
});

const account = createRoute({
  getParentRoute: () => app,
  path: "accounts/$accountId",
  component: lazyPage(
    () => import("./features/accounts/accounts"),
    function AccountRoute({ AccountPage }) {
      const { accountId } = account.useParams();
      const { timeZone } = useCurrentProfile();
      return <AccountPage accountId={accountId} timeZone={timeZone} />;
    },
  ),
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
    movementId: activityId(search.movementId)?.toLowerCase(),
    categoryId: activityId(search.categoryId),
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
  component: lazyPage(
    () => import("./features/activity/activity"),
    function ActivityRoute({ ActivityPage }) {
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
  ),
});

const budgets = createRoute({
  getParentRoute: () => app,
  path: "budgets",
  validateSearch: budgetSearch,
  component: lazyPage(
    () => import("./features/budgets/budgets"),
    function BudgetsRoute({ BudgetsPage }) {
      const { timeZone } = useCurrentProfile();
      return (
        <BudgetsPage timeZone={timeZone} events={budgets.useSearch().events} />
      );
    },
  ),
});

const sharedExpenses = createRoute({
  getParentRoute: () => app,
  path: "household/expenses",
  component: lazyPage(
    () => import("./features/shared-expenses/expenses-page"),
    function SharedExpensesRoute({ SharedExpensesPage }) {
      const { timeZone } = useCurrentProfile();
      return <SharedExpensesPage timeZone={timeZone} />;
    },
  ),
});

const sharedExpenseDetail = createRoute({
  getParentRoute: () => app,
  path: "household/expenses/$expenseId",
  component: lazyPage(
    () => import("./features/shared-expenses/expense-detail-page"),
    function SharedExpenseDetailRoute({
      InvalidSharedExpense,
      SharedExpenseDetailPage,
    }): React.ReactElement {
      const { expenseId } = sharedExpenseDetail.useParams();
      const { timeZone } = useCurrentProfile();
      return activityId(expenseId) ? (
        <SharedExpenseDetailPage expenseId={expenseId} timeZone={timeZone} />
      ) : (
        <InvalidSharedExpense />
      );
    },
  ),
});

const householdBalances = createRoute({
  getParentRoute: () => app,
  path: "household/balances",
  component: lazyPage(
    () => import("./features/settlements/household-balances-page"),
    function HouseholdBalancesRoute({ HouseholdBalancesPage }) {
      return <HouseholdBalancesPage timeZone={useCurrentProfile().timeZone} />;
    },
  ),
});

const personalInbox = createRoute({
  getParentRoute: () => app,
  path: "inbox",
  component: lazyPage(
    () => import("./features/shared-expenses/inbox-page"),
    function PersonalInboxRoute({ SharedExpenseInboxPage }) {
      return <SharedExpenseInboxPage timeZone={useCurrentProfile().timeZone} />;
    },
  ),
});

const sharedExpenseInbox = createRoute({
  getParentRoute: () => app,
  path: "household/inbox",
  component: lazyPage(
    () => import("./features/shared-expenses/inbox-page"),
    ({ SharedExpenseInboxPage }) => <SharedExpenseInboxPage />,
  ),
});

const goals = createRoute({
  getParentRoute: () => app,
  path: "goals",
  validateSearch: (search: Record<string, unknown>) => ({
    create: search.create === true || search.create === "true" || undefined,
  }),
  component: lazyPage(
    () => import("./features/goals/goals-page"),
    function GoalsRoute({ GoalsPage }) {
      const { timeZone } = useCurrentProfile();
      return (
        <GoalsPage timeZone={timeZone} create={goals.useSearch().create} />
      );
    },
  ),
});

const goalDetail = createRoute({
  getParentRoute: () => app,
  path: "goals/$goalId",
  component: lazyPage(
    () => import("./features/goals/goals-page"),
    function GoalDetailRoute({ GoalsPage }) {
      const { timeZone } = useCurrentProfile();
      const { goalId } = goalDetail.useParams();
      return <GoalsPage goalId={goalId} timeZone={timeZone} />;
    },
  ),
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
  component: lazyPage(
    () => import("./features/obligations/payments-page"),
    function PaymentsRoute({ PaymentsPage }) {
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
  ),
});

export function useCurrentProfile() {
  const { profile, generation } = app.useLoaderData();
  const { queryClient } = app.useRouteContext();
  const current = generation === sessionGeneration(queryClient);
  // Never seed or refetch a cleared profile from a route being unmounted.
  const query = useQuery({
    ...profileQuery,
    enabled: current,
    initialData: current ? profile : undefined,
    staleTime: Infinity,
  });
  return query.data ?? profile;
}

const plus = createRoute({
  getParentRoute: () => app,
  path: "plus",
  component: lazyPage(
    () => import("./features/plus"),
    function PlusRoute({ PlusPage }) {
      const { getToken } = plus.useRouteContext();
      const profile = useCurrentProfile();
      return profile.billingEnabled ? (
        <PlusPage raw={getToken()} timeZone={profile.timeZone} />
      ) : (
        <NotFound />
      );
    },
  ),
});

const profileSettings = createRoute({
  getParentRoute: () => app,
  path: "settings/profile",
  component: lazyPage(
    () => import("./features/profile/profile-page"),
    function ProfileSettingsRoute({ ProfileSettings }) {
      return <ProfileSettings profile={useCurrentProfile()} />;
    },
  ),
});

const movementNew = createRoute({
  getParentRoute: () => app,
  path: "movements/new",
  validateSearch: (search: Record<string, unknown>) => ({
    ...(typeof search.type === "string" ? { type: search.type } : {}),
    ...(typeof search.accountId === "string"
      ? { accountId: search.accountId }
      : {}),
  }),
  component: lazyPage(
    () => import("./features/movement-form/MovementFormPage"),
    function MovementNewPage({ MovementFormPage }) {
      const profile = useCurrentProfile();
      const search = movementNew.useSearch();
      return (
        <MovementFormPage
          profile={profile}
          initialType={search.type}
          initialAccountId={search.accountId}
        />
      );
    },
  ),
});

const routeTree = root.addChildren([
  index,
  terms,
  privacy,
  acceptance,
  publicRoutes.addChildren([
    login,
    register,
    forgot,
    verify,
    deletionScheduled,
    confirmEmailChange,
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
    ...createHouseholdRoutes(app, useCurrentProfile),
    sharedExpenses,
    sharedExpenseDetail,
    sharedExpenseInbox,
    householdBalances,
    personalInbox,
    payments,
    movementNew,
    plus,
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
        requiresLegal(error) ||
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
      // Clear before mounting the gate. Clearing afterwards cancels its session query.
      if (requiresLegal(error)) await clearSessionCache(queryClient);
      await router.navigate({
        to: requiresLegal(error) ? "/legal-acceptance" : "/login",
        replace: true,
      });
    } finally {
      if (!requiresLegal(error)) await clearSessionCache(queryClient);
      router.clearCache();
      redirecting = false;
    }
  }
  const queryClient = new QueryClient({
    queryCache: new QueryCache({
      onError: (error, query) => {
        // Profile loaders own this redirect, including the invitation return path.
        if (requiresLegal(error) && query.queryKey === profileQuery.queryKey)
          return;
        void handleSessionError(error);
      },
    }),
    mutationCache: new MutationCache({
      onError: (error) => void handleSessionError(error),
    }),
  });
  const router = createRouter({
    routeTree,
    defaultPreload: "intent",
    defaultPendingMs: 175,
    defaultPendingMinMs: 200,
    defaultPendingComponent: RoutePending,
    defaultErrorComponent: PageLoadError,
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
