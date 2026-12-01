import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { compile, parse } from "svelte/compiler";

const LIB_DIR = path.dirname(fileURLToPath(import.meta.url));
const SRC_DIR = path.resolve(LIB_DIR, "..");

const DATA_LOADING_COMPONENTS = [
  "App.svelte",
  "views/Overview.svelte",
  "views/Records.svelte",
  "views/DDNS.svelte",
  "views/Webhooks.svelte",
  "views/Touch.svelte",
  "views/Settings.svelte",
  "views/AccessLog.svelte",
  "views/IPHistory.svelte",
  "views/DeliveryLog.svelte",
  "views/AuditLog.svelte",
  "views/RecordDrawer.svelte",
];

function walkAst(node, visitor, ancestors = []) {
  if (!node || typeof node !== "object") return;
  if (Array.isArray(node)) {
    for (const item of node) walkAst(item, visitor, ancestors);
    return;
  }
  visitor(node, ancestors);
  ancestors.push(node);
  for (const [key, value] of Object.entries(node)) {
    if (key === "start" || key === "end" || key === "loc") continue;
    if (value && typeof value === "object") {
      walkAst(value, visitor, ancestors);
    }
  }
  ancestors.pop();
}

function isCallTo(node, name) {
  return (
    node?.type === "CallExpression" &&
    node.callee?.type === "Identifier" &&
    node.callee.name === name
  );
}

test("data-loading $effect blocks untrack async loader calls to prevent Svelte 5 fetch loops", () => {
  const violations = [];

  for (const relPath of DATA_LOADING_COMPONENTS) {
    const absPath = path.join(SRC_DIR, relPath);
    const src = fs.readFileSync(absPath, "utf8");
    const ast = parse(src, { modern: true, filename: relPath });

    // Confirm compilation succeeds cleanly too.
    compile(src, { generate: "client", filename: relPath });

    const asyncFnNames = new Set();
    walkAst(ast.instance, (node) => {
      if (
        node.type === "FunctionDeclaration" &&
        node.async &&
        node.id?.type === "Identifier"
      ) {
        asyncFnNames.add(node.id.name);
      }
    });

    walkAst(ast.instance, (node, ancestors) => {
      if (
        node.type !== "CallExpression" ||
        node.callee?.type !== "Identifier" ||
        !asyncFnNames.has(node.callee.name)
      ) {
        return;
      }

      const insideEffect = ancestors.some((a) => isCallTo(a, "$effect"));
      if (!insideEffect) return;

      const insideUntrack = ancestors.some((a) => isCallTo(a, "untrack"));
      if (!insideUntrack) {
        violations.push(`${relPath}: $effect calls async ${node.callee.name}() without untrack()`);
      }
    });
  }

  assert.deepEqual(
    violations,
    [],
    `Found untracked async loader calls inside $effect:\n${violations.join("\n")}`,
  );
});

test("Records table IAM Name column omits alias members while RecordDrawer keeps them", () => {
  const recordsSrc = fs.readFileSync(
    path.join(SRC_DIR, "views/Records.svelte"),
    "utf8",
  );
  const recordsAst = parse(recordsSrc, {
    modern: true,
    filename: "Records.svelte",
  });

  const rowHeaderCells = [];
  walkAst(recordsAst.fragment, (node) => {
    if (node.type !== "RegularElement" || node.name !== "th") return;
    const scopeAttr = (node.attributes ?? []).find(
      (a) => a.type === "Attribute" && a.name === "scope",
    );
    const scopeVal = scopeAttr?.value?.[0]?.data ?? "";
    if (scopeVal === "row") {
      rowHeaderCells.push(node);
    }
  });

  assert.equal(rowHeaderCells.length, 1, "expected 1 <th scope=\"row\"> cell in Records.svelte");

  let rendersIam = false;
  let rendersAlias = false;
  walkAst(rowHeaderCells[0], (node) => {
    if (
      node.type === "MemberExpression" &&
      node.property?.type === "Identifier"
    ) {
      if (node.property.name === "iam") rendersIam = true;
      if (node.property.name === "alias" || node.property.name === "isAlias") {
        rendersAlias = true;
      }
    }
  });

  assert.equal(rendersIam, true, "IAM Name column must render r.iam");
  assert.equal(
    rendersAlias,
    false,
    "IAM Name column must not render alias members under the record name",
  );

  // Confirm RecordDrawer still displays alias members in the secondary panel.
  const drawerSrc = fs.readFileSync(
    path.join(SRC_DIR, "views/RecordDrawer.svelte"),
    "utf8",
  );
  const drawerAst = parse(drawerSrc, {
    modern: true,
    filename: "RecordDrawer.svelte",
  });
  let drawerRendersAlias = false;
  walkAst(drawerAst.fragment, (node) => {
    if (
      node.type === "MemberExpression" &&
      node.property?.type === "Identifier" &&
      node.property.name === "alias"
    ) {
      drawerRendersAlias = true;
    }
  });
  assert.equal(
    drawerRendersAlias,
    true,
    "RecordDrawer must still display alias members",
  );
});

test("DDNS table omits zoneId under Domain and displays Provider without secret info", () => {
  const ddnsSrc = fs.readFileSync(
    path.join(SRC_DIR, "views/DDNS.svelte"),
    "utf8",
  );
  const ddnsAst = parse(ddnsSrc, {
    modern: true,
    filename: "DDNS.svelte",
  });

  const colHeaders = [];
  const rowHeaderCells = [];
  const providerCells = [];

  walkAst(ddnsAst.fragment, (node) => {
    if (node.type === "RegularElement" && node.name === "th") {
      const scopeAttr = (node.attributes ?? []).find(
        (a) => a.type === "Attribute" && a.name === "scope",
      );
      const scopeVal = scopeAttr?.value?.[0]?.data ?? "";
      if (scopeVal === "col") {
        const text = (node.fragment?.nodes ?? [])
          .filter((n) => n.type === "Text")
          .map((n) => n.data)
          .join("")
          .trim();
        colHeaders.push(text);
      } else if (scopeVal === "row") {
        rowHeaderCells.push(node);
      }
    }
    if (node.type === "RegularElement" && node.name === "td") {
      const dataCol = (node.attributes ?? []).find(
        (a) => a.type === "Attribute" && a.name === "data-col",
      );
      const colVal = dataCol?.value?.[0]?.data ?? "";
      if (colVal.toLowerCase().includes("provider")) {
        providerCells.push({ colVal, node });
      }
    }
  });

  assert.equal(
    colHeaders[1],
    "Provider",
    `expected second DDNS column header to be "Provider", got ${JSON.stringify(colHeaders[1])}`,
  );
  assert.equal(rowHeaderCells.length, 1, "expected 1 <th scope=\"row\"> cell in DDNS.svelte");

  let domainRendersDomain = false;
  let domainRendersZoneId = false;
  walkAst(rowHeaderCells[0], (node) => {
    if (node.type === "MemberExpression" && node.property?.type === "Identifier") {
      if (node.property.name === "domain") domainRendersDomain = true;
      if (node.property.name === "zoneId") domainRendersZoneId = true;
    }
  });
  assert.equal(domainRendersDomain, true, "Domain cell must render rule.domain");
  assert.equal(domainRendersZoneId, false, "Domain cell must not render rule.zoneId");

  assert.equal(providerCells.length, 1, "expected 1 Provider <td> cell in DDNS.svelte");
  assert.equal(
    providerCells[0].colVal,
    "Provider",
    `expected Provider cell data-col="Provider", got ${JSON.stringify(providerCells[0].colVal)}`,
  );

  let rendersProvider = false;
  let rendersSecret = false;
  walkAst(providerCells[0].node, (node) => {
    if (node.type === "MemberExpression" && node.property?.type === "Identifier") {
      if (node.property.name === "provider") rendersProvider = true;
      if (node.property.name === "secretName" || node.property.name === "secretId") {
        rendersSecret = true;
      }
    }
  });
  assert.equal(rendersProvider, true, "Provider cell must render rule.provider");
  assert.equal(rendersSecret, false, "Provider cell must not render secret info");
});

test("PageHeader root <header> includes shrink-0 so mobile top bar does not collapse when scrolling", () => {
  const headerSrc = fs.readFileSync(
    path.join(SRC_DIR, "components/PageHeader.svelte"),
    "utf8",
  );
  const headerAst = parse(headerSrc, {
    modern: true,
    filename: "PageHeader.svelte",
  });

  const headers = [];
  walkAst(headerAst.fragment, (node) => {
    if (node.type === "RegularElement" && node.name === "header") {
      headers.push(node);
    }
  });

  assert.equal(headers.length, 1, "expected 1 <header> element in PageHeader.svelte");

  const classAttr = (headers[0].attributes ?? []).find(
    (a) => a.type === "Attribute" && a.name === "class",
  );
  assert.ok(classAttr, "expected class attribute on <header>");

  const staticClasses = (Array.isArray(classAttr.value) ? classAttr.value : [])
    .filter((chunk) => chunk.type === "Text")
    .map((chunk) => chunk.data)
    .join(" ")
    .trim()
    .split(/\s+/)
    .filter(Boolean);

  assert.equal(
    staticClasses.includes("shrink-0"),
    true,
    `expected <header> static classes to include "shrink-0", got: ${staticClasses.join(" ")}`,
  );
});

test("ActionMenu avoids native click addEventListener so Svelte 5 delegated item onclick handlers fire", () => {
  const relPath = "components/ActionMenu.svelte";
  const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
  const ast = parse(src, { modern: true, filename: relPath });
  const compiled = compile(src, { generate: "client", filename: relPath });

  assert.deepEqual(
    compiled.warnings,
    [],
    `expected 0 Svelte compiler warnings in ${relPath}, got: ${JSON.stringify(compiled.warnings)}`,
  );

  let hasNativeClickListener = false;
  walkAst(ast.instance, (node) => {
    if (
      node.type === "CallExpression" &&
      node.callee?.type === "MemberExpression" &&
      node.callee.property?.type === "Identifier" &&
      node.callee.property.name === "addEventListener" &&
      node.arguments?.[0]?.type === "Literal" &&
      node.arguments[0].value === "click"
    ) {
      hasNativeClickListener = true;
    }
  });
  assert.equal(
    hasNativeClickListener,
    false,
    "ActionMenu.svelte must not register native addEventListener('click', ...) on the popover container, which stops propagation before Svelte 5 root delegation",
  );

  let popoverHasDelegatedOnclick = false;
  walkAst(ast.fragment, (node) => {
    if (node.type !== "RegularElement" || node.name !== "div") return;
    const attrs = node.attributes ?? [];
    const hasPopover = attrs.some((a) => a.type === "Attribute" && a.name === "popover");
    const hasOnclick = attrs.some((a) => a.type === "Attribute" && a.name === "onclick");
    if (hasPopover && hasOnclick) {
      popoverHasDelegatedOnclick = true;
    }
  });
  assert.equal(
    popoverHasDelegatedOnclick,
    true,
    "ActionMenu.svelte popover container should use Svelte-delegated onclick to isolate row clicks",
  );
});

test("loading Button components animate icons in place instead of prepending a second icon", () => {
  const buttonPath = path.join(SRC_DIR, "components/Button.svelte");
  const buttonSrc = fs.readFileSync(buttonPath, "utf8");
  const buttonCompiled = compile(buttonSrc, {
    generate: "client",
    filename: "components/Button.svelte",
  });
  const buttonAst = parse(buttonSrc, {
    modern: true,
    filename: "components/Button.svelte",
  });
  const propNames = new Set();
  walkAst(buttonAst.instance, (node) => {
    if (
      node.type === "VariableDeclarator" &&
      isCallTo(node.init, "$props") &&
      node.id?.type === "ObjectPattern"
    ) {
      for (const prop of node.id.properties ?? []) {
        if (prop.type === "Property" && prop.key?.type === "Identifier") {
          propNames.add(prop.key.name);
        }
      }
    }
  });
  const errors = [];
  if (buttonCompiled.warnings.length > 0) {
    errors.push(
      `components/Button.svelte: expected 0 Svelte compiler warnings, got ${JSON.stringify(buttonCompiled.warnings)}`,
    );
  }
  if (!propNames.has("leadingIcon")) {
    errors.push("components/Button.svelte: must accept leadingIcon in $props()");
  }
  if (!propNames.has("spinLeading")) {
    errors.push("components/Button.svelte: must accept spinLeading in $props()");
  }

  function hasDirectIconChild(nodes) {
    for (const child of nodes ?? []) {
      if (!child || typeof child !== "object") continue;
      if (child.type === "Component") {
        if (child.name === "Icon") return true;
        continue;
      }
      if (child.type === "IfBlock") {
        if (hasDirectIconChild(child.consequent?.nodes)) return true;
        if (child.alternate) {
          if (child.alternate.type === "IfBlock") {
            if (hasDirectIconChild([child.alternate])) return true;
          } else if (hasDirectIconChild(child.alternate.nodes)) {
            return true;
          }
        }
      }
    }
    return false;
  }

  const svelteFiles = [];
  for (const dir of ["views", "components"]) {
    const absDir = path.join(SRC_DIR, dir);
    for (const entry of fs.readdirSync(absDir, { withFileTypes: true })) {
      if (entry.isFile() && entry.name.endsWith(".svelte")) {
        svelteFiles.push(path.posix.join(dir, entry.name));
      }
    }
  }
  svelteFiles.sort();

  for (const relPath of svelteFiles) {
    const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
    const ast = parse(src, { modern: true, filename: relPath });

    walkAst(ast.fragment, (node) => {
      if (node.type !== "Component" || node.name !== "Button") return;
      const hasLoading = (node.attributes ?? []).some(
        (a) => a.type === "Attribute" && a.name === "loading",
      );
      if (!hasLoading) return;

      if (hasDirectIconChild(node.fragment?.nodes)) {
        const line =
          node.loc?.start?.line ??
          (typeof node.start === "number"
            ? src.slice(0, node.start).split("\n").length
            : "?");
        errors.push(`${relPath}:${line}: <Button loading={...}> renders a direct <Icon> child`);
      }
    });
  }

  assert.deepEqual(
    errors,
    [],
    `Loading Button violations:\n${errors.join("\n")}`,
  );
});
