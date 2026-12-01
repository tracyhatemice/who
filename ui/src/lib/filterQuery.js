export const DEFAULT_VALID_VIEWS = new Set([
  "overview",
  "records",
  "ddns",
  "webhooks",
  "touch",
  "access",
  "history",
  "deliveries",
  "audit",
  "settings",
]);

function buildAllowedKeyMap(allowedKeys) {
  const map = new Map();
  if (!allowedKeys) return map;
  for (const key of allowedKeys) {
    const clean = String(key ?? "").trim();
    if (clean) {
      map.set(clean.toLowerCase(), clean);
    }
  }
  return map;
}

function splitQuoteAwareSegments(raw) {
  const input = String(raw ?? "");
  const len = input.length;
  const segments = [];
  let i = 0;
  let hasUnclosedQuote = false;

  while (i < len) {
    while (i < len && /\s/.test(input[i])) i++;
    if (i >= len) break;

    const start = i;
    let quote = null;

    while (i < len) {
      const ch = input[i];
      if (quote) {
        if (ch === "\\" && i + 1 < len) {
          i += 2;
          continue;
        }
        if (ch === quote) {
          quote = null;
        }
        i++;
        continue;
      }

      if (/\s/.test(ch)) break;
      if ((ch === '"' || ch === "'") && (i === start || input[i - 1] === ":")) {
        quote = ch;
      }
      i++;
    }

    if (quote !== null) {
      hasUnclosedQuote = true;
    }
    segments.push({ raw: input.slice(start, i), start, end: i });
  }

  const trailingWhitespace = len > 0 && /\s$/.test(input) && !hasUnclosedQuote;
  return { segments, trailingWhitespace, hasUnclosedQuote };
}

function unquoteTokenValue(rawVal) {
  const s = String(rawVal ?? "");
  if (s.length === 0) return { ok: false, value: "" };
  const first = s[0];
  if (first !== '"' && first !== "'") {
    return { ok: true, value: s };
  }
  if (s.length < 2 || s[s.length - 1] !== first) {
    return { ok: false, value: s };
  }

  let out = "";
  for (let i = 1; i < s.length - 1; i++) {
    const ch = s[i];
    if (ch === "\\" && i + 1 < s.length - 1) {
      const next = s[i + 1];
      if (next === first || next === "\\") {
        out += next;
        i++;
        continue;
      }
    }
    if (ch === first) {
      // Unescaped quote inside string means mismatched quoting
      return { ok: false, value: s };
    }
    out += ch;
  }
  return { ok: true, value: out };
}

function stripPartialQuote(rawVal) {
  const s = String(rawVal ?? "");
  if (!s) return "";
  const first = s[0];
  if (first !== '"' && first !== "'") return s;
  if (s.length >= 2 && s[s.length - 1] === first) {
    return unquoteTokenValue(s).value;
  }
  return s.slice(1).replace(/\\(["'\\])/g, "$1");
}

/**
 * Parse a filter bar input string into structured `key:value` tokens and residual free text.
 * Preserves colons inside values (e.g. IPv6 `ip:2001:db8::1`) and spaces inside quotes
 * (e.g. `user-agent:"curl/8.5 (Linux)"`). Unknown keys stay in free text verbatim.
 *
 * @param {string} raw
 * @param {Iterable<string>} [allowedKeys]
 * @returns {{ tokens: { key: string, value: string }[], text: string }}
 */
export function parseFilterInput(raw, allowedKeys = []) {
  const allowedMap = buildAllowedKeyMap(allowedKeys);
  const { segments } = splitQuoteAwareSegments(raw);
  const tokens = [];
  const textParts = [];

  for (const seg of segments) {
    const match = /^([A-Za-z0-9_-]+):(.*)$/s.exec(seg.raw);
    if (match) {
      const canonicalKey = allowedMap.get(match[1].toLowerCase());
      if (canonicalKey) {
        const parsedVal = unquoteTokenValue(match[2]);
        if (parsedVal.ok && parsedVal.value.trim() !== "") {
          tokens.push({ key: canonicalKey, value: parsedVal.value });
          continue;
        }
      }
    }
    textParts.push(seg.raw);
  }

  return {
    tokens,
    text: textParts.join(" "),
  };
}

/**
 * Analyze an active live input draft: commit any completed tokens before the
 * trailing segment (or all segments when ending in unquoted whitespace) while
 * preventing an unfinished `key:...` token at the cursor from leaking into free text.
 *
 * @param {string} raw
 * @param {Iterable<string>} [allowedKeys]
 */
export function splitLiveFilterDraft(raw, allowedKeys = []) {
  const input = String(raw ?? "");
  const allowedMap = buildAllowedKeyMap(allowedKeys);
  const { segments, trailingWhitespace } = splitQuoteAwareSegments(input);

  let prefixRaw = "";
  let trailingRaw = "";
  if (trailingWhitespace || segments.length === 0) {
    prefixRaw = input;
    trailingRaw = "";
  } else {
    const last = segments[segments.length - 1];
    prefixRaw = input.slice(0, last.start);
    trailingRaw = last.raw;
  }

  const prefixParsed = parseFilterInput(prefixRaw, allowedKeys);
  const trailingKeyMatch = /^([A-Za-z0-9_-]+):(.*)$/s.exec(trailingRaw);
  const pendingTokenKey = trailingKeyMatch
    ? (allowedMap.get(trailingKeyMatch[1].toLowerCase()) ?? null)
    : null;

  const text = pendingTokenKey
    ? prefixParsed.text
    : [prefixParsed.text, trailingRaw].filter(Boolean).join(" ");

  return {
    committedTokens: prefixParsed.tokens,
    prefixText: prefixParsed.text,
    trailingRaw,
    pendingTokenKey,
    text,
  };
}

function normalizeOption(opt) {
  if (opt && typeof opt === "object") {
    const value = String(opt.value ?? "").trim();
    if (!value) return null;
    return {
      value,
      label: String(opt.label ?? value),
      description: opt.description ? String(opt.description) : "",
    };
  }
  const value = String(opt ?? "").trim();
  if (!value) return null;
  return { value, label: value, description: "" };
}

/**
 * Generate autocomplete key or value suggestions for the current filter draft.
 *
 * @param {string} draft
 * @param {{ id?: string, key: string, value: string }[]} [chips]
 * @param {{ key: string, label?: string, description?: string, facetKey?: string, options?: (string | { value: string, label?: string, description?: string })[] }[]} [schema]
 * @param {Record<string, (string | { value: string, label?: string, description?: string })[]>} [facets]
 * @returns {{ mode: "key" | "value", key?: string, items: { value: string, label: string, description?: string, key?: string }[] }}
 */
export function getSuggestions(draft = "", chips = [], schema = [], facets = {}) {
  const schemaList = Array.isArray(schema) ? schema : [];
  const schemaByLower = new Map();
  for (const entry of schemaList) {
    if (entry?.key) {
      schemaByLower.set(String(entry.key).toLowerCase(), entry);
    }
  }

  const { segments, trailingWhitespace } = splitQuoteAwareSegments(draft);
  const trailing =
    trailingWhitespace || segments.length === 0
      ? ""
      : segments[segments.length - 1].raw;

  const tokenMatch = /^([A-Za-z0-9_-]+):(.*)$/s.exec(trailing);
  if (tokenMatch) {
    const schemaEntry = schemaByLower.get(tokenMatch[1].toLowerCase());
    if (schemaEntry) {
      const canonicalKey = String(schemaEntry.key);
      const q = stripPartialQuote(tokenMatch[2]).trim().toLowerCase();
      const usedValues = new Set(
        (Array.isArray(chips) ? chips : [])
          .filter(
            (c) =>
              String(c?.key ?? "").toLowerCase() === canonicalKey.toLowerCase(),
          )
          .map((c) => String(c.value)),
      );

      const seen = new Set();
      const candidates = [];
      const addCandidate = (rawOpt) => {
        const norm = normalizeOption(rawOpt);
        if (!norm || seen.has(norm.value) || usedValues.has(norm.value)) {
          return;
        }
        seen.add(norm.value);
        candidates.push(norm);
      };

      for (const opt of schemaEntry.options ?? []) {
        addCandidate(opt);
      }
      const facetList =
        facets?.[schemaEntry.facetKey ?? canonicalKey] ?? facets?.[canonicalKey];
      for (const f of facetList ?? []) {
        addCandidate(f);
      }

      const filtered = q
        ? candidates.filter((c) => {
            const valLower = c.value.toLowerCase();
            const labelLower = c.label.toLowerCase();
            const cleanLabelLower = labelLower.replace(/^\//, "");
            return (
              valLower.startsWith(q) ||
              labelLower.startsWith(q) ||
              cleanLabelLower.startsWith(q)
            );
          })
        : candidates;

      return {
        mode: "value",
        key: canonicalKey,
        items: filtered.map((c) => ({
          key: canonicalKey,
          value: c.value,
          label: c.label,
          ...(c.description ? { description: c.description } : {}),
        })),
      };
    }
  }

  const q = trailing.toLowerCase();
  const matchingKeys = q
    ? schemaList.filter((s) => {
        const keyLower = String(s.key ?? "").toLowerCase();
        const labelLower = String(s.label ?? s.key ?? "").toLowerCase();
        return (
          keyLower.startsWith(q) ||
          labelLower.startsWith(q) ||
          keyLower.split(/[-_]/).some((part) => part.startsWith(q))
        );
      })
    : schemaList;

  return {
    mode: "key",
    items: matchingKeys.map((s) => ({
      key: s.key,
      value: s.key,
      label: s.label ?? s.key,
      ...(s.description ? { description: s.description } : {}),
    })),
  };
}

/**
 * Append a filter chip if an identical `(key, value)` chip does not already exist.
 *
 * @param {{ id?: string, key: string, value: string }[]} chips
 * @param {string} key
 * @param {string} value
 * @returns {{ id: string, key: string, value: string }[]}
 */
export function addUniqueChip(chips, key, value) {
  const list = Array.isArray(chips) ? chips : [];
  const cleanKey = String(key ?? "").trim();
  const cleanVal = String(value ?? "").trim();
  if (!cleanKey || !cleanVal) return list;

  const exists = list.some(
    (c) =>
      String(c?.key ?? "").toLowerCase() === cleanKey.toLowerCase() &&
      String(c?.value ?? "") === cleanVal,
  );
  if (exists) return list;

  return [
    ...list,
    {
      id: `${cleanKey}:${cleanVal}`,
      key: cleanKey,
      value: cleanVal,
    },
  ];
}

function fallbackFieldMatch(item, key, targetVal) {
  if (!item || typeof item !== "object" || !(key in item)) return false;
  const field = item[key];
  const needle = targetVal.toLowerCase();
  if (Array.isArray(field)) {
    return field.some((v) => String(v ?? "").toLowerCase().includes(needle));
  }
  return String(field ?? "").toLowerCase().includes(needle);
}

function fallbackTextMatch(item, queryLower) {
  if (typeof item === "string") {
    return item.toLowerCase().includes(queryLower);
  }
  if (!item || typeof item !== "object") return false;
  for (const val of Object.values(item)) {
    if (typeof val === "string" || typeof val === "number") {
      if (String(val).toLowerCase().includes(queryLower)) return true;
    } else if (Array.isArray(val)) {
      if (
        val.some(
          (entry) =>
            (typeof entry === "string" || typeof entry === "number") &&
            String(entry).toLowerCase().includes(queryLower),
        )
      ) {
        return true;
      }
    }
  }
  return false;
}

/**
 * Evaluate structured filter chips (OR within same key, AND across different keys)
 * plus free-text substring search against a client-side item.
 *
 * @template T
 * @param {T} item
 * @param {{ key: string, value: string }[]} [chips]
 * @param {string} [text]
 * @param {Record<string, (item: T, arg: string) => unknown>} [matchers]
 * @returns {boolean}
 */
export function matchesClientFilters(item, chips = [], text = "", matchers = {}) {
  const activeChips = Array.isArray(chips) ? chips : [];
  if (activeChips.length > 0) {
    const groups = new Map();
    for (const chip of activeChips) {
      const key = String(chip?.key ?? "").trim().toLowerCase();
      const val = String(chip?.value ?? "");
      if (!key || !val) continue;
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push(val);
    }

    for (const [key, values] of groups.entries()) {
      const matcher = matchers?.[key];
      const matched =
        typeof matcher === "function"
          ? values.some((val) => Boolean(matcher(item, val)))
          : values.some((val) => fallbackFieldMatch(item, key, val));
      if (!matched) return false;
    }
  }

  const query = String(text ?? "").trim().toLowerCase();
  if (query) {
    const textMatcher = matchers?.text;
    if (typeof textMatcher === "function") {
      const res = textMatcher(item, query);
      if (typeof res === "boolean") return res;
      if (Array.isArray(res)) {
        return res.some((v) => String(v ?? "").toLowerCase().includes(query));
      }
      return String(res ?? "").toLowerCase().includes(query);
    }
    return fallbackTextMatch(item, query);
  }

  return true;
}

/**
 * Normalize legacy hash segments (notably `#/integrations*`) into canonical `{ view, sub }` pairs.
 *
 * @param {string} first
 * @param {string | null | undefined} [second]
 * @param {Set<string>} [validViews]
 * @returns {{ view: string, sub: string | null }}
 */
export function normalizeLegacyRoute(
  first,
  second = null,
  validViews = DEFAULT_VALID_VIEWS,
) {
  const rawFirst = String(first ?? "").trim().toLowerCase();
  let sub = null;
  if (second != null && String(second) !== "") {
    try {
      sub = decodeURIComponent(String(second));
    } catch {
      sub = String(second);
    }
  }

  if (rawFirst === "integrations") {
    if (sub && sub.toLowerCase() === "webhooks") {
      return { view: "webhooks", sub: null };
    }
    return { view: "ddns", sub: null };
  }

  const valid = validViews instanceof Set ? validViews : DEFAULT_VALID_VIEWS;
  if (valid.has(rawFirst)) {
    return { view: rawFirst, sub };
  }
  return { view: "overview", sub: null };
}

/**
 * Parse a full URL hash (e.g. `#/history?range=24h`) into `{ view, sub, query, queryString }`.
 * Legacy `#/integrations*` paths are normalized via `normalizeLegacyRoute`, and `?query` is
 * only parsed when the route matched a valid (non-fallback) view.
 *
 * @param {string} rawHash
 * @param {Set<string>} [validViews]
 * @returns {{ view: string, sub: string | null, query: Record<string, string>, queryString: string }}
 */
export function parseRouteHash(rawHash, validViews = DEFAULT_VALID_VIEWS) {
  const stripped = String(rawHash ?? "").replace(/^#\/?/, "");
  const qIdx = stripped.indexOf("?");
  const pathPart = qIdx >= 0 ? stripped.slice(0, qIdx) : stripped;
  const rawQuery = qIdx >= 0 ? stripped.slice(qIdx + 1) : "";
  const [first = "", second] = pathPart.split("/");
  const rawFirst = first.trim().toLowerCase();
  const valid = validViews instanceof Set ? validViews : DEFAULT_VALID_VIEWS;
  const normalized = normalizeLegacyRoute(first, second, valid);
  const matchedRoute = rawFirst === "integrations" || valid.has(rawFirst);

  if (!matchedRoute || !rawQuery) {
    return {
      view: normalized.view,
      sub: normalized.sub,
      query: {},
      queryString: "",
    };
  }

  const sp = new URLSearchParams(rawQuery);
  const query = {};
  for (const [k, v] of sp.entries()) {
    query[k] = v;
  }
  const queryString = Object.keys(query).length > 0 ? rawQuery : "";
  return {
    view: normalized.view,
    sub: normalized.sub,
    query,
    queryString,
  };
}
