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
