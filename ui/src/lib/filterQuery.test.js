import assert from "node:assert/strict";
import test from "node:test";
import {
  addUniqueChip,
  DEFAULT_VALID_VIEWS,
  getSuggestions,
  matchesClientFilters,
  normalizeLegacyRoute,
  parseFilterInput,
  parseRouteHash,
  splitLiveFilterDraft,
} from "./filterQuery.js";

const ALLOWED_KEYS = [
  "endpoint",
  "iam",
  "method",
  "status",
  "ip",
  "changed",
  "user-agent",
];

const SAMPLE_SCHEMA = [
  {
    key: "endpoint",
    label: "Endpoint",
    description: "Public endpoint kind",
    options: [
      { value: "iam", label: "/iam", description: "Update IP" },
      { value: "whois", label: "/whois", description: "Resolve name" },
      { value: "whoami", label: "/whoami", description: "Client IP" },
    ],
  },
  {
    key: "status",
    label: "Status",
    description: "Rule status or HTTP class",
    options: ["enabled", "paused", "ok", "error"],
  },
  {
    key: "state",
    label: "State",
    description: "Record persistence",
    options: ["persisted", "ephemeral"],
  },
  {
    key: "ip",
    label: "IP",
    description: "Client or resolved IP",
  },
  {
    key: "user-agent",
    label: "User-Agent",
    description: "HTTP User-Agent substring",
  },
];

test("parseFilterInput handles IPv6, quoted values with spaces, multiple keys, and unknown keys", () => {
  const parsed = parseFilterInput(
    'endpoint:iam ip:2001:db8::1 user-agent:"curl/8.5 (Linux)" unknown:val https://example.com homelab',
    ALLOWED_KEYS,
  );

  assert.deepEqual(parsed.tokens, [
    { key: "endpoint", value: "iam" },
    { key: "ip", value: "2001:db8::1" },
    { key: "user-agent", value: "curl/8.5 (Linux)" },
  ]);
  assert.equal(parsed.text, "unknown:val https://example.com homelab");

  // Case-insensitive key canonicalization and incomplete trailing colon stays text
  const edge = parseFilterInput("IP:198.51.100.4 status: bob's", ALLOWED_KEYS);
  assert.deepEqual(edge.tokens, [{ key: "ip", value: "198.51.100.4" }]);
  assert.equal(edge.text, "status: bob's");

  // Unclosed quote stays in text rather than prematurely emitting truncated token
  const unclosed = parseFilterInput('user-agent:"curl/8.5 (Linux)', ALLOWED_KEYS);
  assert.deepEqual(unclosed.tokens, []);
  assert.equal(unclosed.text, 'user-agent:"curl/8.5 (Linux)');
});

test("splitLiveFilterDraft commits completed prefix tokens without leaking pending token drafts into text", () => {
  const pending = splitLiveFilterDraft("homelab status:en", ALLOWED_KEYS);
  assert.deepEqual(pending.committedTokens, []);
  assert.equal(pending.prefixText, "homelab");
  assert.equal(pending.trailingRaw, "status:en");
  assert.equal(pending.pendingTokenKey, "status");
  assert.equal(pending.text, "homelab");

  const withSpace = splitLiveFilterDraft("status:enabled homelab ", ALLOWED_KEYS);
  assert.deepEqual(withSpace.committedTokens, [
    { key: "status", value: "enabled" },
  ]);
  assert.equal(withSpace.prefixText, "homelab");
  assert.equal(withSpace.trailingRaw, "");
  assert.equal(withSpace.text, "homelab");

  const insideQuotes = splitLiveFilterDraft(
    'user-agent:"Mozilla/5.0 (X11',
    ALLOWED_KEYS,
  );
  assert.deepEqual(insideQuotes.committedTokens, []);
  assert.equal(insideQuotes.trailingRaw, 'user-agent:"Mozilla/5.0 (X11');
  assert.equal(insideQuotes.pendingTokenKey, "user-agent");
  assert.equal(insideQuotes.text, "");
});

test("getSuggestions suggests keys before ':' and merges static + dynamic values while excluding existing chips", () => {
  // Empty draft suggests all schema keys
  const allKeys = getSuggestions("", [], SAMPLE_SCHEMA, {});
  assert.equal(allKeys.mode, "key");
  assert.deepEqual(
    allKeys.items.map((i) => i.key),
    ["endpoint", "status", "state", "ip", "user-agent"],
  );

  // Prefix filters matching keys
  const stKeys = getSuggestions("st", [], SAMPLE_SCHEMA, {});
  assert.equal(stKeys.mode, "key");
  assert.deepEqual(
    stKeys.items.map((i) => i.key),
    ["status", "state"],
  );

  // Value mode merges static options and dynamic facets, deduplicates, and excludes active chips
  const chips = [
    { id: "status:enabled", key: "status", value: "enabled" },
    { id: "status:200", key: "status", value: "200" },
  ];
  const facets = {
    status: ["enabled", "200", "404", "error"],
    "user-agent": ["curl/8.5 (Linux)", "Mozilla/5.0 (X11)"],
  };

  const statusAll = getSuggestions("status:", chips, SAMPLE_SCHEMA, facets);
  assert.equal(statusAll.mode, "value");
  assert.equal(statusAll.key, "status");
  assert.deepEqual(
    statusAll.items.map((i) => i.value),
    ["paused", "ok", "error", "404"],
  );

  const statusPrefix = getSuggestions("status:e", chips, SAMPLE_SCHEMA, facets);
  assert.equal(statusPrefix.mode, "value");
  assert.equal(statusPrefix.key, "status");
  assert.deepEqual(
    statusPrefix.items.map((i) => i.value),
    ["error"],
  );

  // Supports quoted partial value and preceding free text
  const uaQuoted = getSuggestions('homelab user-agent:"curl', [], SAMPLE_SCHEMA, facets);
  assert.equal(uaQuoted.mode, "value");
  assert.equal(uaQuoted.key, "user-agent");
  assert.deepEqual(
    uaQuoted.items.map((i) => i.value),
    ["curl/8.5 (Linux)"],
  );

  // Unknown key before colon does not enter value mode
  const unknown = getSuggestions("https://example", [], SAMPLE_SCHEMA, facets);
  assert.equal(unknown.mode, "key");
  assert.deepEqual(unknown.items, []);
});

test("addUniqueChip appends unique chips and prevents duplicates", () => {
  let chips = [];
  chips = addUniqueChip(chips, "status", "enabled");
  chips = addUniqueChip(chips, "status", "paused");
  chips = addUniqueChip(chips, "status", "enabled");
  chips = addUniqueChip(chips, "status", "");

  assert.equal(chips.length, 2);
  assert.deepEqual(
    chips.map((c) => ({ key: c.key, value: c.value })),
    [
      { key: "status", value: "enabled" },
      { key: "status", value: "paused" },
    ],
  );
  assert.ok(chips[0].id);
  assert.notEqual(chips[0].id, chips[1].id);
});

test("matchesClientFilters enforces OR within same key, AND across keys, plus free text", () => {
  const items = [
    { iam: "home", state: "persisted", type: "ipv4", status: "enabled", ip: "203.0.113.1" },
    { iam: "lab", state: "persisted", type: "ipv6", status: "paused", ip: "2001:db8::1" },
    { iam: "guest", state: "ephemeral", type: "ipv4", status: "enabled", ip: "198.51.100.2" },
    { iam: "office", state: "persisted", type: "ipv4", status: "error", ip: "192.0.2.5" },
  ];

  const matchers = {
    state: (item, v) => item.state === v.toLowerCase(),
    type: (item, v) => item.type === v.toLowerCase(),
    status: (item, v) => item.status === v.toLowerCase(),
    text: (item) => [item.iam, item.ip],
  };

  // OR within same key (`status:enabled` OR `status:paused`)
  const statusOr = items.filter((item) =>
    matchesClientFilters(
      item,
      [
        { key: "status", value: "enabled" },
        { key: "status", value: "paused" },
      ],
      "",
      matchers,
    ),
  );
  assert.deepEqual(
    statusOr.map((i) => i.iam),
    ["home", "lab", "guest"],
  );

  // AND across keys (`state:persisted` AND `type:ipv4`)
  const multiKey = items.filter((item) =>
    matchesClientFilters(
      item,
      [
        { key: "state", value: "persisted" },
        { key: "type", value: "ipv4" },
      ],
      "",
      matchers,
    ),
  );
  assert.deepEqual(
    multiKey.map((i) => i.iam),
    ["home", "office"],
  );

  // Combined chips + free text substring
  const combined = items.filter((item) =>
    matchesClientFilters(
      item,
      [
        { key: "state", value: "persisted" },
        { key: "type", value: "ipv4" },
      ],
      "192.0.2",
      matchers,
    ),
  );
  assert.deepEqual(
    combined.map((i) => i.iam),
    ["office"],
  );
});

test("normalizeLegacyRoute maps legacy integrations hashes and preserves canonical routes", () => {
  assert.deepEqual(normalizeLegacyRoute("integrations"), {
    view: "ddns",
    sub: null,
  });
  assert.deepEqual(normalizeLegacyRoute("integrations", "ddns"), {
    view: "ddns",
    sub: null,
  });
  assert.deepEqual(normalizeLegacyRoute("integrations", "webhooks"), {
    view: "webhooks",
    sub: null,
  });
  assert.deepEqual(normalizeLegacyRoute("settings", "secrets"), {
    view: "settings",
    sub: "secrets",
  });
  assert.deepEqual(normalizeLegacyRoute("ddns"), {
    view: "ddns",
    sub: null,
  });
  assert.deepEqual(normalizeLegacyRoute("webhooks"), {
    view: "webhooks",
    sub: null,
  });
  assert.deepEqual(normalizeLegacyRoute("unknown", "ignored"), {
    view: "overview",
    sub: null,
  });
  assert.deepEqual(normalizeLegacyRoute(""), {
    view: "overview",
    sub: null,
  });
});

test("DEFAULT_VALID_VIEWS includes history and deliveries telemetry views", () => {
  assert.equal(DEFAULT_VALID_VIEWS.has("history"), true);
  assert.equal(DEFAULT_VALID_VIEWS.has("deliveries"), true);
});

test("parseRouteHash parses canonical routes, query params, legacy redirects, and unknown fallback", () => {
  assert.deepEqual(parseRouteHash("#/history?range=24h"), {
    view: "history",
    sub: null,
    query: { range: "24h" },
    queryString: "range=24h",
  });
  assert.deepEqual(parseRouteHash("#/deliveries?status=error&kind=webhook"), {
    view: "deliveries",
    sub: null,
    query: { status: "error", kind: "webhook" },
    queryString: "status=error&kind=webhook",
  });
  assert.deepEqual(parseRouteHash("#/integrations/webhooks"), {
    view: "webhooks",
    sub: null,
    query: {},
    queryString: "",
  });
  assert.deepEqual(parseRouteHash("#/unknown?foo=bar"), {
    view: "overview",
    sub: null,
    query: {},
    queryString: "",
  });
  assert.deepEqual(parseRouteHash("#/history"), {
    view: "history",
    sub: null,
    query: {},
    queryString: "",
  });
  assert.deepEqual(parseRouteHash(""), {
    view: "overview",
    sub: null,
    query: {},
    queryString: "",
  });
  assert.deepEqual(parseRouteHash("#/history?&"), {
    view: "history",
    sub: null,
    query: {},
    queryString: "",
  });
  assert.deepEqual(parseRouteHash("#/overview?tab=1"), {
    view: "overview",
    sub: null,
    query: { tab: "1" },
    queryString: "tab=1",
  });
});
