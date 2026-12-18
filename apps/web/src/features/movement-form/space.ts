import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export type Space = ApiSchemas["Space"];

// TODO(AMU-033): replace with the shared `usePersonalSpace` once the shared
// query hooks in `lib/queries/` land. Uses the generic ["spaces"] key.
export const personalSpaceKey = ["spaces"] as const;

export function usePersonalSpace() {
  return useQuery({
    queryKey: personalSpaceKey,
    queryFn: async ({ signal }) => {
      const spaces = await unwrap(
        await apiClient.GET("/api/v1/spaces", { signal }),
      );
      return spaces.find((space) => space.kind === "PERSONAL") ?? null;
    },
  });
}
