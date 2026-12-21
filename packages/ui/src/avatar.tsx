import type { Skin } from "@amuniva/design-tokens";

const paths = {
  leaf: "M20 4C10 3 4 8 5 15c2 8 17 4 15-11ZM4 21l11-11",
  sprout:
    "M12 21v-8m0 4C5 17 3 13 3 8c6 0 9 3 9 9Zm0-4c0-6 3-9 9-9 0 5-3 9-9 9Z",
  mountain: "m2 20 7-13 4 7 4-10 5 16H2Zm5-9 2 2 2-2m4-2 2 2 2-2",
  sun: "M17 12a5 5 0 1 1-10 0 5 5 0 0 1 10 0ZM12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1",
  moon: "M20 16A9 9 0 0 1 9 4a9 9 0 1 0 11 12Z",
  wave: "M2 16c5 0 5-8 11-8 3 0 5 2 5 5-2-2-5-1-5 2 0 2 3 4 9 4M2 21c4 0 5-2 8-2",
  cactus:
    "M10 21V6a2 2 0 0 1 4 0v6h2V9a2 2 0 0 1 4 0v4a3 3 0 0 1-3 3h-3v5m-4-8H7a3 3 0 0 1-3-3V8a2 2 0 0 1 4 0v1h2m-3 12h10",
  bird: "M2 14h5l4-6a4 4 0 0 1 7 1l4 2-4 2c0 4-3 6-7 6-3 0-5-1-6-3l-3-2Zm13-4h.01",
  fish: "M3 12c4-7 10-7 14-2l4-3v10l-4-3c-4 5-10 5-14-2Zm6 0h.01",
  cat: "M4 13V5l5 4h6l5-4v8a8 7 0 0 1-16 0Zm5 0h.01m6 0h.01m-4 3h2",
  fox: "m3 4 6 5h6l6-5-1 11-8 6-8-6-1-11Zm1 11 5 1 3 5 3-5 5-1M8 13h.01m8 0h.01",
  owl: "M5 9V4l4 3h6l4-3v5c3 7-1 12-7 12S2 16 5 9Zm4 3h.01m6 0h.01m-4 4 1 1 1-1",
  hummingbird:
    "M3 20l5-8L4 4c5 0 8 3 9 6 1-3 4-4 6-2l3 1-4 2c0 4-4 6-8 6l-7 3Zm13-10h.01",
  pineapple:
    "M18 15c0 4-2 7-6 7s-6-3-6-7 2-7 6-7 6 3 6 7ZM8 9 6 4l4 2 2-4 2 4 4-2-2 5m-9 5 9 5m-8-8 9 5m0-3-9 6m8-8-9 5",
  coffee:
    "M4 9h13v4a5 5 0 0 1-5 5H9a5 5 0 0 1-5-5V9Zm13 1h1a3 3 0 0 1 0 6h-2M3 21h17M9 6V3m4 3V3",
} as const;

export type AvatarIcon = keyof typeof paths;

export function Avatar({
  displayName,
  email,
  icon,
  color,
  size = "md",
  label,
}: {
  displayName?: string | null;
  email?: string;
  icon?: AvatarIcon | null;
  color?: Skin | null;
  size?: "sm" | "md" | "lg";
  label?: string;
}) {
  const name = displayName?.trim();
  const initials = name
    ? name
        .split(/\s+/u)
        .slice(0, 2)
        .map((word) => [...word][0])
        .join("")
    : [...(email ?? "")][0];
  // Keep decorative initials out of the visible label of a menu trigger.
  const decorative = size === "sm" && !label && !icon;
  return (
    <span
      data-initials={decorative ? initials?.toUpperCase() : undefined}
      className="ui-avatar"
      data-avatar-size={size}
      data-avatar-color={icon ? (color ?? "green") : "green"}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      {icon ? (
        <svg
          className="ui-icon"
          aria-hidden="true"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d={paths[icon]} />
        </svg>
      ) : (
        !decorative && initials?.toUpperCase()
      )}
    </span>
  );
}
