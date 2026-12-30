import { Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../lib/i18n";

const destinations = {
  profile: { to: "/app/settings/profile" },
  householdEvents: { to: "/app/household/budgets", search: { events: "all" } },
  events: { to: "/app/budgets", search: { events: "all" } },
  accounts: { to: "/app/accounts", search: { status: undefined } },
  archivedAccounts: { to: "/app/accounts", search: { status: "ARCHIVED" } },
  goals: { to: "/app/goals", search: { create: undefined } },
  expenses: { to: "/app/household/expenses" },
  household: { to: "/app/household" },
  home: { to: "/app" },
  login: { to: "/login" },
} as const;

export type BackDestination = keyof typeof destinations;

// Explicit parents also work for a saved URL or an externally opened link.
export function BackLink({ destination }: { destination: BackDestination }) {
  const { t } = useI18n();
  const labels = {
    profile: t.profileSettings,
    householdEvents: t.backHouseholdEvents,
    events: t.budgets,
    accounts: t.backAccounts,
    archivedAccounts: t.backAccounts,
    goals: t.goalBack,
    expenses: t.sharedExpenseBack,
    household: t.backHousehold,
    home: t.backHome,
    login: t.backLogin,
  };
  return (
    <Link
      {...destinations[destination]}
      className="back-link"
      activeOptions={{ exact: true }}
    >
      <Icon name="previous" />
      {labels[destination]}
    </Link>
  );
}
