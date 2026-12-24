import { useLayoutEffect, useRef } from "react";
import type { useEventWrite } from "../../lib/use-event-write";
// The mutation refreshes the list before it settles. Wait for React to
// re-enable the surviving buttons before moving focus.
export function useExpenseFocus({
  isPending,
  isSuccess,
}: ReturnType<typeof useEventWrite>) {
  const heading = useRef<HTMLHeadingElement>(null);
  const pending = useRef<{
    next: HTMLButtonElement | null;
    title: HTMLElement | null;
  } | null>(null);
  useLayoutEffect(() => {
    if (isPending || !pending.current) return;
    const { next, title } = pending.current;
    pending.current = null;
    if (isSuccess) (next?.isConnected ? next : title)?.focus();
  }, [isPending, isSuccess]);
  function remember(button: HTMLButtonElement) {
    pending.current = {
      next:
        button.closest("li")?.nextElementSibling?.querySelector("button") ??
        null,
      title:
        heading.current ??
        button.closest("dialog")?.querySelector("h2") ??
        null,
    };
  }
  return { heading, remember };
}
