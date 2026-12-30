export function takeLinkToken(
  location: Location,
  history: History,
): string | undefined {
  const url = new URL(location.href);
  if (url.pathname === "/app/plus" && url.search) {
    history.replaceState(history.state, "", url.pathname);
    return url.search;
  }
  const fragment = new URLSearchParams(url.hash.slice(1));
  const tokens = fragment.getAll("token");
  const hasQueryToken = url.searchParams.has("token");
  if (hasQueryToken) url.searchParams.delete("token");
  if (tokens.length) {
    fragment.delete("token");
    url.hash = fragment.toString();
  }
  if (hasQueryToken || tokens.length)
    history.replaceState(history.state, "", url);

  if (
    tokens.length === 1 &&
    (url.pathname === "/confirm-email-change" ||
      url.pathname === "/register" ||
      url.pathname === "/verify-email" ||
      url.pathname === "/reset-password" ||
      url.pathname === "/household-invitations")
  ) {
    return tokens[0] || undefined;
  }
}
