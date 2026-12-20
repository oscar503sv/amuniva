import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export const spacesKey = ["spaces"] as const;
// Keep membership refetch errors from replacing the personal-space query used
// by the activity page. Space invalidations still match both queries.
const householdMembershipKey = [...spacesKey, "household-membership"] as const;

async function listSpaces({ signal }: { signal: AbortSignal }) {
  return unwrap(await apiClient.GET("/api/v1/spaces", { signal }));
}

// How often the household context re-checks membership, so removal from
// another session is noticed without a reload.
export const householdRevalidateMs = 60_000;

export function usePersonalSpace() {
  return useSpace((spaces) =>
    spaces.find(({ kind, role }) => kind === "PERSONAL" && role === "OWNER"),
  );
}

export function useHouseholdSpace({
  revalidate = false,
}: { revalidate?: boolean } = {}) {
  return useSpace(
    (spaces) => spaces.find(({ kind }) => kind === "HOUSEHOLD"),
    revalidate,
  );
}

// True while the actor is still a member of that household: the spaces list
// only carries the households they currently belong to.
export function useIsHouseholdMember(householdId: string | undefined) {
  return useQuery({
    queryKey: householdMembershipKey,
    queryFn: listSpaces,
    select: (spaces) =>
      spaces.some(({ id, kind }) => kind === "HOUSEHOLD" && id === householdId),
    enabled: Boolean(householdId),
    retry: false,
    refetchInterval: householdRevalidateMs,
    refetchOnWindowFocus: "always",
  });
}

function useSpace<T>(
  select: (spaces: ApiSchemas["Space"][]) => T,
  revalidate = false,
) {
  return useQuery({
    queryKey: spacesKey,
    queryFn: listSpaces,
    select,
    retry: false,
    ...(revalidate
      ? {
          refetchInterval: householdRevalidateMs,
          refetchOnWindowFocus: "always" as const,
        }
      : {}),
  });
}
