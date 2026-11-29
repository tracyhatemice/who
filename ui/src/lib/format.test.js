import assert from "node:assert/strict";
import test from "node:test";
import { recordBadges } from "./format.js";

test("recordBadges includes explicit storage state alongside kind/family badge", () => {
  assert.deepEqual(recordBadges(null), []);

  assert.deepEqual(
    recordBadges({ iam: "wan-v4", ip: "203.0.113.10", ephemeral: false, isAlias: false }),
    [
      { label: "Persisted", tone: "outline" },
      { label: "IPv4", tone: "success" },
    ],
  );

  assert.deepEqual(
    recordBadges({ iam: "wan-v6", ips: ["2001:db8::1"], ephemeral: false, isAlias: false }),
    [
      { label: "Persisted", tone: "outline" },
      { label: "IPv6", tone: "brand" },
    ],
  );

  assert.deepEqual(
    recordBadges({ iam: "empty-host", ip: "", ephemeral: false, isAlias: false }),
    [
      { label: "Persisted", tone: "outline" },
      { label: "Unset", tone: "neutral" },
    ],
  );

  assert.deepEqual(
    recordBadges({ iam: "home-cluster", isAlias: true, ephemeral: false, alias: ["a", "b"] }),
    [
      { label: "Persisted", tone: "outline" },
      { label: "Alias", tone: "brand" },
    ],
  );

  assert.deepEqual(
    recordBadges({ iam: "temp-v4", ip: "198.51.100.7", ephemeral: true, isAlias: false }),
    [
      { label: "Ephemeral", tone: "warning", dot: true },
      { label: "IPv4", tone: "success" },
    ],
  );

  assert.deepEqual(
    recordBadges({ iam: "temp-v6", ip: "fe80::1", ephemeral: true, isAlias: false }),
    [
      { label: "Ephemeral", tone: "warning", dot: true },
      { label: "IPv6", tone: "brand" },
    ],
  );

  assert.deepEqual(
    recordBadges({ iam: "temp-unset", ip: "", ephemeral: true, isAlias: false }),
    [
      { label: "Ephemeral", tone: "warning", dot: true },
      { label: "Unset", tone: "neutral" },
    ],
  );
});
