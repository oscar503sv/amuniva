import { ApiError } from "@amuniva/api-client";
import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { I18n } from "./i18n";
import { RequestError } from "./request-error";

it.each([429, 503])(
  "announces only the countdown on a %i with Retry-After",
  (status) => {
    const container = document.createElement("div");
    document.body.append(container);
    const observer = new MutationObserver(() => {});
    observer.observe(container, { childList: true, subtree: true });
    try {
      render(
        <I18n initial="en">
          <RequestError
            error={
              new ApiError(
                new Response(null, {
                  status,
                  headers: { "Retry-After": "30" },
                }),
              )
            }
            onRetry={vi.fn()}
          />
        </I18n>,
        { container },
      );

      const records = observer.takeRecords();
      expect(
        records.some(
          ({ target, addedNodes, removedNodes }) =>
            target instanceof Element &&
            target.matches('[aria-live="assertive"]') &&
            addedNodes.length + removedNodes.length > 0,
        ),
      ).toBe(false);
      expect(container.querySelector('[aria-live="polite"]')).toHaveTextContent(
        /try again in 30 s/i,
      );
      expect(screen.getByRole("button", { name: "Try again" })).toBeDisabled();
    } finally {
      observer.disconnect();
      container.remove();
    }
  },
);
