import { usePreference } from "../lib/navigation-preference";
import { PrivacyToggle } from "./privacy-toggle";
import { Icon, keepDialogFocus, SkipLink } from "@amuniva/ui";
import type { IconName } from "@amuniva/ui";
import { Link, useRouterState } from "@tanstack/react-router";
import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { ReactNode } from "react";
import { Brand } from "./brand";
import {
  adminInvitationsAnchor,
  myInvitationsAnchor,
} from "../features/household/invitation-anchors";
import { RemindersBell } from "../features/obligations/reminders-bell";
import { useI18n } from "../lib/i18n";
import { useMyHouseholdInvitations } from "../lib/queries/household-invitations";
import { useReminderSummary } from "../lib/queries/reminders";
import { useSharedExpenseInboxCount } from "../lib/queries/shared-expenses";
import { useHouseholdSpace, usePersonalSpace } from "../lib/queries/spaces";
import { spaceContextForPath } from "../lib/space-context";
import { PageChrome } from "./page-header";
import { SpaceSelector } from "./space-selector";
import "./app-navigation.css";

type Layout = "mobile" | "rail" | "desktop";
const mobileQuery = "(width < 768px)";
const desktopQuery = "(min-width: 1024px)";

function subscribeLayout(update: () => void) {
  if (!window.matchMedia) return () => {};
  const queries = [
    window.matchMedia(mobileQuery),
    window.matchMedia(desktopQuery),
  ];
  queries.forEach((query) => query.addEventListener("change", update));
  return () =>
    queries.forEach((query) => query.removeEventListener("change", update));
}

function getLayout(): Layout {
  if (!window.matchMedia || window.matchMedia(desktopQuery).matches)
    return "desktop";
  return window.matchMedia(mobileQuery).matches ? "mobile" : "rail";
}

function NavItem({
  to,
  hash,
  label,
  icon,
  children,
  onClick,
}: {
  to:
    | "/app"
    | "/app/activity"
    | "/app/accounts"
    | "/app/budgets"
    | "/app/goals"
    | "/app/household"
    | "/app/household/expenses"
    | "/app/household/inbox"
    | "/app/household/goals"
    | "/app/household/budgets"
    | "/app/household/balances"
    | "/app/inbox"
    | "/app/payments";
  hash?: string;
  label: string;
  icon: IconName;
  children?: ReactNode;
  onClick?: () => void;
}) {
  return (
    <li>
      <Link
        to={to}
        hash={hash}
        onClick={onClick}
        activeOptions={{
          exact: to === "/app" || to === "/app/household",
          includeSearch: false,
          includeHash: to === "/app/household",
        }}
        className="sidebar-item"
      >
        <Icon name={icon} />
        <span className="sidebar-label">{label}</span>
        {children}
        <span className="sidebar-tooltip" aria-hidden="true">
          {label}
        </span>
      </Link>
    </li>
  );
}

function NavGroup({
  label,
  name,
  rail,
  children,
}: {
  label: string;
  name: string;
  rail: boolean;
  children: ReactNode;
}) {
  const [expanded, toggle] = usePreference(name, true);
  const id = useId();
  return (
    <li className="sidebar-group">
      {!rail && (
        <button
          type="button"
          className="sidebar-group-toggle"
          aria-expanded={expanded}
          aria-controls={id}
          onClick={toggle}
        >
          {label}
          <Icon name="chevronDown" />
        </button>
      )}
      <ul className="sidebar-group-items" id={id} hidden={!rail && !expanded}>
        {children}
      </ul>
    </li>
  );
}

export function AppNavigation({
  timeZone,
  remindersEnabled,
  emailVerified,
  userMenu,
  footer,
  children,
}: {
  timeZone: string;
  remindersEnabled: boolean;
  emailVerified: boolean;
  userMenu: ReactNode;
  footer: ReactNode;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const layout = useSyncExternalStore(subscribeLayout, getLayout);
  const mobile = layout === "mobile";
  const [collapsed, toggleCollapsed] = usePreference("collapsed", false);
  const rail = layout === "rail" || (layout === "desktop" && collapsed);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const drawer = useRef<HTMLDialogElement>(null);
  const attachDrawer = useCallback((element: HTMLDialogElement | null) => {
    drawer.current = element;
    return () => {
      if (element?.open) {
        element.close();
        setDrawerOpen(false);
      }
      drawer.current = null;
    };
  }, []);
  const drawerTrigger = useRef<HTMLButtonElement>(null);
  const drawerId = useId();
  const navId = useId();
  const href = useRouterState({ select: (state) => state.location.href });
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  const context = spaceContextForPath(pathname);
  const space = usePersonalSpace();
  const household = useHouseholdSpace({
    revalidate: context === "household",
  });
  const invitations = useMyHouseholdInvitations(emailVerified);
  const inbox = useSharedExpenseInboxCount(
    Boolean(household.data),
    context === "household",
  );
  const pendingInvitations = invitations.data?.length ?? 0;
  const { count, overdue } = useReminderSummary(
    space.data?.id,
    remindersEnabled,
  );
  // Personal reminders never surface while the household context is active.
  const bellTrigger = useRef<HTMLButtonElement>(null);
  const bell =
    context === "personal" ? (
      <RemindersBell
        triggerRef={bellTrigger}
        spaceId={space.data?.id}
        timeZone={timeZone}
        remindersEnabled={remindersEnabled}
      />
    ) : null;
  const openReminders =
    bell && space.data?.id ? () => bellTrigger.current?.click() : undefined;
  const spaceChrome = {
    context,
    name:
      context === "household"
        ? (household.data?.name ?? t.household)
        : t.spacePersonal,
  };
  const isAdmin = household.data?.role === "ADMIN";

  function closeDrawer() {
    if (!drawer.current?.open) return;
    drawer.current.close();
    setDrawerOpen(false);
    drawerTrigger.current?.focus();
  }

  useEffect(() => {
    if (!drawer.current?.open) return;
    drawer.current.close();
    // close fires when routing is initiated outside the drawer as well.
  }, [href]);

  const sidebarPanel = (
    <div className="sidebar-panel">
      <header className="sidebar-brand">
        <Brand />
        {layout === "desktop" && (
          <button
            type="button"
            className="ui-button ui-button--quiet sidebar-toggle"
            aria-expanded={!collapsed}
            aria-controls={navId}
            aria-label={collapsed ? t.expandSidebar : t.collapseSidebar}
            onClick={toggleCollapsed}
          >
            <Icon name={collapsed ? "next" : "previous"} />
          </button>
        )}
        {mobile && (
          <button
            type="button"
            className="ui-button ui-button--quiet sidebar-toggle"
            aria-label={t.closeNavigation}
            onClick={closeDrawer}
          >
            <Icon name="close" />
          </button>
        )}
      </header>
      <SpaceSelector
        context={context}
        pendingInvitations={pendingInvitations}
        pendingExpenses={inbox.count}
        onNavigate={closeDrawer}
      />
      <nav id={navId} className="sidebar-nav" aria-label={t.navigation}>
        {context === "household" ? (
          <ul>
            <NavItem
              to="/app/household"
              label={household.data ? t.householdOverview : t.householdStart}
              icon="household"
              onClick={closeDrawer}
            />
            {household.data && (
              <>
                <NavItem
                  to="/app/household/expenses"
                  label={t.sharedExpensesNav}
                  icon="expense"
                  onClick={closeDrawer}
                />
                <NavItem
                  to="/app/household/budgets"
                  label={t.householdBudget}
                  icon="budget"
                  onClick={closeDrawer}
                />
                <NavItem
                  to="/app/household/goals"
                  label={t.householdGoals}
                  icon="check"
                  onClick={closeDrawer}
                />
                <NavItem
                  to="/app/household/balances"
                  label={t.balances}
                  icon="wallet"
                  onClick={closeDrawer}
                />
                <NavItem
                  to="/app/inbox"
                  label={t.sharedInboxNav}
                  icon="inbox"
                  onClick={closeDrawer}
                >
                  {inbox.count > 0 && (
                    <span className="sidebar-count">
                      <span className="visually-hidden">
                        {inbox.more
                          ? t.sharedInboxBadgeMore.replace(
                              "{count}",
                              String(inbox.count),
                            )
                          : (inbox.count === 1
                              ? t.sharedInboxBadge1
                              : t.sharedInboxBadgeN
                            ).replace("{count}", String(inbox.count))}
                      </span>
                      <span aria-hidden="true">
                        {inbox.more
                          ? `${inbox.count}+`
                          : inbox.count > 99
                            ? "99+"
                            : inbox.count}
                      </span>
                    </span>
                  )}
                </NavItem>
              </>
            )}
            {pendingInvitations > 0 && (
              <NavItem
                to="/app/household"
                hash={myInvitationsAnchor}
                label={t.myInvitations}
                icon="mail"
                onClick={closeDrawer}
              >
                <span className="sidebar-count">
                  <span className="visually-hidden">
                    {(pendingInvitations === 1
                      ? t.spaceHouseholdInvitation
                      : t.spaceHouseholdInvitations
                    ).replace("{count}", String(pendingInvitations))}
                  </span>
                  <span aria-hidden="true">
                    {pendingInvitations > 99 ? "99+" : pendingInvitations}
                  </span>
                </span>
              </NavItem>
            )}
            {isAdmin && (
              <NavItem
                to="/app/household"
                hash={adminInvitationsAnchor}
                label={t.householdInviteMembers}
                icon="userPlus"
                onClick={closeDrawer}
              />
            )}
          </ul>
        ) : (
          <ul>
            <NavItem
              to="/app"
              label={t.spacePersonal}
              icon="home"
              onClick={closeDrawer}
            />
            <NavGroup label={t.moneyNavigation} name="money" rail={rail}>
              <NavItem
                to="/app/inbox"
                label={t.settlementInbox}
                icon="inbox"
                onClick={closeDrawer}
              />
              <NavItem
                to="/app/activity"
                label={t.activity}
                icon="activity"
                onClick={closeDrawer}
              />
              <NavItem
                to="/app/accounts"
                label={t.accounts}
                icon="wallet"
                onClick={closeDrawer}
              />
            </NavGroup>
            <NavGroup label={t.planningNavigation} name="planning" rail={rail}>
              <NavItem
                to="/app/budgets"
                label={t.budgets}
                icon="budget"
                onClick={closeDrawer}
              />
              <NavItem
                to="/app/goals"
                label={t.goals}
                icon="check"
                onClick={closeDrawer}
              />
              <NavItem
                to="/app/payments"
                label={t.payments}
                icon="payments"
                onClick={closeDrawer}
              >
                {count > 0 && (
                  <span className="sidebar-count">
                    <span className="visually-hidden">
                      {(count === 1
                        ? t.pendingPayment
                        : t.pendingPayments
                      ).replace("{count}", String(count))}
                    </span>
                    <span aria-hidden="true">{count > 99 ? "99+" : count}</span>
                  </span>
                )}
                {overdue && (
                  <>
                    <span className="sidebar-overdue" aria-hidden="true" />
                    <span className="visually-hidden">{t.overduePayments}</span>
                  </>
                )}
              </NavItem>
            </NavGroup>
          </ul>
        )}
      </nav>
    </div>
  );
  const sidebar = (
    <aside
      className="sidebar"
      data-rail={rail || undefined}
      data-space={context}
    >
      {sidebarPanel}
    </aside>
  );

  return (
    <PageChrome
      value={{ bell, openReminders, userMenu, mobile, space: spaceChrome }}
    >
      <div className="app-frame" data-rail={rail || undefined}>
        <SkipLink label={t.skip} />
        {mobile ? (
          <>
            <header className="mobile-chrome">
              <button
                type="button"
                className="ui-button ui-button--quiet sidebar-toggle"
                ref={drawerTrigger}
                aria-label={t.openNavigation}
                aria-expanded={drawerOpen}
                aria-controls={drawerId}
                onClick={(event) => {
                  event.currentTarget.focus();
                  drawer.current?.showModal();
                  drawer.current
                    ?.querySelector<HTMLElement>(".sidebar-toggle")
                    ?.focus();
                  setDrawerOpen(true);
                }}
              >
                <Icon name="menu" />
              </button>
              <Brand />
              <PrivacyToggle />
              {bell}
              {userMenu}
            </header>
            <dialog
              className="sidebar-drawer"
              id={drawerId}
              ref={attachDrawer}
              aria-label={t.navigation}
              onKeyDown={keepDialogFocus}
              onCancel={(event) => {
                event.preventDefault();
                closeDrawer();
              }}
              onClose={() => {
                if (!drawer.current?.open) setDrawerOpen(false);
              }}
              closedby="any"
            >
              {sidebar}
            </dialog>
          </>
        ) : (
          sidebar
        )}
        <div className="app-body">
          <main className="app-content" id="main-content" tabIndex={-1}>
            {children}
          </main>
          {footer}
        </div>
      </div>
    </PageChrome>
  );
}
