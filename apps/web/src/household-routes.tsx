import { budgetSearch } from "./lib/budget-search";
import { createRoute } from "@tanstack/react-router";
import type { app } from "./router";
import type { Profile } from "./lib/api";
import { lazyPage } from "./lib/lazy-page";

export function createHouseholdRoutes(
  parent: typeof app,
  useProfile: () => Profile,
) {
  const householdBudgets = createRoute({
    getParentRoute: () => parent,
    path: "household/budgets",
    validateSearch: budgetSearch,
    component: lazyPage(
      () => import("./features/budgets/budgets"),
      function HouseholdBudgetsRoute({ HouseholdBudgetsPage }) {
        const { timeZone } = useProfile();
        return (
          <HouseholdBudgetsPage
            timeZone={timeZone}
            events={householdBudgets.useSearch().events}
          />
        );
      },
    ),
  });

  const householdGoals = createRoute({
    getParentRoute: () => parent,
    path: "household/goals",
    component: lazyPage(
      () => import("./features/household/household-goals"),
      function HouseholdGoalsRoute({ HouseholdGoalsPage }) {
        return <HouseholdGoalsPage timeZone={useProfile().timeZone} />;
      },
    ),
  });

  const household = createRoute({
    getParentRoute: () => parent,
    path: "household",
    component: lazyPage(
      () => import("./features/household/household-page"),
      function HouseholdRoute({ HouseholdPage }) {
        const profile = useProfile();
        return (
          <HouseholdPage
            timeZone={profile.timeZone}
            emailVerified={profile.emailVerified}
          />
        );
      },
    ),
  });

  return [household, householdBudgets, householdGoals] as const;
}
