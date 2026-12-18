import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export type Category = ApiSchemas["Category"];
export type CategoryKind = Category["kind"];

export const categoryKeys = {
  all: (spaceId: string) => ["categories", spaceId] as const,
  list: (spaceId: string, kind: CategoryKind) =>
    ["categories", spaceId, kind] as const,
};

export function useCategories(
  spaceId: string | undefined,
  kind: CategoryKind | undefined,
) {
  return useQuery({
    queryKey: ["categories", spaceId, kind] as const,
    enabled: Boolean(spaceId && kind),
    queryFn: async ({ signal }) => {
      const data = await unwrap(
        await apiClient.GET("/api/v1/spaces/{spaceId}/categories", {
          params: { path: { spaceId: spaceId! }, query: { kind: kind! } },
          signal,
        }),
      );
      return data.categories;
    },
  });
}
