// jsdom does not provide a browser Request implementation; Node's Request
// rejects relative URLs. openapi-fetch captures globalThis.Request and
// globalThis.fetch when the client module is evaluated, so this module must be
// imported before it.
const NativeRequest = globalThis.Request;

class RelativeRequest extends NativeRequest {
  constructor(input: RequestInfo | URL, init?: RequestInit) {
    super(
      typeof input === "string" && input.startsWith("/")
        ? `http://localhost${input}`
        : input,
      init,
    );
  }
}

let currentFetch: typeof fetch = () =>
  Promise.reject(new TypeError("Test fetch not configured"));

globalThis.Request = RelativeRequest as typeof Request;
globalThis.fetch = ((...args: Parameters<typeof fetch>) =>
  currentFetch(...args)) as typeof fetch;

export function setTestFetch(fetchImplementation: typeof fetch) {
  currentFetch = fetchImplementation;
}
