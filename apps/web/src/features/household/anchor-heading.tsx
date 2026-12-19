import { useRouterState } from "@tanstack/react-router";
import { useEffect, useRef } from "react";
import type { ReactNode } from "react";

// Menu links to a section use a URL hash. The router scrolls to the section,
// but keyboard and screen-reader focus must follow, so the heading is
// focusable and takes focus when the hash matches, including when the section
// mounts after its data loads. No smooth scrolling is added, so
// prefers-reduced-motion is respected by default.
export function AnchorHeading({
  anchor,
  children,
}: {
  anchor: string;
  children: ReactNode;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const hash = useRouterState({ select: (state) => state.location.hash });
  useEffect(() => {
    if (hash === anchor) heading.current?.focus();
  }, [hash, anchor]);
  return (
    <h3 ref={heading} tabIndex={-1} className="household-anchor-heading">
      {children}
    </h3>
  );
}
