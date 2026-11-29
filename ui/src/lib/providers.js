export const SECRET_MASK = "••••••••";

export function selectDefaultSecretId(secrets, provider, currentSecretId = "") {
  const cleanProv = String(provider ?? "").trim().toLowerCase();
  const matching = (secrets ?? []).filter(
    (s) => String(s.provider ?? "").trim().toLowerCase() === cleanProv,
  );
  const cur = String(currentSecretId ?? "").trim();
  if (cur && matching.some((s) => String(s.id) === cur)) {
    return cur;
  }
  if (matching.length === 1) {
    return String(matching[0].id);
  }
  return "";
}

export const PROVIDERS = [
  {
    id: "route53",
    label: "AWS Route53",
    shortLabel: "Route53",
    zoneIdRequired: true,
    zoneIdLabel: "Hosted Zone ID",
    zoneIdPlaceholder: "Z0123456789ABCDEF",
    credentialFields: [
      {
        key: "access_key",
        label: "AWS Access Key ID",
        placeholder: "AKIAIOSFODNN7EXAMPLE",
        secret: false,
        required: true,
        hint: "IAM access key with ChangeResourceRecordSets permission.",
      },
      {
        key: "secret_key",
        label: "AWS Secret Access Key",
        placeholder: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
        secret: true,
        required: true,
        hint: "Used to sign Route53 API requests.",
      },
    ],
  },
];

export const DEFAULT_PROVIDER_ID = PROVIDERS[0].id;

const KNOWN_PROVIDER_LABELS = {
  route53: "AWS Route53",
  cloudflare: "Cloudflare",
};

export function getProviderSpec(id) {
  const clean = String(id ?? "").trim().toLowerCase();
  return PROVIDERS.find((p) => p.id === clean) ?? null;
}

export function providerLabel(id) {
  const clean = String(id ?? "").trim().toLowerCase();
  if (!clean) return "DDNS";
  return (
    getProviderSpec(clean)?.label ??
    KNOWN_PROVIDER_LABELS[clean] ??
    String(id).trim()
  );
}

export function hasMissingRequiredSecret(secret) {
  if (!secret) return false;
  const spec = getProviderSpec(secret.provider);
  if (!spec) return false;
  const creds = secret.credentials ?? {};
  return spec.credentialFields.some(
    (f) => f.secret && f.required && !creds[f.key],
  );
}

export function formatSecretSummary(secret) {
  if (!secret) return "—";
  const creds = secret.credentials ?? {};
  const spec = getProviderSpec(secret.provider);
  const parts = [];

  if (spec) {
    for (const f of spec.credentialFields) {
      if (!f.secret && creds[f.key]) {
        parts.push(creds[f.key]);
      }
    }
  } else {
    for (const [k, v] of Object.entries(creds)) {
      if (v && v !== SECRET_MASK) {
        parts.push(`${k}: ${v}`);
      }
    }
  }

  if (hasMissingRequiredSecret(secret)) {
    parts.push("Secret missing");
  }

  if (parts.length > 0) {
    return parts.join(" · ");
  }

  const hasAny = Object.values(creds).some(Boolean);
  return hasAny ? "Configured" : "Empty";
}
