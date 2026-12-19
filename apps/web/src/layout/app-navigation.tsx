import { PrivacyToggle } from "./privacy-toggle";
import { Icon } from "@amuniva/ui";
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
import { Brand } from "../auth";
import { RemindersBell } from "../features/obligations/reminders-bell";
import { useI18n } from "../lib/i18n";
import { useReminderSummary } from "../lib/queries/reminders";
import { usePersonalSpace } from "../lib/queries/spaces";
import { PageChrome } from "./page-header";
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

function usePreference(name: string, fallback: boolean) {
  const key = `amuniva.navigation.${name}`;
  const [value, setValue] = useState(() => {
    try {
      const stored = localStorage.getItem(key);
      return stored === null ? fallback : stored === "true";
    } catch {
      return fallback;
    }
  });
  function toggle() {
    try {
      localStorage.setItem(key, String(!value));
    } catch {
      // Navigation remains usable when browser storage is unavailable.
    }
    setValue(!value);
  }
  return [value, toggle] as const;
}

function NavItem({
  to,
  label,
  icon,
  skin,
  children,
  onClick,
}: {
  to:
    | "/app"
    | "/app/activity"
    | "/app/accounts"
    | "/app/budgets"
    | "/app/payments"
    | "/app/settings/profile";
  label: string;
  icon: IconName;
  skin: string;
  children?: ReactNode;
  onClick?: () => void;
}) {
  return (
    <li>
      <Link
        to={to}
        onClick={onClick}
        activeOptions={{ exact: to === "/app", includeSearch: false }}
        className="sidebar-item"
      >
        <span className="sidebar-chip" data-skin={skin}>
          <Icon name={icon} />
        </span>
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
  userMenu,
  children,
}: {
  timeZone: string;
  remindersEnabled: boolean;
  userMenu: ReactNode;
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
  const space = usePersonalSpace();
  const { count, overdue } = useReminderSummary(
    space.data?.id,
    remindersEnabled,
  );
  const bell = (
    <RemindersBell
      spaceId={space.data?.id}
      timeZone={timeZone}
      remindersEnabled={remindersEnabled}
    />
  );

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

  const sidebar = (
    <div className="sidebar" data-rail={rail || undefined}>
      <div className="sidebar-brand">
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
      </div>
      <nav id={navId} className="sidebar-nav" aria-label={t.navigation}>
        <ul>
          <NavItem
            to="/app"
            label={t.home}
            icon="home"
            skin="sage"
            onClick={closeDrawer}
          />
          <NavGroup label={t.moneyNavigation} name="money" rail={rail}>
            <NavItem
              to="/app/activity"
              label={t.activity}
              icon="activity"
              skin="ocean"
              onClick={closeDrawer}
            />
            <NavItem
              to="/app/accounts"
              label={t.accounts}
              icon="wallet"
              skin="moss"
              onClick={closeDrawer}
            />
          </NavGroup>
          <NavGroup label={t.planningNavigation} name="planning" rail={rail}>
            <NavItem
              to="/app/budgets"
              label={t.budgets}
              icon="budget"
              skin="plum"
              onClick={closeDrawer}
            />
            <NavItem
              to="/app/payments"
              label={t.payments}
              icon="payments"
              skin="sand"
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
        <ul className="sidebar-settings">
          <NavItem
            to="/app/settings/profile"
            label={t.settingsNavigation}
            icon="profile"
            skin="clay"
            onClick={closeDrawer}
          />
        </ul>
      </nav>
      <div className="sidebar-user">{userMenu}</div>
    </div>
  );

  return (
    <PageChrome value={{ bell, mobile }}>
      <div className="app-frame" data-rail={rail || undefined}>
        <a
          className="ui-skip"
          href="#main-content"
          onClick={(event) => {
            event.preventDefault();
            document.getElementById("main-content")?.focus();
          }}
        >
          {t.skip}
        </a>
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
            </header>
            <dialog
              className="sidebar-drawer"
              id={drawerId}
              ref={attachDrawer}
              aria-label={t.navigation}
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
        <main className="app-content" id="main-content" tabIndex={-1}>
          {children}
        </main>
      </div>
    </PageChrome>
  );
}
