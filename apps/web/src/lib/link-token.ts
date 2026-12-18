export function takeLinkToken(
  location: Location,
  history: History,
): string | undefined {
  if (!(
    location.pathname === "/verify-email" ||
    location.pathname === "/reset-password"
  ))
    return;
  const tokens = new URLSearchParams(location.hash.slice(1)).getAll("token");
  if (location.hash)
    history.replaceState(
      history.state,
      "",
      location.pathname + location.search,
    );
  if (tokens.length === 1) return tokens[0] || undefined;
}
