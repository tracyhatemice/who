import http from "node:http";

const port = Number.parseInt(process.env.PORT || "9999", 10);
const requests = [];

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    req.on("data", (chunk) => chunks.push(chunk));
    req.on("end", () => resolve(Buffer.concat(chunks).toString("utf8")));
    req.on("error", reject);
  });
}

function send(res, statusCode, contentType, body) {
  res.writeHead(statusCode, { "Content-Type": contentType });
  res.end(body);
}

const server = http.createServer(async (req, res) => {
  try {
    const url = new URL(req.url || "/", "http://localhost");
    const { pathname } = url;

    if (req.method === "GET" && pathname === "/healthz") {
      return send(res, 200, "text/plain; charset=utf-8", "ok\n");
    }

    if (req.method === "GET" && pathname === "/_requests") {
      const kind = url.searchParams.get("kind");
      const filtered = kind ? requests.filter((entry) => entry.kind === kind) : requests;
      return send(res, 200, "application/json; charset=utf-8", JSON.stringify(filtered));
    }

    if (req.method === "DELETE" && pathname === "/_requests") {
      requests.length = 0;
      return send(res, 200, "application/json; charset=utf-8", JSON.stringify({ ok: true }));
    }

    const ddnsMatch = /^\/2013-04-01\/hostedzone\/([^/]+)\/rrset$/.exec(pathname);
    if (req.method === "POST" && ddnsMatch) {
      const zoneId = decodeURIComponent(ddnsMatch[1]);
      const body = await readBody(req);
      requests.push({
        kind: "ddns",
        method: req.method,
        path: pathname,
        zoneId,
        headers: req.headers,
        body,
        receivedAt: new Date().toISOString(),
      });

      if (zoneId === "FAILZONE") {
        return send(
          res,
          400,
          "application/xml; charset=utf-8",
          `<?xml version="1.0" encoding="UTF-8"?>
<ErrorResponse xmlns="https://route53.amazonaws.com/doc/2013-04-01/">
  <Error>
    <Type>Sender</Type>
    <Code>NoSuchHostedZone</Code>
    <Message>No hosted zone found with ID: FAILZONE</Message>
  </Error>
  <RequestId>e2e-failzone</RequestId>
</ErrorResponse>`,
        );
      }

      return send(
        res,
        200,
        "application/xml; charset=utf-8",
        `<?xml version="1.0" encoding="UTF-8"?>
<ChangeResourceRecordSetsResponse xmlns="https://route53.amazonaws.com/doc/2013-04-01/"><ChangeInfo><Id>/change/C1E2E</Id><Status>PENDING</Status></ChangeInfo></ChangeResourceRecordSetsResponse>`,
      );
    }

    if (pathname === "/hook" || pathname.startsWith("/hook/")) {
      const body = await readBody(req);
      requests.push({
        kind: "webhook",
        method: req.method || "GET",
        path: pathname,
        headers: req.headers,
        body,
        receivedAt: new Date().toISOString(),
      });

      if (pathname === "/hook/fail" || pathname.startsWith("/hook/fail/")) {
        return send(
          res,
          500,
          "application/json; charset=utf-8",
          JSON.stringify({ ok: false, error: "simulated webhook failure" }),
        );
      }

      return send(res, 200, "application/json; charset=utf-8", JSON.stringify({ ok: true }));
    }

    return send(res, 404, "application/json; charset=utf-8", JSON.stringify({ error: "not found" }));
  } catch (err) {
    if (!res.headersSent) {
      const statusCode = err instanceof URIError ? 400 : 500;
      return send(
        res,
        statusCode,
        "application/json; charset=utf-8",
        JSON.stringify({ error: statusCode === 400 ? "bad request" : "internal server error" }),
      );
    }
    res.destroy();
  }
});

server.listen(port, "0.0.0.0", () => {
  console.log(`mock-sink listening on :${port}`);
});

for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => {
    server.close(() => process.exit(0));
  });
}
