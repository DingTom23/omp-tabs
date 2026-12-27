import { expect, test } from "bun:test";
import { mkdtempSync, mkdirSync, rmSync, symlinkSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { projectKey } from "../src/omp-tabs-host.ts";

test("history accepts a project alias without merging case-sensitive paths", () => {
  const root = mkdtempSync(join(tmpdir(), "omp-tabs-key-"));
  try {
    const dir = join(root, "project");
    const alias = join(root, "alias");
    mkdirSync(dir);
    symlinkSync(dir, alias, process.platform === "win32" ? "junction" : "dir");
    expect(projectKey(dir)).toBe(projectKey(alias));
    if (process.platform !== "win32") {
      expect(projectKey(join(root, "A"))).not.toBe(projectKey(join(root, "a")));
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
