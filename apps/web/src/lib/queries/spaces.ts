import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export const spacesKey = ["spaces"] as const;

export function usePersonalSpace() {
  return useSpace((spaces) =>
    spaces.find(({ kind, role }) => kind === "PERSONAL" && role === "OWNER"),
  );
}

export function useHouseholdSpace() {
  return useSpace((spaces) => spaces.find(({ kind }) => kind === "HOUSEHOLD"));
}

function useSpace(
  select: (spaces: ApiSchemas["Space"][]) => ApiSchemas["Space"] | undefined,
) {
  return useQuery({
    queryKey: spacesKey,
    queryFn: async ({ signal }) =>
      unwrap(await apiClient.GET("/api/v1/spaces", { signal })),
    select,
    retry: false,
  });
}
