import { BackLink, type BackDestination } from "./back-link";
import { PrivacyToggle } from "./privacy-toggle";
import { Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { createContext, use, useEffect, useRef } from "react";
import type { ReactNode } from "react";
import { useI18n } from "../lib/i18n";
import type { SpaceContext } from "../lib/space-context";

export const PageChrome = createContext<{
  bell: ReactNode;
  openReminders?: () => void;
  userMenu: ReactNode;
  mobile: boolean;
  space: { context: SpaceContext; name: string };
} | null>(null);

export function PageHeader({
  children,
  back,
  actions,
}: {
  children: ReactNode;
  back?: BackDestination;
  actions?: ReactNode;
}) {
  const chrome = use(PageChrome);
  const { t } = useI18n();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus({ preventScroll: true }), []);

  return (
    <header className="page-header">
      <div className="page-header__title">
        {chrome && (
          <p className="page-header__space" data-space={chrome.space.context}>
            <Icon
              name={
                chrome.space.context === "household" ? "household" : "profile"
              }
            />
            <span className="visually-hidden">{t.spaceCurrent} </span>
            {chrome.space.name}
          </p>
        )}
        {back && <BackLink destination={back} />}
        <h1 tabIndex={-1} ref={heading}>
          {children}
        </h1>
      </div>
      <div className="page-header__actions">
        {actions === undefined && chrome ? (
          <Link
            to="/app/movements/new"
            className="ui-button ui-button--primary page-header__new"
          >
            <span className="ui-button__label">
              <Icon name="plus" />
              {t.newMovement}
            </span>
          </Link>
        ) : (
          actions
        )}
        {chrome && !chrome.mobile && (
          <>
            <PrivacyToggle />
            {chrome.bell}
            {chrome.userMenu}
          </>
        )}
      </div>
    </header>
  );
}
