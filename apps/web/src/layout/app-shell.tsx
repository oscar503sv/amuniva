import { useWriteMutation } from "../lib/use-write-mutation";
import type { Profile } from "../lib/api";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { Alert, Avatar, Button, Icon, LoadingGroup } from "@amuniva/ui";
import {
  Link,
  Outlet,
  useNavigate,
  useRouter,
  useRouterState,
} from "@tanstack/react-router";
import { useIsMutating, useQueryClient } from "@tanstack/react-query";
import { LanguageControl } from "../auth";
import { RouteTitle, useCurrentProfile } from "../router";
import {
  watchHouseholdAccess,
  publishRevocation,
  revokeHousehold,
} from "../lib/household-revocation";
import { sharedExpenseKeys } from "../lib/queries/shared-expenses";
import { spacesKey, useHouseholdSpace } from "../lib/queries/spaces";
import { PrivacyProvider } from "../lib/privacy";
import { postAuth, updatePreferredLocale } from "../lib/api";
import { errorMessage } from "../lib/errors";
import { I18n } from "../lib/i18n";
import { browserLocale, messages } from "../lib/messages";
import type { Locale, Message } from "../lib/messages";
import { RetryWait, useRetryWait } from "../lib/retry-wait";
import { isUnauthenticated, profileKey, profileEditKey } from "../lib/profile";
import { clearSessionCache } from "../lib/session-cache";
import { AppNavigation } from "./app-navigation";

export function AppShell() {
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
    function closeOutside(event: Event) {
      if (menu?.open && !event.composedPath().includes(menu)) menu.open = false;
    }
    menu?.addEventListener("keydown", closeOnEscape);
    document.addEventListener("pointerdown", closeOutside);
    document.addEventListener("focusin", closeOutside);
    return () => {
      menu?.removeEventListener("keydown", closeOnEscape);
      document.removeEventListener("pointerdown", closeOutside);
      document.removeEventListener("focusin", closeOutside);
    };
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

  const userName = profile.displayName !== profile.email && profile.displayName;
  const localeWait = useRetryWait();
  const logoutWait = useRetryWait();
  const localeUpdate = useWriteMutation({
    mutationFn: updatePreferredLocale,
    onError: localeWait.block,
  });
  const locale =
    localeUpdate.isPending && localeUpdate.variables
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
            <details
              className="account-menu"
              data-active={pathname === "/app/settings/profile" || undefined}
              ref={attachAccountMenu}
            >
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
                  {userName && <strong>{userName}</strong>}
                  <span aria-hidden="true">{t.accountMenu}</span>
                  <span className="visually-hidden">{profile.email}</span>
                </span>
                <Icon name="chevronDown" />
              </summary>
              <div className="account-menu-items">
                <div className="account-menu-contact">
                  {userName && <strong>{userName}</strong>}
                  <span>{profile.email}</span>
                </div>
                <Link
                  className="account-menu-link"
                  to="/app/settings/profile"
                  onClick={(event) => {
                    if (accountMenu.current) accountMenu.current.open = false;
                    event.currentTarget.closest("dialog")?.close();
                  }}
                >
                  <Icon name="profile" />
                  {t.settingsNavigation}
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
            <LoadingGroup>
              <Outlet />
            </LoadingGroup>
          </div>
        </AppNavigation>
      </PrivacyProvider>
    </I18n>
  );
}
