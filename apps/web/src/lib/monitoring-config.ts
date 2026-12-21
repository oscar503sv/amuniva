// Keep in sync with the proxy entrypoint. Validate before loading any SDK code.
const project =
  /^https:\/\/[a-zA-Z0-9_]+@[a-zA-Z0-9.-]+(?::([0-9]{1,5}))?\/[0-9]+$/;
const label = /^[a-zA-Z0-9_.-]{1,64}$/;

export function monitoringConfig(meta: HTMLMetaElement | null) {
  if (!meta) return;
  const {
    content: dsn,
    dataset: { environment, release },
  } = meta;
  const match = project.exec(dsn);
  if (
    !match ||
    !environment ||
    !release ||
    !label.test(environment) ||
    !label.test(release)
  )
    return;
  const port = Number(match[1] ?? 443);
  if (port < 1 || port > 65535) return;
  return { dsn, environment, release };
}
