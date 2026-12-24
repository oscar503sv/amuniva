import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach, beforeEach, vi } from "vitest";

const matchMedia = window.matchMedia.bind(window);

beforeEach(() => {
  vi.stubGlobal("scrollTo", vi.fn());
  // JSDOM does not run CSS animations. Motion tests opt in and end them explicitly.
  vi.stubGlobal("matchMedia", (query: string) => {
    const result = matchMedia(query);
    if (query.startsWith("(prefers-reduced-motion:")) {
      Object.defineProperty(result, "matches", {
        value: query === "(prefers-reduced-motion: reduce)",
      });
    }
    return result;
  });
});

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  localStorage.clear();
  vi.unstubAllGlobals();
});
