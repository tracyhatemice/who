import assert from "node:assert/strict";
import test from "node:test";
import { ApiError, api, setUnauthorizedHandler, url } from "./api.js";
import {
  buildAuthGateTarget,
  buildAuthGateUrl,
  createAuthGateRedirector,
  resolveAuthErrorCode,
} from "./authRedirect.js";

function mockDocumentBaseURI(t, baseURI) {
  const prevDocument = globalThis.document;
  globalThis.document = { baseURI };
  t.after(() => {
    if (prevDocument === undefined) {
      delete globalThis.document;
    } else {
      globalThis.document = prevDocument;
    }
  });
}

function mockFetch(t, impl) {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = impl;
  t.after(() => {
    if (prevFetch === undefined) {
      delete globalThis.fetch;
    } else {
      globalThis.fetch = prevFetch;
    }
  });
}

test("resolveAuthErrorCode returns session_revoked for 403 or authenticated 401", () => {
  assert.equal(resolveAuthErrorCode(403, true), "session_revoked");
  assert.equal(resolveAuthErrorCode(403, false), "session_revoked");
  assert.equal(resolveAuthErrorCode(401, true), "session_revoked");
  assert.equal(resolveAuthErrorCode(401, false), "");
  assert.equal(resolveAuthErrorCode(500, true), "");
});

test("buildAuthGateTarget and buildAuthGateUrl resolve root and subpath mounts cleanly", (t) => {
  assert.equal(buildAuthGateTarget(""), "");
  assert.equal(buildAuthGateTarget("   "), "");
  assert.equal(
    buildAuthGateTarget("session_revoked"),
    "?auth_error=session_revoked",
  );
  assert.equal(buildAuthGateTarget("bad code"), "?auth_error=bad%20code");

  mockDocumentBaseURI(t, "https://who.example.com/#/ddns");
  assert.equal(
    buildAuthGateUrl("session_revoked", url),
    "https://who.example.com/?auth_error=session_revoked",
  );
  assert.equal(buildAuthGateUrl("", url), "https://who.example.com/");

  globalThis.document = {
    baseURI: "https://who.example.com/who/?stale=1#/audit",
  };
  assert.equal(
    buildAuthGateUrl("session_revoked", url),
    "https://who.example.com/who/?auth_error=session_revoked",
  );
  assert.equal(buildAuthGateUrl("", url), "https://who.example.com/who/");
});

test("createAuthGateRedirector enforces one-shot redirect and respects dev/no-window guards", (t) => {
  mockDocumentBaseURI(t, "https://who.example.com/who/");

  const devCalls = [];
  const devRedirect = createAuthGateRedirector({
    isDev: () => true,
    hasWindow: () => true,
    assign: (target) => devCalls.push(target),
  });
  assert.equal(devRedirect("session_revoked"), false);
  assert.deepEqual(devCalls, []);

  const ssrCalls = [];
  const ssrRedirect = createAuthGateRedirector({
    isDev: () => false,
    hasWindow: () => false,
    assign: (target) => ssrCalls.push(target),
  });
  assert.equal(ssrRedirect("session_revoked"), false);
  assert.deepEqual(ssrCalls, []);

  // Production parallel 403 then 401 race: only the first redirect executes
  const prodCalls = [];
  const prodRedirect = createAuthGateRedirector({
    isDev: () => false,
    hasWindow: () => true,
    assign: (target) => prodCalls.push(target),
  });
  assert.equal(prodRedirect("session_revoked"), true);
  assert.equal(prodRedirect(""), false);
  assert.equal(prodRedirect("session_revoked"), false);
  assert.deepEqual(prodCalls, [
    "https://who.example.com/who/?auth_error=session_revoked",
  ]);

  // Clean signOut redirect carries no auth_error query parameter
  const signOutCalls = [];
  const signOutRedirect = createAuthGateRedirector({
    isDev: () => false,
    hasWindow: () => true,
    assign: (target) => signOutCalls.push(target),
  });
  assert.equal(signOutRedirect(""), true);
  assert.deepEqual(signOutCalls, ["https://who.example.com/who/"]);
});

test("api() parallel 403/401 race triggers single session_revoked redirect regardless of arrival order", async (t) => {
  mockDocumentBaseURI(t, "https://who.example.com/who/#/ddns");
  t.after(() => setUnauthorizedHandler(null));

  // Case 1: 403 allowlist denial arrives before concurrent 401
  {
    let authenticated = true;
    const redirects = [];
    const redirect = createAuthGateRedirector({
      isDev: () => false,
      hasWindow: () => true,
      assign: (target) => redirects.push(target),
    });

    setUnauthorizedHandler((status, _data) => {
      const code = resolveAuthErrorCode(status, authenticated);
      authenticated = false;
      redirect(code);
    });

    mockFetch(t, async (targetUrl) => {
      const u = String(targetUrl);
      if (u.endsWith("/api/v1/ddns")) {
        return new Response(
          JSON.stringify({ error: "account is not permitted by allowlist" }),
          { status: 403, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(
        JSON.stringify({ error: "authentication required" }),
        { status: 401, headers: { "Content-Type": "application/json" } },
      );
    });

    const settled = await Promise.allSettled([
      api("GET", "/ddns"),
      api("GET", "/records"),
    ]);
    assert.equal(settled[0].status, "rejected");
    assert.equal(settled[1].status, "rejected");
    assert.ok(settled[0].reason instanceof ApiError);
    assert.equal(settled[0].reason.status, 403);
    assert.equal(settled[1].reason.status, 401);
    assert.deepEqual(redirects, [
      "https://who.example.com/who/?auth_error=session_revoked",
    ]);
  }

  // Case 2: 401 arrives before concurrent 403 while session was authenticated
  {
    let authenticated = true;
    const redirects = [];
    const redirect = createAuthGateRedirector({
      isDev: () => false,
      hasWindow: () => true,
      assign: (target) => redirects.push(target),
    });

    setUnauthorizedHandler((status, _data) => {
      const code = resolveAuthErrorCode(status, authenticated);
      authenticated = false;
      redirect(code);
    });

    mockFetch(t, async (targetUrl) => {
      const u = String(targetUrl);
      if (u.endsWith("/api/v1/records")) {
        return new Response(
          JSON.stringify({ error: "authentication required" }),
          { status: 401, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(
        JSON.stringify({ error: "account is not permitted by allowlist" }),
        { status: 403, headers: { "Content-Type": "application/json" } },
      );
    });

    const settled = await Promise.allSettled([
      api("GET", "/records"),
      api("GET", "/secrets"),
    ]);
    assert.equal(settled[0].status, "rejected");
    assert.equal(settled[1].status, "rejected");
    assert.deepEqual(redirects, [
      "https://who.example.com/who/?auth_error=session_revoked",
    ]);
  }

  // Case 3: Non-auth 403 (e.g. CSRF error) must NOT trigger unauthorizedHandler
  {
    let handlerCalled = false;
    setUnauthorizedHandler(() => {
      handlerCalled = true;
    });
    mockFetch(t, async () =>
      new Response(JSON.stringify({ error: "missing or invalid CSRF header" }), {
        status: 403,
        headers: { "Content-Type": "application/json" },
      }),
    );

    await assert.rejects(
      () => api("POST", "/records", { iam: "home" }),
      (err) => err instanceof ApiError && err.status === 403,
    );
    assert.equal(handlerCalled, false);
  }
});
