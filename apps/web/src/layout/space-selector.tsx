import { Icon } from "@amuniva/ui";
import type { IconName } from "@amuniva/ui";
import { useLinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { useI18n } from "../lib/i18n";
import type { SpaceContext } from "../lib/space-context";
import "./space-selector.css";

// aria-current="true" (not "page"): the selector marks the active space, while
// the menu below keeps aria-current="page" for the current page. Choosing a
// space changes section, so these are links inside a labelled <nav>, not a
// radiogroup or tablist that would only swap content in place.
function SpaceOption({
  to,
  current,
  icon,
  label,
  onNavigate,
  children,
}: {
  to: "/app" | "/app/household";
  current: boolean;
  icon: IconName;
  label: string;
  onNavigate?: () => void;
  children?: ReactNode;
}) {
  const link = useLinkProps({ to, activeOptions: { exact: true } });
  return (
    <a
      {...link}
      href={link.href}
      className="space-selector__option"
      data-status={undefined}
      aria-current={current ? "true" : undefined}
      onClick={(event) => {
        link.onClick?.(event);
        onNavigate?.();
      }}
    >
      <Icon name={icon} />
      <span className="sidebar-label">{label}</span>
      {children}
      <span className="sidebar-tooltip" aria-hidden="true">
        {label}
      </span>
    </a>
  );
}

export function SpaceSelector({
  context,
  pendingInvitations,
  pendingExpenses = 0,
  onNavigate,
}: {
  context: SpaceContext;
  pendingInvitations: number;
  pendingExpenses?: number;
  onNavigate?: () => void;
}) {
  const { t } = useI18n();
  return (
    <nav className="space-selector" aria-label={t.spaceSelector}>
      <ul>
        <li>
          <SpaceOption
            to="/app"
            current={context === "personal"}
            icon="profile"
            label={t.spacePersonal}
            onNavigate={onNavigate}
          />
        </li>
        <li>
          <SpaceOption
            to="/app/household"
            current={context === "household"}
            icon="household"
            label={t.spaceHousehold}
            onNavigate={onNavigate}
          >
            {(pendingInvitations > 0 || pendingExpenses > 0) && (
              <>
                <span className="space-selector__dot" aria-hidden="true" />
                <span className="visually-hidden">
                  {pendingInvitations > 0 && (
                    <>
                      {", "}
                      {(pendingInvitations === 1
                        ? t.spaceHouseholdInvitation
                        : t.spaceHouseholdInvitations
                      ).replace("{count}", String(pendingInvitations))}
                    </>
                  )}
                  {pendingExpenses > 0 && (
                    <>
                      {", "}
                      {(pendingExpenses === 1
                        ? t.sharedInboxBadge1
                        : t.sharedInboxBadgeN
                      ).replace("{count}", String(pendingExpenses))}
                    </>
                  )}
                </span>
              </>
            )}
          </SpaceOption>
        </li>
      </ul>
    </nav>
  );
}
