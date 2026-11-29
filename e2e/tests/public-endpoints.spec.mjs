import net from "node:net";
import { expect, test } from "@playwright/test";
import { apiFetch, rawAppFetch } from "./helpers.mjs";

const createdRecords = [];

function parseHeaderLines(bodyText) {
  return bodyText
    .trim()
    .split(/\r?\n/)
    .filter(Boolean)
    .map((line) => {
      const sepIdx = line.indexOf(": ");
      expect(sepIdx).toBeGreaterThan(0);
      return {
        name: line.slice(0, sepIdx),
        value: line.slice(sepIdx + 2),
      };
    });
}

test.describe("Public Reflection, Alias, and Token Endpoints", () => {
  test.afterAll(async () => {
    for (const iam of [...createdRecords].reverse()) {
      await apiFetch("DELETE", `/records/${encodeURIComponent(iam)}`);
    }
    createdRecords.length = 0;
  });

  test("GET /healthz returns 200 ok", async () => {
    const res = await rawAppFetch("GET", "/healthz");
    expect(res.status).toBe(200);
    expect(res.text.trim()).toBe("ok");
  });

  test("GET /whoami and GET /whoami/headers reflect Traefik peer IP and sorted headers", async () => {
    const whoamiRes = await rawAppFetch("GET", "/whoami");
    expect(whoamiRes.status).toBe(200);
    const detectedIP = whoamiRes.text.trim();
    expect(net.isIP(detectedIP)).not.toBe(0);

    // Default Traefik config ignores untrusted client X-Forwarded-For and overwrites with peer IP.
    const spoofedRes = await rawAppFetch("GET", "/whoami", {
      headers: { "X-Forwarded-For": "203.0.113.42" },
    });
    expect(spoofedRes.status).toBe(200);
    expect(spoofedRes.text.trim()).toBe(detectedIP);

    const headersRes = await rawAppFetch("GET", "/whoami/headers");
    expect(headersRes.status).toBe(200);

    const parsed = parseHeaderLines(headersRes.text);
    expect(parsed.length).toBeGreaterThan(0);

    for (let i = 1; i < parsed.length; i++) {
      expect(parsed[i - 1].name <= parsed[i].name).toBe(true);
    }

    const headerMap = new Map(parsed.map((h) => [h.name, h.value]));
    expect(headerMap.get("X-Forwarded-Proto")).toBe("https");
    expect(headerMap.get("X-Forwarded-Host")).toBe("app.who.localhost:18443");

    const xff = headerMap.get("X-Forwarded-For");
    const realIP = headerMap.get("X-Real-Ip");
    expect(xff || realIP).toBeTruthy();
    if (xff) {
      const lastHop = xff.split(",").pop().trim();
      expect(lastHop).toBe(detectedIP);
    }
    if (realIP) {
      expect(realIP).toBe(detectedIP);
    }
  });

  test("GET /iam and GET /whois support IPv4, IPv6, invalid-IP fallback, and 404", async () => {
    createdRecords.push("e2e-pub-v4", "e2e-pub-v6", "e2e-pub-fallback");

    const whoamiRes = await rawAppFetch("GET", "/whoami");
    expect(whoamiRes.status).toBe(200);
    const detectedIP = whoamiRes.text.trim();

    const iamV4 = await rawAppFetch("GET", "/iam/e2e-pub-v4/198.51.100.10");
    expect(iamV4.status).toBe(200);
    expect(iamV4.text.trim()).toBe("198.51.100.10");

    const whoisV4 = await rawAppFetch("GET", "/whois/e2e-pub-v4");
    expect(whoisV4.status).toBe(200);
    expect(whoisV4.text.trim()).toBe("198.51.100.10");

    const iamV6 = await rawAppFetch("GET", "/iam/e2e-pub-v6/2001:db8::10");
    expect(iamV6.status).toBe(200);
    expect(iamV6.text.trim()).toBe("2001:db8::10");

    const whoisV6 = await rawAppFetch("GET", "/whois/e2e-pub-v6");
    expect(whoisV6.status).toBe(200);
    expect(whoisV6.text.trim()).toBe("2001:db8::10");

    const iamFallback = await rawAppFetch("GET", "/iam/e2e-pub-fallback/not-an-ip");
    expect(iamFallback.status).toBe(200);
    expect(iamFallback.text.trim()).toBe(detectedIP);

    const whoisFallback = await rawAppFetch("GET", "/whois/e2e-pub-fallback");
    expect(whoisFallback.status).toBe(200);
    expect(whoisFallback.text.trim()).toBe(detectedIP);

    const missing = await rawAppFetch("GET", "/whois/e2e-does-not-exist");
    expect(missing.status).toBe(404);
  });

  test("alias resolves member IPs newline-separated and rejects /iam updates with 400", async () => {
    await rawAppFetch("GET", "/iam/e2e-pub-v4/198.51.100.10");
    await rawAppFetch("GET", "/iam/e2e-pub-v6/2001:db8::10");
    if (!createdRecords.includes("e2e-pub-v4")) createdRecords.push("e2e-pub-v4");
    if (!createdRecords.includes("e2e-pub-v6")) createdRecords.push("e2e-pub-v6");

    const createAlias = await apiFetch("POST", "/records", {
      body: {
        iam: "e2e-pub-alias",
        isAlias: true,
        alias: ["e2e-pub-v4", "e2e-pub-v6"],
      },
    });
    expect(createAlias.status).toBe(201);
    createdRecords.push("e2e-pub-alias");

    const whoisAlias = await rawAppFetch("GET", "/whois/e2e-pub-alias");
    expect(whoisAlias.status).toBe(200);
    expect(whoisAlias.text.trim()).toBe("198.51.100.10\n2001:db8::10");

    const iamAlias = await rawAppFetch("GET", "/iam/e2e-pub-alias");
    expect(iamAlias.status).toBe(400);
  });

  test("per-record bearer token protects /iam and strips query token from access logs", async () => {
    const createRec = await apiFetch("POST", "/records", {
      body: { iam: "e2e-pub-tok", ip: "198.51.100.15" },
    });
    expect(createRec.status).toBe(201);
    createdRecords.push("e2e-pub-tok");

    const tokRes = await apiFetch("POST", "/records/e2e-pub-tok/token", {
      body: { clear: false },
    });
    expect(tokRes.status).toBe(200);
    expect(tokRes.data?.hasToken).toBe(true);
    const token = tokRes.data?.token;
    expect(typeof token).toBe("string");
    expect(token.length).toBeGreaterThan(16);

    const unauthUpdate = await rawAppFetch("GET", "/iam/e2e-pub-tok/198.51.100.20");
    expect(unauthUpdate.status).toBe(401);

    const bearerUpdate = await rawAppFetch("GET", "/iam/e2e-pub-tok/198.51.100.20", {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(bearerUpdate.status).toBe(200);
    expect(bearerUpdate.text.trim()).toBe("198.51.100.20");

    const headerUpdate = await rawAppFetch("GET", "/iam/e2e-pub-tok/198.51.100.21", {
      headers: { "X-Who-Token": token },
    });
    expect(headerUpdate.status).toBe(200);
    expect(headerUpdate.text.trim()).toBe("198.51.100.21");

    const queryUpdate = await rawAppFetch(
      "GET",
      `/iam/e2e-pub-tok/198.51.100.22?token=${encodeURIComponent(token)}`,
    );
    expect(queryUpdate.status).toBe(200);
    expect(queryUpdate.text.trim()).toBe("198.51.100.22");

    let logItems = [];
    await expect
      .poll(
        async () => {
          const logsRes = await apiFetch(
            "GET",
            "/access-logs?iam=e2e-pub-tok&pageSize=20",
          );
          expect(logsRes.status).toBe(200);
          logItems = logsRes.data?.items ?? [];
          return logItems.length;
        },
        { timeout: 5_000, intervals: [150] },
      )
      .toBeGreaterThanOrEqual(4);

    for (const item of logItems) {
      expect(item.iam).toBe("e2e-pub-tok");
      expect(item.path).not.toContain("?");
      expect(item.path).not.toContain("token=");
      expect(item.path).not.toContain(token);
    }

    const loggedPaths = logItems.map((item) => item.path);
    expect(loggedPaths).toContain("/iam/e2e-pub-tok/198.51.100.22");
  });
});
