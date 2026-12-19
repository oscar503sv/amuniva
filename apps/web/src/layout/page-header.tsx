import { PrivacyToggle } from "./privacy-toggle";
import { Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { createContext, use, useEffect, useRef } from "react";
import type { ReactNode } from "react";
import { useI18n } from "../lib/i18n";

export const PageChrome = createContext<{
  bell: ReactNode;
  mobile: boolean;
} | null>(null);

export function PageHeader({
  children,
  breadcrumb,
  actions,
}: {
  children: ReactNode;
  breadcrumb?: ReactNode;
  actions?: ReactNode;
}) {
  const chrome = use(PageChrome);
  const { t } = useI18n();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus({ preventScroll: true }), []);

  return (
    <header className="page-header">
      <div className="page-header__title">
        {breadcrumb && <nav aria-label={t.breadcrumb}>{breadcrumb}</nav>}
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
          </>
        )}
      </div>
    </header>
  );
}
