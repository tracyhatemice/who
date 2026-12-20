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

function getStaticClassTokens(node) {
  const clsAttr = (node.attributes ?? []).find(
    (a) => a.type === "Attribute" && a.name === "class",
  );
  if (!clsAttr) return [];
  const tokens = [];
  for (const part of Array.isArray(clsAttr.value) ? clsAttr.value : []) {
    if (part.type === "Text" && part.data) {
      for (const tok of part.data.trim().split(/\s+/)) {
        if (tok) tokens.push(tok);
      }
    }
  }
  return tokens;
}

function hasElementWithClass(fragment, tagName, classToken) {
  let found = false;
  walkAst(fragment, (node) => {
    if (found || node.type !== "RegularElement") return;
    if (tagName && node.name !== tagName) return;
    if (getStaticClassTokens(node).includes(classToken)) {
      found = true;
    }
  });
  return found;
}

function hasComponent(fragment, name, predicate = null) {
  let found = false;
  walkAst(fragment, (node) => {
    if (found || node.type !== "Component" || node.name !== name) return;
    if (!predicate || predicate(node)) {
      found = true;
    }
  });
  return found;
}

function hasComponentAttr(node, attrName) {
  return (node.attributes ?? []).some(
    (a) => a.type === "Attribute" && a.name === attrName,
  );
}

function hasInstanceBinding(instance, bindingName) {
  let found = false;
  walkAst(instance, (node) => {
    if (found) return;
    if (
      (node.type === "VariableDeclarator" || node.type === "FunctionDeclaration") &&
      node.id?.type === "Identifier" &&
      node.id.name === bindingName
    ) {
      found = true;
    }
  });
  return found;
}

function hasImportBinding(instance, specifierName, sourceSuffix = "") {
  let found = false;
  walkAst(instance, (node) => {
    if (found || node.type !== "ImportDeclaration") return;
    if (sourceSuffix && !String(node.source?.value ?? "").endsWith(sourceSuffix)) {
      return;
    }
    for (const spec of node.specifiers ?? []) {
      if (spec.local?.name === specifierName) {
        found = true;
        return;
      }
    }
  });
  return found;
}

function hasStyleContainerQuery(ast, src) {
  if (!ast.css) return false;
  const cssSlice = src.slice(ast.css.start, ast.css.end);
  return /@container\b/.test(cssSlice);
}

test("app.css defines the centralized 3-tier @container who-table responsive table system", () => {
  const css = fs.readFileSync(path.join(SRC_DIR, "app.css"), "utf8");
  const patterns = [
    [/\.who-table-region\s*\{[^}]*container:\s*who-table\s*\/\s*inline-size\s*;/s, ".who-table-region container declaration"],
    [/\.who-table-region-compact\b/, ".who-table-region-compact selector"],
    [/\.who-table\s*\{[^}]*table-layout:\s*fixed\s*;/s, ".who-table fixed table-layout"],
    [/@container\s+who-table\s*\(\s*width\s*<\s*920px\s*\)/, "Medium @container query (< 920px)"],
    [/@container\s+who-table\s*\(\s*width\s*<\s*640px\s*\)/, "Narrow @container query (< 640px)"],
    [/\.who-slot-primary\b/, ".who-slot-primary"],
    [/\.who-slot-trail\b/, ".who-slot-trail"],
    [/\.who-slot-secondary\b/, ".who-slot-secondary"],
    [/\.who-slot-meta\b/, ".who-slot-meta"],
    [/\.who-col-wide\.who-slot-secondary\b/, ".who-col-wide.who-slot-secondary override"],
    [/\.who-col-wide\.who-slot-trail\b/, ".who-col-wide.who-slot-trail override"],
    [/thead\s+th\.who-col-actions\b/, "Medium Actions header rule"],
  ];
  for (const [re, label] of patterns) {
    assert.match(css, re, `expected app.css to define ${label}`);
  }
});

test("CopyText accepts iconOnly and wrap props and compiles with 0 warnings", () => {
  const relPath = "components/CopyText.svelte";
  const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
  const ast = parse(src, { modern: true, filename: relPath });
  const compiled = compile(src, { generate: "client", filename: relPath });
  assert.deepEqual(
    compiled.warnings,
    [],
    `expected 0 Svelte warnings in ${relPath}, got: ${JSON.stringify(compiled.warnings)}`,
  );

  const props = new Set();
  walkAst(ast.instance, (node) => {
    if (
      node.type === "VariableDeclarator" &&
      isCallTo(node.init, "$props") &&
      node.id?.type === "ObjectPattern"
    ) {
      for (const p of node.id.properties ?? []) {
        if (p.type === "Property" && p.key?.type === "Identifier") {
          props.add(p.key.name);
        }
      }
    }
  });
  assert.equal(props.has("iconOnly"), true, "CopyText.svelte must accept iconOnly prop");
  assert.equal(props.has("wrap"), true, "CopyText.svelte must accept wrap prop");
});

test("Records, AccessLog, IPHistory, and DeliveryLog use centralized .who-table without local @container styles", () => {
  for (const relPath of [
    "views/Records.svelte",
    "views/AccessLog.svelte",
    "views/IPHistory.svelte",
    "views/DeliveryLog.svelte",
  ]) {
    const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
    const ast = parse(src, { modern: true, filename: relPath });
    const compiled = compile(src, { generate: "client", filename: relPath });
    assert.deepEqual(
      compiled.warnings,
      [],
      `expected 0 Svelte warnings in ${relPath}, got: ${JSON.stringify(compiled.warnings)}`,
    );
    assert.equal(hasElementWithClass(ast.fragment, "div", "who-table-region"), true, `${relPath}: missing .who-table-region`);
    assert.equal(hasElementWithClass(ast.fragment, "table", "who-table"), true, `${relPath}: missing <table class="who-table">`);
    assert.equal(hasElementWithClass(ast.fragment, null, "who-resp-table"), false, `${relPath}: must remove legacy .who-resp-table`);
    assert.equal(hasStyleContainerQuery(ast, src), false, `${relPath}: must remove duplicated local @container CSS`);
    assert.equal(hasElementWithClass(ast.fragment, "div", "who-time-cell"), true, `${relPath}: missing .who-time-cell wrapper`);
    for (const slot of [
      "who-slot-primary",
      "who-slot-trail",
      "who-slot-secondary",
      "who-slot-meta",
    ]) {
      assert.equal(hasElementWithClass(ast.fragment, null, slot), true, `${relPath}: missing .${slot}`);
    }
  }
});

test("AuditDrawer compiles cleanly and AuditLog wires clickable .who-table rows to it", () => {
  const drawerPath = path.join(SRC_DIR, "views/AuditDrawer.svelte");
  assert.equal(fs.existsSync(drawerPath), true, "expected views/AuditDrawer.svelte to exist");
  const drawerSrc = fs.readFileSync(drawerPath, "utf8");
  const drawerCompiled = compile(drawerSrc, {
    generate: "client",
    filename: "views/AuditDrawer.svelte",
  });
  assert.deepEqual(
    drawerCompiled.warnings,
    [],
    `expected 0 Svelte warnings in AuditDrawer.svelte`,
  );
  for (const field of [
    "entry.summary",
    "entry.target",
    "entry.actorEmail",
    "entry.actorSub",
    "entry.ip",
    "UTC (ISO 8601)",
    "Local Time",
  ]) {
    assert.equal(drawerSrc.includes(field), true, `AuditDrawer.svelte missing ${field}`);
  }

  const auditSrc = fs.readFileSync(path.join(SRC_DIR, "views/AuditLog.svelte"), "utf8");
  const auditAst = parse(auditSrc, { modern: true, filename: "views/AuditLog.svelte" });
  const auditCompiled = compile(auditSrc, {
    generate: "client",
    filename: "views/AuditLog.svelte",
  });
  assert.deepEqual(auditCompiled.warnings, []);
  assert.equal(hasElementWithClass(auditAst.fragment, "table", "who-table"), true, "AuditLog.svelte missing .who-table");
  assert.equal(hasElementWithClass(auditAst.fragment, null, "who-resp-table"), false, "AuditLog.svelte must remove who-resp-table");
  assert.equal(hasStyleContainerQuery(auditAst, auditSrc), false, "AuditLog.svelte must remove local @container");
  assert.equal(hasComponent(auditAst.fragment, "AuditDrawer"), true, "AuditLog.svelte must render AuditDrawer");
  assert.equal(hasInstanceBinding(auditAst.instance, "handleRowKeydown"), true, "AuditLog.svelte must define handleRowKeydown");
});

test("DDNSDrawer, WebhookDrawer, and TouchDrawer compile with <= 2 header action buttons and views migrate to .who-table", () => {
  const pairs = [
    ["views/DDNSDrawer.svelte", "views/DDNS.svelte", "DDNSDrawer"],
    ["views/WebhookDrawer.svelte", "views/Webhooks.svelte", "WebhookDrawer"],
    ["views/TouchDrawer.svelte", "views/Touch.svelte", "TouchDrawer"],
  ];

  for (const [drawerRel, viewRel, drawerName] of pairs) {
    const drawerPath = path.join(SRC_DIR, drawerRel);
    assert.equal(fs.existsSync(drawerPath), true, `expected ${drawerRel} to exist`);
    const drawerSrc = fs.readFileSync(drawerPath, "utf8");
    const drawerAst = parse(drawerSrc, { modern: true, filename: drawerRel });
    const drawerCompiled = compile(drawerSrc, { generate: "client", filename: drawerRel });
    assert.deepEqual(drawerCompiled.warnings, [], `expected 0 warnings in ${drawerRel}`);

    let headerButtonCount = 0;
    walkAst(drawerAst.fragment, (node) => {
      if (node.type === "SnippetBlock" && node.expression?.name === "actions") {
        walkAst(node.body, (inner) => {
          if (inner.type === "Component" && inner.name === "Button") {
            headerButtonCount++;
          }
        });
      }
    });
    assert.ok(
      headerButtonCount <= 2,
      `${drawerRel} header actions snippet must have <= 2 Buttons for 360-390px fit, got ${headerButtonCount}`,
    );

    const viewSrc = fs.readFileSync(path.join(SRC_DIR, viewRel), "utf8");
    const viewAst = parse(viewSrc, { modern: true, filename: viewRel });
    const viewCompiled = compile(viewSrc, { generate: "client", filename: viewRel });
    assert.deepEqual(viewCompiled.warnings, [], `expected 0 warnings in ${viewRel}`);
    assert.equal(hasElementWithClass(viewAst.fragment, "table", "who-table"), true, `${viewRel} missing .who-table`);
    assert.equal(hasElementWithClass(viewAst.fragment, null, "who-resp-table"), false, `${viewRel} must remove who-resp-table`);
    assert.equal(hasStyleContainerQuery(viewAst, viewSrc), false, `${viewRel} must remove local @container`);
    assert.equal(
      hasComponent(viewAst.fragment, "CopyText", (n) => hasComponentAttr(n, "iconOnly")),
      true,
      `${viewRel} must render <CopyText iconOnly ... />`,
    );
    assert.equal(hasComponent(viewAst.fragment, "ActionMenu"), true, `${viewRel} must render ActionMenu`);
    assert.equal(hasComponent(viewAst.fragment, drawerName), true, `${viewRel} must render ${drawerName}`);
    assert.equal(hasInstanceBinding(viewAst.instance, "selectedId"), true, `${viewRel} must declare reactive selectedId`);
  }
});

test("SecretDrawer compiles with <= 1 header action button and all 9 table views use centralized .who-table", () => {
  const drawerRel = "views/SecretDrawer.svelte";
  const drawerPath = path.join(SRC_DIR, drawerRel);
  assert.equal(fs.existsSync(drawerPath), true, `expected ${drawerRel} to exist`);
  const drawerSrc = fs.readFileSync(drawerPath, "utf8");
  const drawerAst = parse(drawerSrc, { modern: true, filename: drawerRel });
  const drawerCompiled = compile(drawerSrc, { generate: "client", filename: drawerRel });
  assert.deepEqual(drawerCompiled.warnings, [], `expected 0 warnings in ${drawerRel}`);

  let headerButtonCount = 0;
  walkAst(drawerAst.fragment, (node) => {
    if (node.type === "SnippetBlock" && node.expression?.name === "actions") {
      walkAst(node.body, (inner) => {
        if (inner.type === "Component" && inner.name === "Button") {
          headerButtonCount++;
        }
      });
    }
  });
  assert.ok(
    headerButtonCount <= 1,
    `${drawerRel} header actions snippet must have <= 1 Button, got ${headerButtonCount}`,
  );

  const settingsSrc = fs.readFileSync(path.join(SRC_DIR, "views/Settings.svelte"), "utf8");
  const settingsAst = parse(settingsSrc, { modern: true, filename: "views/Settings.svelte" });
  const settingsCompiled = compile(settingsSrc, {
    generate: "client",
    filename: "views/Settings.svelte",
  });
  assert.deepEqual(settingsCompiled.warnings, [], "expected 0 warnings in views/Settings.svelte");
  assert.equal(
    hasElementWithClass(settingsAst.fragment, "div", "who-table-region-compact"),
    true,
    "Settings.svelte must use .who-table-region-compact for Provider Secrets",
  );
  assert.equal(
    hasComponent(settingsAst.fragment, "SecretDrawer"),
    true,
    "Settings.svelte must render SecretDrawer",
  );
  assert.equal(
    hasComponent(settingsAst.fragment, "ActionMenu"),
    true,
    "Settings.svelte must render ActionMenu",
  );

  const allTableViews = [
    "views/Records.svelte",
    "views/DDNS.svelte",
    "views/Webhooks.svelte",
    "views/Touch.svelte",
    "views/AccessLog.svelte",
    "views/IPHistory.svelte",
    "views/DeliveryLog.svelte",
    "views/AuditLog.svelte",
    "views/Settings.svelte",
  ];
  for (const relPath of allTableViews) {
    const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
    const ast = parse(src, { modern: true, filename: relPath });
    assert.equal(hasElementWithClass(ast.fragment, "div", "who-table-region"), true, `${relPath}: missing .who-table-region`);
    assert.equal(hasElementWithClass(ast.fragment, "table", "who-table"), true, `${relPath}: missing .who-table`);
  }

  for (const entry of fs.readdirSync(path.join(SRC_DIR, "views"), { withFileTypes: true })) {
    if (!entry.isFile() || !entry.name.endsWith(".svelte")) continue;
    const rel = path.posix.join("views", entry.name);
    const src = fs.readFileSync(path.join(SRC_DIR, rel), "utf8");
    const ast = parse(src, { modern: true, filename: rel });
    assert.equal(
      hasElementWithClass(ast.fragment, null, "who-resp-table") || /\bwho-resp-table\b/.test(src),
      false,
      `${rel}: legacy who-resp-table must be completely removed`,
    );
  }
});

test("review hardening: td.who-col-time presence, Medium time headroom, Narrow copy-nudge reset, and stale drawer ID pruning", () => {
  const css = fs.readFileSync(path.join(SRC_DIR, "app.css"), "utf8");
  assert.match(
    css,
    /\.who-col-time\s*\{\s*width:\s*(9[6-9]|1\d\d)px;/,
    "Medium .who-col-time must be >= 96px so relative dates and short dates never clip",
  );
  assert.match(
    css,
    /\.who-copy-inline-nudge\s*\{\s*margin-inline-start:\s*0\s*;/,
    "app.css must reset .who-copy-inline-nudge margin-inline-start on Narrow < 640px",
  );

  const recordsSrc = fs.readFileSync(path.join(SRC_DIR, "views/Records.svelte"), "utf8");
  const recordsAst = parse(recordsSrc, { modern: true, filename: "views/Records.svelte" });
  assert.equal(
    hasComponent(
      recordsAst.fragment,
      "CopyText",
      (n) => getStaticClassTokens(n).includes("who-copy-inline-nudge"),
    ),
    true,
    "Records.svelte inline CopyText must carry who-copy-inline-nudge class",
  );

  for (const relPath of [
    "views/Records.svelte",
    "views/AccessLog.svelte",
    "views/IPHistory.svelte",
    "views/DeliveryLog.svelte",
    "views/AuditLog.svelte",
  ]) {
    const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
    const ast = parse(src, { modern: true, filename: relPath });
    assert.equal(
      hasElementWithClass(ast.fragment, "th", "who-col-time"),
      true,
      `${relPath}: expected <th class="... who-col-time ...">`,
    );
    assert.equal(
      hasElementWithClass(ast.fragment, "td", "who-col-time"),
      true,
      `${relPath}: expected <td class="... who-col-time ...">`,
    );
  }

  for (const [relPath, idVar] of [
    ["views/DDNS.svelte", "selectedId"],
    ["views/Webhooks.svelte", "selectedId"],
    ["views/Touch.svelte", "selectedId"],
    ["views/Settings.svelte", "selectedSecretId"],
  ]) {
    const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
    assert.match(
      src,
      new RegExp(`if\\s*\\(${idVar}\\s*!==\\s*null\\s*&&\\s*!\\w+\\.some\\(`),
      `${relPath}: must prune stale ${idVar} after reload if backing row disappeared externally`,
    );
  }
});

test("deferred minors: shared clipboard helper, drawer wrapping/flex-wrap, IPHistory flex, and Settings compact padding", () => {
  for (const relPath of [
    "components/CopyText.svelte",
    "views/DeliveryDrawer.svelte",
    "views/DDNSDrawer.svelte",
    "views/WebhookDrawer.svelte",
    "views/TouchDrawer.svelte",
    "views/Touch.svelte",
  ]) {
    const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
    const ast = parse(src, { modern: true, filename: relPath });
    assert.equal(
      hasImportBinding(ast.instance, "copyToClipboard", "clipboard.js"),
      true,
      `${relPath} must import copyToClipboard from clipboard.js`,
    );
    assert.equal(
      src.includes('execCommand("copy")'),
      false,
      `${relPath} must not duplicate document.execCommand("copy")`,
    );
  }

  const ddnsDrawerSrc = fs.readFileSync(path.join(SRC_DIR, "views/DDNSDrawer.svelte"), "utf8");
  const ddnsDrawerAst = parse(ddnsDrawerSrc, { modern: true, filename: "views/DDNSDrawer.svelte" });
  assert.equal(
    hasElementWithClass(ddnsDrawerAst.fragment, "dd", "break-all"),
    true,
    "DDNSDrawer.svelte secretName <dd> must include break-all",
  );

  const hookDrawerSrc = fs.readFileSync(path.join(SRC_DIR, "views/WebhookDrawer.svelte"), "utf8");
  const hookDrawerAst = parse(hookDrawerSrc, { modern: true, filename: "views/WebhookDrawer.svelte" });
  let headerLiWraps = false;
  walkAst(hookDrawerAst.fragment, (node) => {
    if (node.type === "RegularElement" && node.name === "li") {
      const toks = getStaticClassTokens(node);
      if (toks.includes("flex-wrap")) {
        let hasTruncateChild = false;
        let hasBreakAllChild = false;
        walkAst(node.fragment, (inner) => {
          if (inner.type === "RegularElement" && inner.name === "span") {
            const innerToks = getStaticClassTokens(inner);
            if (innerToks.includes("truncate")) hasTruncateChild = true;
            if (innerToks.includes("break-all")) hasBreakAllChild = true;
          }
        });
        if (hasBreakAllChild && !hasTruncateChild) headerLiWraps = true;
      }
    }
  });
  assert.equal(
    headerLiWraps,
    true,
    "WebhookDrawer.svelte custom header items must wrap with break-all instead of truncate",
  );

  for (const relPath of [
    "views/DDNSDrawer.svelte",
    "views/WebhookDrawer.svelte",
    "views/TouchDrawer.svelte",
  ]) {
    const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
    const ast = parse(src, { modern: true, filename: relPath });
    let dangerSectionWraps = false;
    walkAst(ast.fragment, (node) => {
      if (node.type === "RegularElement" && node.name === "section") {
        const toks = getStaticClassTokens(node);
        if (toks.includes("flex-wrap") && hasComponent(node.fragment, "Button", (b) => {
          const v = (b.attributes ?? []).find((a) => a.type === "Attribute" && a.name === "variant");
          return v && src.slice(v.start, v.end).includes("danger-ghost");
        })) {
          dangerSectionWraps = true;
        }
      }
    });
    assert.equal(dangerSectionWraps, true, `${relPath} Danger Zone section must use flex-wrap`);
  }

  const historySrc = fs.readFileSync(path.join(SRC_DIR, "views/IPHistory.svelte"), "utf8");
  const historyAst = parse(historySrc, { modern: true, filename: "views/IPHistory.svelte" });
  assert.equal(
    hasElementWithClass(historyAst.fragment, "span", "max-w-[50%]"),
    false,
    "IPHistory.svelte must not cap newIp transition pill at max-w-[50%]",
  );

  const settingsSrc = fs.readFileSync(path.join(SRC_DIR, "views/Settings.svelte"), "utf8");
  const settingsAst = parse(settingsSrc, { modern: true, filename: "views/Settings.svelte" });
  let nameThTight = false;
  walkAst(settingsAst.fragment, (node) => {
    if (node.type === "RegularElement" && node.name === "th") {
      const dataCol = (node.attributes ?? []).find((a) => a.type === "Attribute" && a.name === "data-col");
      if (dataCol && settingsSrc.slice(dataCol.start, dataCol.end).includes('"Name"')) {
        const toks = getStaticClassTokens(node);
        if (toks.includes("px-4") && !toks.includes("px-5")) {
          nameThTight = true;
        }
      }
    }
  });
  assert.equal(nameThTight, true, "Settings.svelte Provider Secrets Name <th> must use px-4");
});

test("Overview uses min-w-0 cards, compact single-line rows without clientIp overflow or line-clamp-2, and wires DeliveryDrawer", () => {
  const relPath = "views/Overview.svelte";
  const src = fs.readFileSync(path.join(SRC_DIR, relPath), "utf8");
  const ast = parse(src, { modern: true, filename: relPath });
  const compiled = compile(src, { generate: "client", filename: relPath });
  assert.deepEqual(
    compiled.warnings,
    [],
    `expected 0 Svelte warnings in ${relPath}, got: ${JSON.stringify(compiled.warnings)}`,
  );

  // All KPI card buttons inside Key metrics section must carry min-w-0
  let kpiBtnCount = 0;
  walkAst(ast.fragment, (node) => {
    if (node.type !== "RegularElement" || node.name !== "section") return;
    const aria = (node.attributes ?? []).find(
      (a) => a.type === "Attribute" && a.name === "aria-label",
    );
    if (!aria || !src.slice(aria.start, aria.end).includes("Key metrics")) return;
    walkAst(node.fragment, (inner) => {
      if (inner.type === "RegularElement" && inner.name === "button") {
        kpiBtnCount++;
        assert.equal(
          getStaticClassTokens(inner).includes("min-w-0"),
          true,
          "Overview KPI card <button> must include min-w-0",
        );
      }
    });
  });
  assert.equal(kpiBtnCount, 4, "expected 4 KPI card buttons on Overview");

  // Lower grid uses xl:grid-cols-2 (avoids 355px half-width squeeze at 1024px)
  assert.equal(
    hasElementWithClass(ast.fragment, "div", "xl:grid-cols-2"),
    true,
    "Overview lower grid must use xl:grid-cols-2",
  );

  // No multi-line line-clamp-2 error box or shrink-0 clientIp right column
  assert.equal(
    hasElementWithClass(ast.fragment, null, "line-clamp-2"),
    false,
    "Overview must use compact single-line truncated error text instead of line-clamp-2",
  );
  assert.equal(
    src.includes("change.clientIp"),
    false,
    "Overview Recent IP Transitions row must not render shrink-0 clientIp column (shown in RecordDrawer)",
  );

  // Renders always-mounted DeliveryDrawer with reactive selectedDeliveryId pruning
  assert.equal(
    hasComponent(ast.fragment, "DeliveryDrawer"),
    true,
    "Overview must render DeliveryDrawer for Recent Delivery Failures",
  );
  assert.equal(
    hasInstanceBinding(ast.instance, "selectedDeliveryId"),
    true,
    "Overview must declare reactive selectedDeliveryId",
  );
  assert.match(
    src,
    /if\s*\(\s*selectedDeliveryId\s*!==\s*null\s*&&\s*!/,
    "Overview must prune stale selectedDeliveryId after reload",
  );
});
