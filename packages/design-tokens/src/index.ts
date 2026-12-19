export const colors = {
  green: "#275E4C",
  sage: "#A7CCB1",
  ivory: "#F6F3EA",
  peach: "#E8B6A0",
  ink: "#233B32",
  surface: "#FFFDF8",
  muted: "#52655A",
  border: "#738578",
  "border-subtle": "#233B321A",
  divider: "#233B3226",
  "skeleton-highlight": "#FFFDF8AA",
  danger: "#8B312B",
  warning: "#704808",
} as const;

export const typography = {
  family: '"Plus Jakarta Sans Variable", system-ui, sans-serif',
  caption: "0.875rem",
  body: "1rem",
  subtitle: "1.25rem",
  title: "clamp(1.95rem, 4vw, 3rem)",
  display: "clamp(2.5rem, 6vw, 4.25rem)",
} as const;

export const space = {
  xs: "0.25rem",
  sm: "0.5rem",
  md: "0.75rem",
  lg: "1rem",
  xl: "1.5rem",
  section: "2rem",
  panel: "clamp(1.5rem, 5vw, 3rem)",
} as const;

export const radius = {
  control: "0.75rem",
  card: "1.5rem",
  pill: "999px",
} as const;

export const elevation = {
  low: "0 2px 5px #233b3210",
  raised: "0 12px 36px #233b3214",
} as const;

export const motion = {
  fast: "120ms",
  normal: "200ms",
  slow: "320ms",
  enter: "cubic-bezier(0.16, 1, 0.3, 1)",
  state: "ease-in-out",
  distance: "0.375rem",
  reducedDuration: "0ms",
  reducedDistance: "0rem",
} as const;

export const skins = [
  "green",
  "sage",
  "moss",
  "clay",
  "terracotta",
  "sand",
  "ocean",
  "plum",
  "charcoal",
] as const;
export type Skin = (typeof skins)[number];
