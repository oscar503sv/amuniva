import { EmptyState } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { useI18n } from "../../lib/i18n";
import { useHouseholdMembers } from "../../lib/queries/household-members";
import type { HouseholdMember } from "../../lib/queries/household-members";
import { useHouseholdSpace, usePersonalSpace } from "../../lib/queries/spaces";
import { QueryState } from "../finance";

export type HouseholdContext = {
  spaceId: string;
  members: HouseholdMember[];
  selfId: string | undefined;
  admin: boolean;
  personalSpaceId: string | undefined;
};

// Resolves the household, its active members and the actor's personal space
// before rendering a shared-expense view. Shared expenses never read another
// member's personal data: only names and the actor's own space are used.
export function HouseholdScope({
  fallback,
  children,
}: {
  fallback?: ReactNode;
  children: (context: HouseholdContext) => ReactNode;
}) {
  const { t } = useI18n();
  const household = useHouseholdSpace({ revalidate: true });
  const personal = usePersonalSpace();
  const space = household.data;
  const members = useHouseholdMembers(space?.id);

  if (!space && !household.isSuccess)
    return (
      <>
        {fallback}
        <QueryState query={household} layout="page" />
      </>
    );
  if (!space)
    return (
      <>
        {fallback}
        <EmptyState
          icon="household"
          title={t.householdEmpty}
          action={
            <Link to="/app/household" className="ui-button ui-button--primary">
              <span className="ui-button__label">{t.householdStart}</span>
            </Link>
          }
        />
      </>
    );
  if (!members.data)
    return (
      <>
        {fallback}
        <QueryState query={members} layout="list" />
      </>
    );
  return children({
    spaceId: space.id,
    members: members.data,
    selfId: members.data.find(({ isSelf }) => isSelf)?.id,
    admin: space.role === "ADMIN",
    personalSpaceId: personal.data?.id,
  });
}
