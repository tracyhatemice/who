import assert from "node:assert/strict";
import test from "node:test";
import { deliveryKindLabel } from "./format.js";
import {
  formatSecretSummary,
  getProviderSpec,
  hasMissingRequiredSecret,
  PROVIDERS,
  providerLabel,
  selectDefaultSecretId,
} from "./providers.js";

test("PROVIDERS registry and labels generalize DDNS providers", () => {
  assert.ok(PROVIDERS.length >= 1);
  const r53 = getProviderSpec("ROUTE53");
  assert.equal(r53?.id, "route53");
  assert.equal(r53?.label, "AWS Route53");
  assert.equal(r53?.zoneIdRequired, true);
  assert.equal(providerLabel("route53"), "AWS Route53");
  assert.equal(providerLabel("cloudflare"), "Cloudflare");
  assert.equal(providerLabel(""), "DDNS");
  assert.equal(deliveryKindLabel("ddns"), "DDNS");
});

test("formatSecretSummary and hasMissingRequiredSecret handle masked vs structural-restore secrets", () => {
  const populated = {
    provider: "route53",
    credentials: {
      access_key: "AKIAIOSFODNN7EXAMPLE",
      secret_key: "••••••••",
    },
  };
  assert.equal(formatSecretSummary(populated), "AKIAIOSFODNN7EXAMPLE");
  assert.equal(hasMissingRequiredSecret(populated), false);

  const structuralBlank = {
    provider: "route53",
    credentials: {
      access_key: "AKIAIOSFODNN7EXAMPLE",
      secret_key: "",
    },
  };
  assert.equal(hasMissingRequiredSecret(structuralBlank), true);
  assert.equal(
    formatSecretSummary(structuralBlank),
    "AKIAIOSFODNN7EXAMPLE · Secret missing",
  );

  const secretOnlyProvider = {
    provider: "cloudflare",
    credentials: {
      api_token: "••••••••",
    },
  };
  assert.equal(formatSecretSummary(secretOnlyProvider), "Configured");
});

test("selectDefaultSecretId preserves matching secret or auto-selects single candidate", () => {
  const secrets = [
    { id: 10, name: "aws-a", provider: "route53" },
    { id: 11, name: "aws-b", provider: "route53" },
    { id: 20, name: "cf-only", provider: "cloudflare" },
  ];
  assert.equal(selectDefaultSecretId(secrets, "route53", "11"), "11");
  assert.equal(selectDefaultSecretId(secrets, "route53", "20"), "");
  assert.equal(selectDefaultSecretId(secrets, "cloudflare", "11"), "20");
  assert.equal(selectDefaultSecretId([], "route53", ""), "");
});
