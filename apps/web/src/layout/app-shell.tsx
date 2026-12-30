import { useWriteMutation } from "../lib/use-write-mutation";
import type { Profile } from "../lib/api";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { Alert, Button, LoadingGroup } from "@amuniva/ui";
import {
  Outlet,
  useNavigate,
  useRouter,
  useRouterState,
} from "@tanstack/react-router";
import { useIsMutating, useQueryClient } from "@tanstack/react-query";
import { AccountMenu } from "./account-menu";
import { SiteFooter } from "./site-footer";
import { RouteTitle } from "./route-title";
import { useCurrentProfile } from "../router";
import {
  watchHouseholdAccess,
  publishRevocation,
  revokeHousehold,
} from "../lib/household-revocation";
import { refreshCategoryNames } from "../lib/queries/finance";
import { sharedExpenseKeys } from "../lib/queries/shared-expenses";
import { spacesKey, useHouseholdSpace } from "../lib/queries/spaces";
import { PrivacyProvider } from "../lib/privacy";
import { postAuth } from "../lib/api";
import { updatePreferredLocale } from "../lib/commands/profile";
import { errorMessage } from "../lib/errors";
import { I18n } from "../lib/i18n";
import { normalizeLocale, messages } from "../lib/messages";
import type { Locale, Message } from "../lib/messages";
import { RetryWait, useRetryWait } from "../lib/retry-wait";
import { isUnauthenticated, profileKey, profileEditKey } from "../lib/profile";
import { clearSessionCache } from "../lib/session-cache";
import { AppNavigation } from "./app-navigation";

const PlusNotice = lazy(() => import("./plus-notice"));
export function AppShell() {
  const router = useRouter();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const profile = useCurrentProfile();
  const editingProfile = useIsMutating({ mutationKey: profileEditKey }) > 0;
  const [membershipLostPath, setMembershipLostPath] = useState<string>();
  const household = useHouseholdSpace();
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  const showMembershipLost = membershipLostPath === pathname && !household.data;
  if (membershipLostPath && !showMembershipLost)
    setMembershipLostPath(undefined);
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

  const localeWait = useRetryWait();
  const logoutWait = useRetryWait();
  const localeUpdate = useWriteMutation({
    mutationFn: updatePreferredLocale,
    onError: localeWait.block,
  });
  const locale =
    localeUpdate.isPending && localeUpdate.variables
      ? localeUpdate.variables
      : normalizeLocale(profile.preferredLocale);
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
        refreshCategoryNames(queryClient);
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
      <RouteTitle appTitle={appRouteTitle(pathname)} />
      <PrivacyProvider
        key={profile.email}
        defaultHidden={profile.hideAmountsByDefault ?? false}
      >
        <AppNavigation
          timeZone={profile.timeZone}
          remindersEnabled={profile.remindersEnabled !== false}
          emailVerified={profile.emailVerified}
          footer={
            pathname !== "/app/settings/profile" && (
              <SiteFooter
                onChange={changeLocale}
                disabled={
                  busy ||
                  editingProfile ||
                  localeUpdate.isPending ||
                  localeWait.blocked
                }
              >
                <div role="status">
                  {localeUpdate.isError &&
                    !isUnauthenticated(localeUpdate.error) &&
                    !localeWait.wait && (
                      <p className="page-description">{t.localeSaveFailed}</p>
                    )}
                </div>
                <RetryWait wait={localeWait.wait} />
              </SiteFooter>
            )
          }
          userMenu={
            <AccountMenu
              key={pathname}
              profile={profile}
              busy={busy}
              disabled={
                editingProfile || localeUpdate.isPending || logoutWait.blocked
              }
              onLogout={() => void logout()}
            />
          }
        >
          <div className="dashboard">
            <Alert>
              {failure && !logoutWait.wait ? t[failure] : undefined}
            </Alert>
            <RetryWait wait={logoutWait.wait} />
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
            {profile.billingEnabled &&
              pathname !== "/app/plus" &&
              pathname !== "/app/settings/profile" && (
                <Suspense fallback={null}>
                  <PlusNotice />
                </Suspense>
              )}
            <LoadingGroup>
              <Outlet />
            </LoadingGroup>
          </div>
        </AppNavigation>
      </PrivacyProvider>
    </I18n>
  );
}

// Keep titles for signed-in pages in the lazy app shell.
const appTitles = new Map<string, Message>([
  ["/app/plus", "plusPlan"],
  ["/app", "personal"],
  ["/app/accounts", "accounts"],
  ["/app/activity", "activity"],
  ["/app/budgets", "budgets"],
  ["/app/goals", "goals"],
  ["/app/household", "household"],
  ["/app/household/budgets", "householdBudget"],
  ["/app/household/goals", "householdGoals"],
  ["/app/household/expenses", "sharedExpenses"],
  ["/app/household/inbox", "sharedInbox"],
  ["/app/household/balances", "balances"],
  ["/app/inbox", "settlementInbox"],
  ["/app/payments", "payments"],
  ["/app/movements/new", "movementTitle"],
  ["/app/settings/profile", "profileSettings"],
]);
function appRouteTitle(pathname: string): Message {
  return pathname.startsWith("/app/accounts/")
    ? "accounts"
    : pathname.startsWith("/app/goals/")
      ? "goals"
      : pathname.startsWith("/app/household/expenses/")
        ? "sharedExpenseDetail"
        : (appTitles.get(pathname) ?? "notFound");
}
