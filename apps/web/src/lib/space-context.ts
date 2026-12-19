export type SpaceContext = "personal" | "household";

// The active context is derived from the route, never from hidden state:
// the household page and the household invitation link belong to the
// household; everything else (including movement entry) is personal.
export function spaceContextForPath(pathname: string): SpaceContext {
  const path = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  return path === "/app/household" ||
    path.startsWith("/app/household/") ||
    path === "/household-invitations"
    ? "household"
    : "personal";
}
