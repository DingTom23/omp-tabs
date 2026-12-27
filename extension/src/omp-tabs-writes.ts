// OMP 19.8 stores local changes beside the session, independently of the
// toolResult. Only open that journal and its content-addressed gzip blobs.
// Never open a path supplied by a tool, even for the "before" side.
import { lstat, readFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { gunzipSync } from "node:zlib";

const maxBytes = 32 * 1024 * 1024;
const maxLines = 500000;
const digest = (s) => Bun.hash(s).toString(36);
const key = (path) => (process.platform === "win32" ? path.toLowerCase() : path);

async function readSmall(path) {
  const stat = await lstat(path);
  if (!stat.isFile() || stat.size > maxBytes) throw Error("Invalid journal file");
  return readFile(path);
}

async function blob(dir, id) {
  if (typeof id !== "string" || !/^[a-z0-9]+-[a-z0-9]+$/.test(id)) throw Error("Bad blob id");
  const root = join(dir, "blobs");
  if (!(await lstat(root)).isDirectory()) throw Error("Missing blobs");
  const data = gunzipSync(await readSmall(join(root, id)), { maxOutputLength: maxBytes });
  if (data.byteLength.toString(36) + "-" + digest(data) !== id) throw Error("Bad blob");
  return data.toString("utf8");
}

async function apply(dir, before, stored) {
  const edits = typeof stored === "string" ? JSON.parse(await blob(dir, stored)) : stored;
  if (!Array.isArray(edits)) throw Error("Missing delta");
  const after = [];
  let cursor = 0;
  for (const [start, count, insert] of edits) {
    if (
      !Number.isSafeInteger(start) ||
      !Number.isSafeInteger(count) ||
      start < cursor ||
      count < 0 ||
      start + count > before.length ||
      !Array.isArray(insert) ||
      after.length + start - cursor + insert.length > maxLines
    )
      throw Error("Invalid delta");
    while (cursor < start) after.push(before[cursor++]);
    cursor += count;
    for (const line of insert) {
      if (typeof line !== "string" || line.includes("\n")) throw Error("Invalid line");
      after.push(line);
    }
  }
  if (after.length + before.length - cursor > maxLines) throw Error("Too many lines");
  while (cursor < before.length) after.push(before[cursor++]);
  return { after, edits };
}

// A terminal newline is a sentinel in OMP's split("\n") representation.
// Keep it for the checksum but don't count it as another added line.
function summarize(before, after, edits) {
  const count = (lines) => lines.length - (lines.at(-1) === "" ? 1 : 0);
  const left = count(before),
    right = count(after);
  let added = 0,
    removed = 0,
    shift = 0;
  const hunks = [];
  for (const [start, n, insert] of edits) {
    const next = start + shift;
    // A matched terminal sentinel can become a real blank line when
    // appending, or vice versa when removing lines from the end.
    const from = next > right ? start - 1 : start;
    const to = start > left ? next - 1 : next;
    const old = before.slice(from, Math.min(left, start + n));
    const fresh = after.slice(to, Math.min(right, next + insert.length));
    if (old.length || fresh.length) hunks.push({ start: from, next: to, old, fresh });
    added += fresh.length;
    removed += old.length;
    shift += insert.length - n;
  }
  const newline = (lines) => lines.length > 1 && lines.at(-1) === "";
  return {
    created: !before.length,
    added,
    removed,
    hunks,
    eol: before.length && newline(before) !== newline(after) ? (newline(after) ? 1 : -1) : 0,
  };
}

// OMP gives LF content the CRLF endings and BOM of the file it replaces and
// journals what it wrote (applyTextFileConvention in OMP's write tool).
function writtenForms(content) {
  const forms = [content];
  if (content.includes("\n") && !content.includes("\r")) forms.push(content.replaceAll("\n", "\r\n"));
  for (const form of [...forms]) if (form.length && !form.startsWith("\uFEFF")) forms.push("\uFEFF" + form);
  return forms;
}

export async function readWriteDiffs(dir, cwd, agent, items, claimed = new Set()) {
  const matches = new Map();
  const paths = new Map();
  for (const item of items) {
    const path = item.result?.details?.resolvedPath || item.args?.path;
    const text = item.args?.content;
    if (
      typeof path !== "string" ||
      !path ||
      /^[a-z]+:\/\//i.test(path) ||
      typeof text !== "string" ||
      !Number.isFinite(item.at) ||
      text.length > maxBytes
    )
      continue;
    const id = key(resolve(cwd, path));
    if (!paths.has(id)) paths.set(id, { requests: [], records: [] });
    const forms = writtenForms(text);
    paths.get(id).requests.push({ item, forms, sums: new Set(forms.map(digest)) });
  }
  if (!paths.size || !dir) return matches;
  try {
    if (!(await lstat(dir)).isDirectory()) return matches;
    for (const line of (await readSmall(join(dir, "changes.jsonl"))).toString("utf8").split("\n")) {
      if (!line.trim()) continue;
      let record;
      try {
        record = JSON.parse(line);
      } catch {
        continue;
      }
      if (record?.type !== "change" || typeof record.path !== "string") continue;
      paths.get(key(resolve(cwd, record.path)))?.records.push(record);
    }
  } catch {
    return matches;
  }
  for (const [id, { records, requests }] of paths) {
    // Results have no journal sequence number. Match by target, agent,
    // content hash and close completion time, consuming each change once.
    const wanted = new Map();
    for (const r of records) {
      if (r.tool !== "write" || r.parent || (agent && agent !== r.agent) || !Number.isFinite(r.at)) continue;
      const token = JSON.stringify([id, r.at, r.sum]);
      if (claimed.has(token)) continue;
      let best,
        distance = 1001;
      for (const { item, sums } of requests) {
        const delta = Math.abs(item.at - r.at);
        if (sums.has(r.sum) && delta < distance) {
          best = item;
          distance = delta;
        }
      }
      if (best && (!wanted.has(best) || wanted.get(best).distance > distance))
        wanted.set(best, { r, token, distance });
    }
    if (!wanted.size) continue;
    const forms = new Map(requests.map(({ item, forms }) => [item, forms]));
    const targets = new Map([...wanted].map(([item, { r, token }]) => [r, { item, token }]));
    let tip;
    let first = records.findIndex((r) => targets.has(r));
    while (first > 0 && records[first].base === undefined) first--;
    for (const r of records.slice(first)) {
      if (!targets.size) break;
      const target = targets.get(r);
      targets.delete(r);
      try {
        // Replay changes from all tools and agents, including intervening
        // external edits. Only the requested write's own hunks are displayed.
        let before =
          r.base === null ? [] : r.base !== undefined ? (await blob(dir, r.base)).split("\n") : tip;
        if (!before || before.length > maxLines) throw Error("Missing base");
        if (r.gap !== undefined) before = (await apply(dir, before, r.gap)).after;
        const { after, edits } = await apply(dir, before, r.edit);
        const text = after.join("\n");
        if (text.length > maxBytes || (after.length ? digest(text) : "-") !== r.sum)
          throw Error("Bad snapshot");
        tip = after;
        if (target && forms.get(target.item).includes(text) && !claimed.has(target.token)) {
          matches.set(target.item, summarize(before, after, edits));
          claimed.add(target.token);
        }
      } catch {
        tip = undefined;
      }
    }
  }
  return matches;
}
