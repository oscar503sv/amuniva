// Only synthetic traffic. Validate on the far side of Caddy, never log values.
import { readFileSync } from "node:fs";
import { createServer } from "node:https";

const headers = new Set([
  "host",
  "content-type",
  "content-length",
  "transfer-encoding",
  "accept-encoding",
  "user-agent",
  "connection",
]);
createServer(
  {
    cert: readFileSync("/collector/cert.pem"),
    key: readFileSync("/collector/key.pem"),
  },
  async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    const unexpected = Object.keys(req.headers).filter(
      (name) => !headers.has(name),
    );
    const valid =
      req.method === "POST" &&
      req.url === "/api/42/envelope/" &&
      req.headers.host === "collector.invalid" &&
      req.headers["content-type"] === "application/x-sentry-envelope" &&
      !unexpected.length &&
      /^(?:Go-http-client\/[\d.]+|Caddy\/[\d.]+)?$/.test(
        req.headers["user-agent"] ?? "",
      ) &&
      body.length > 0 &&
      !/PRIVATE|person@example|8123\.45/.test(body);
    if (!valid)
      console.error(
        "Collector rejected request, unexpected header count",
        unexpected.length,
      );
    res
      .writeHead(valid ? 202 : 422, {
        "Set-Cookie": "poison=true",
        "Retry-After": "7",
      })
      .end("must not reach the page");
  },
).listen(443);
