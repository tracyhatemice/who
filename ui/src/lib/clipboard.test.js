import assert from "node:assert/strict";
import test from "node:test";
import { copyToClipboard } from "./clipboard.js";

test("copyToClipboard returns false for empty input without touching clipboard", async () => {
  let called = false;
  const ok = await copyToClipboard("", {
    clipboard: {
      writeText: async () => {
        called = true;
      },
    },
  });
  assert.equal(ok, false);
  assert.equal(called, false);
});

test("copyToClipboard uses navigator.clipboard.writeText when available", async () => {
  let written = "";
  const ok = await copyToClipboard("2001:db8::1", {
    clipboard: {
      writeText: async (text) => {
        written = text;
      },
    },
  });
  assert.equal(ok, true);
  assert.equal(written, "2001:db8::1");
});

test("copyToClipboard falls back to textarea execCommand and cleans up DOM node", async () => {
  const appended = [];
  let selected = false;
  let removed = false;
  let execCmd = "";

  const fakeDoc = {
    body: {
      appendChild(el) {
        appended.push(el);
      },
    },
    createElement(tag) {
      assert.equal(tag, "textarea");
      return {
        value: "",
        style: {},
        select() {
          selected = true;
        },
        remove() {
          removed = true;
        },
      };
    },
    execCommand(cmd) {
      execCmd = cmd;
      return true;
    },
  };

  const ok = await copyToClipboard("fallback-value", {
    clipboard: null,
    doc: fakeDoc,
  });
  assert.equal(ok, true);
  assert.equal(appended.length, 1);
  assert.equal(appended[0].value, "fallback-value");
  assert.equal(selected, true);
  assert.equal(execCmd, "copy");
  assert.equal(removed, true);
});

test("copyToClipboard removes textarea even when execCommand fails", async () => {
  let removed = false;
  const fakeDoc = {
    body: { appendChild() {} },
    createElement() {
      return {
        value: "",
        style: {},
        select() {},
        remove() {
          removed = true;
        },
      };
    },
    execCommand() {
      return false;
    },
  };

  await assert.rejects(
    copyToClipboard("nope", { clipboard: null, doc: fakeDoc }),
    /Clipboard copy failed/,
  );
  assert.equal(removed, true);
});
