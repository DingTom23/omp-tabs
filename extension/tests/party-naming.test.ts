import { expect, test } from "bun:test";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { buildProjectSnapshot, collectTabs } from "../src/omp-tabs-buddy-observe.ts";
import { buildTargets, resolveRelayTarget, sendSessionMessage } from "../src/omp-tabs-buddy-relay.ts";
import { installFolds, ircPaintedCard } from "../src/omp-tabs-folds.ts";
import { extractIrcFromMessageSession, formatIrcReaderLines, installIrc } from "../src/omp-tabs-irc.ts";
import {
  ROSTER_FILE,
  cleanShortTitle,
  createPartyFormatter,
  folderOf,
  parseScopedTarget,
  readWindowRoster,
  withTabMentions,
} from "../src/omp-tabs-mesh.ts";

function makeTempDir(prefix: string) {
  return mkdtempSync(join(tmpdir(), prefix));
}

function collectDetail(card) {
  const lines = [];
  card.detail((text) => lines.push(String(text)));
  return lines.join("\n");
}

function labelText(res) {
  return (res?.compact?.label ?? []).map((part) => part.t ?? part.text ?? part).join("");
}

function bodyText(res) {
  return (res?.compact?.rows ?? [])
    .map((row) => (Array.isArray(row) ? row.map((part) => part.t ?? part.text ?? part).join("") : String(row)))
    .join("\n");
}

test("cleanShortTitle, folderOf and parseScopedTarget handle CJK, emoji, Windows/POSIX paths and scopes", () => {
  expect(cleanShortTitle("🎮 R03: 反查 QuestInfo 父级任务消息", 10)).toBe("R03: 反查…");
  expect(cleanShortTitle("Reverse Engineering Research Directions", 10)).toBe("Reverse E…");
  expect(cleanShortTitle("登录鉴权", 10)).toBe("登录鉴权");
  expect(cleanShortTitle("\x1b[31m  🔥  Auth Flow \x1b[0m", 12)).toBe("Auth Flow");

  expect(folderOf("D:\\codes\\projects\\re-research\\zzz\\")).toBe("zzz");
  expect(folderOf("/home/dev/workspaces/omp-tabs/")).toBe("omp-tabs");
  expect(folderOf("D:\\a\\very-long-project-folder-name", 12)).toBe("very-long-p…");
  expect(folderOf("")).toBe("");

  expect(parseScopedTarget("#3")).toEqual({ kind: "tabNumber", number: 3 });
  expect(parseScopedTarget(" #12 ")).toEqual({ kind: "tabNumber", number: 12 });
  expect(parseScopedTarget("#0")).toBeUndefined();
  expect(parseScopedTarget("zzz:32912")).toEqual({ kind: "scopedPid", folder: "zzz", pid: 32912 });
  expect(parseScopedTarget("omp-tabs:42")).toEqual({ kind: "scopedPid", folder: "omp-tabs", pid: 42 });
  expect(parseScopedTarget("zzz:0")).toBeUndefined();
  expect(parseScopedTarget("agent://32912")).toBeUndefined();
  expect(parseScopedTarget("zzz:#2")).toBeUndefined();
});

test("createPartyFormatter formats Buddy, #N tabs, subsessions, folder:pid external peers and fallbacks", () => {
  const dir = makeTempDir("omp-tabs-roster-");
  try {
    const roster = {
      v: 1,
      folder: "omp-tabs",
      tabs: [
        { number: 0, id: "b1", pid: 18420, name: "Buddy", buddy: true },
        { number: 3, id: "t3", pid: 30003, name: "登录鉴权", title: "Auth Flow Implementation" },
        { number: 4, id: "t4", pid: 30004, name: "", title: "🎮 R03: 反查 QuestInfo 父级任务消息" },
      ],
    };
    writeFileSync(join(dir, ROSTER_FILE), JSON.stringify(roster));
    expect(readWindowRoster(dir)?.folder).toBe("omp-tabs");

    const format = createPartyFormatter({
      controlDir: dir,
      selfPid: 99999,
      en: false,
      resolveSub: (id) =>
        id === "s1" || id === "41203" || id === "ExtProtoResearch"
          ? { id: "s1", name: "ExtProtoResearch", pid: 41203 }
          : undefined,
      getPeers: () => [
        {
          pid: 32912,
          sessionId: "ext-1",
          project: "D:\\codes\\projects\\re-research\\zzz",
          title: "Reverse Engineering Research Directions",
        },
      ],
    });

    expect(format("18420")).toEqual({ compact: "◇ Buddy", detail: "◇ Buddy (pid 18420)", unknown: false });
    expect(format({ id: "30003" })).toEqual({ compact: "#3 登录鉴权", detail: "#3 登录鉴权 (pid 30003)", unknown: false });
    // Matches roster tab by title fallback when card omits pid.
    expect(format({ label: "🎮 R03: 反查 QuestInfo 父级任务消息" })).toEqual({
      compact: "#4 R03: 反查…",
      detail: "#4 🎮 R03: 反查 QuestInfo 父级任务消息 (pid 30004)",
      unknown: false,
    });
    expect(format("41203")).toEqual({ compact: "s1 ExtProtoR…", detail: "s1 ExtProtoResearch (pid 41203)", unknown: false });
    expect(format("32912")).toEqual({
      compact: "zzz:32912",
      detail: "zzz:32912 · Reverse Engineering Research Directions",
      unknown: false,
    });
    expect(format("55555")).toEqual({ compact: "55555", detail: "pid 55555", unknown: true });
    expect(format("Historical Very Long Conversation Title Here")).toEqual({
      compact: "Historical Very…",
      detail: "Historical Very Long Conversation Title Here",
      unknown: false,
    });
    expect(format("alice")).toEqual({ compact: "alice", detail: "alice", unknown: false });
    expect(format({ kind: "workpool", pool: "review" })).toEqual({
      compact: "pool:review",
      detail: "pool:review",
      unknown: false,
    });
    expect(format("99999")).toEqual({ compact: "主会话", detail: "主会话", unknown: false });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("IRC painted cards, message_session cards and /irc reader share compact/detail names and delivery modes", async () => {
  const formatParty = createPartyFormatter({
    selfPid: 99999,
    en: true,
    getRoster: () => ({
      folder: "omp-tabs",
      tabs: [{ number: 3, id: "t3", pid: 30003, name: "登录鉴权", title: "Auth Flow" }],
    }),
    getPeers: () => [
      { pid: 32912, project: "/work/zzz", title: "Reverse Engineering Research Directions" },
    ],
  });

  const painted = ircPaintedCard(
    {
      kind: "incoming",
      fromPid: "32912",
      from: "Reverse Engineering Research Directions",
      to: "main",
      body: "port 12404 ready\ndetails here",
      deliveryMode: "aside",
      timestamp: Date.parse("2026-12-29T09:00:00Z"),
    },
    true,
    formatParty,
  );
  expect(painted.card.summary).toBe("zzz:32912 → main · aside · port 12404 ready");
  const detail = collectDetail(painted.card);
  expect(detail).toContain("◇ zzz:32912 · Reverse Engineering Research Directions → main");
  expect(detail).toContain("incoming · aside");

  // message_session folded card in installFolds
  const events = new Map();
  let draw;
  const pi = {
    on: (name, fn) => events.set(name, [...(events.get(name) ?? []), fn]),
    registerTranscriptPresenter: (fn) => { draw = fn; },
    getAllTools: () => [],
  };
  const toggle = installFolds(pi, "en", async () => {}, async () => undefined, async () => () => {}, { formatParty });
  const ctx = { mode: "tui", agent: { kind: "main" }, sessionManager: { getBranch: () => [] }, ui: { refreshTranscript() {} } };
  for (const fn of events.get("session_start") ?? []) fn({}, ctx);

  const msBlock = {
    type: "toolCall",
    id: "ms1",
    toolName: "message_session",
    args: { target: "#3", message: "check migration\nline two", mode: "aside" },
    result: {
      content: [{ type: "text", text: "Delivered." }],
      details: {
        ok: true,
        mode: "aside",
        woke: true,
        target: { pid: 30003, sessionId: "t3", name: "Auth Flow Implementation" },
      },
    },
    timestamp: Date.parse("2026-12-29T09:01:00Z"),
  };
  const collapsed = draw(msBlock);
  const head = labelText(collapsed);
  expect(head).toContain("#N1");
  expect(head).toContain("IRC");
  expect(head).toContain("main → #3 登录鉴权 · aside · woke · check migration");
  expect(head).not.toContain("line two");

  toggle("N1");
  const open = bodyText(draw(msBlock));
  expect(open).toContain("◇ main → #3 登录鉴权 (pid 30003)");
  expect(open).toContain("outgoing · aside · woke");
  expect(open).toContain("line two");
  expect(open).toContain("Delivered.");

  // /irc extraction + reader header uses full detail identity and delivery mode.
  const ircEvents = new Map();
  let unknownCalls = 0;
  const irc = installIrc(
    { on: (name, fn) => ircEvents.set(name, fn) },
    { lang: "en", formatParty, onUnknownParty: () => unknownCalls++, wrap: async () => () => {} },
  );
  ircEvents.get("session_start")?.({}, ctx);
  ircEvents.get("tool_execution_start")?.({ toolCallId: "ms1", toolName: "message_session", args: msBlock.args }, ctx);
  ircEvents.get("tool_execution_end")?.({ toolCallId: "ms1", result: msBlock.result }, ctx);
  const entries = irc.getEntries();
  expect(entries).toHaveLength(1);
  expect(entries[0]).toMatchObject({
    kind: "outgoing",
    from: "main",
    to: "#3 登录鉴权",
    toDetail: "#3 登录鉴权 (pid 30003)",
    deliveryMode: "aside",
    woke: true,
  });
  const readerLines = formatIrcReaderLines(entries, true).map((row) => row[0]).join("\n");
  expect(readerLines).toContain("◇ main → #3 登录鉴权 (pid 30003)");
  expect(readerLines).toContain("aside");
  expect(readerLines).toContain("woke");

  // Unknown numeric pid triggers onUnknownParty once when extracted.
  ircEvents.get("message_end")?.({
    message: {
      role: "custom",
      customType: "irc:incoming",
      display: true,
      details: { id: "u1", from: "77777", message: "who am I" },
      timestamp: Date.now(),
    },
  }, ctx);
  expect(unknownCalls).toBe(1);

  // Direct helper check for extractIrcFromMessageSession.
  const direct = extractIrcFromMessageSession(msBlock.args, msBlock.result, false, true, 1234, undefined, formatParty);
  expect(direct?.to).toBe("#3 登录鉴权");
});

test("#N keeps Tab first across Git refreshes and binds the picked session even if tabs renumber", async () => {
  const dir = makeTempDir("omp-tabs-mentions-");
  const a = "11111111-1111-4111-8111-111111111111";
  const b = "22222222-2222-4222-8222-222222222222";
  const file = join(dir, ROSTER_FILE);
  const items = [{ value: "pr://1" }, { value: "issue://1" }];
  const menu = {
    prefix: "#1", query: { trigger: "#" }, items,
    mention: { pickerItems: [{ id: "pr" }, { id: "issue" }], order: ["pr", "issue"] },
  };
  class NativeProvider {
    #menu = menu;
    trySyncMentionCompletion() { return this.#menu; }
    async getMentionSuggestions(_lines, _line, _col, signal, partial, lock) {
      expect(signal.aborted).toBe(false);
      expect(lock).toBe("vcs");
      partial(this.#menu);
      return this.#menu;
    }
    applyMentionCompletion(index) { return this.#menu.items[index].value; }
  }
  try {
    const provider = withTabMentions(new NativeProvider(), dir);
    expect(provider.trySyncMentionCompletion()).toBe(menu);
    writeFileSync(file, JSON.stringify({ tabs: [{ number: 1, id: a, name: "界面重构", title: "Old" }] }));
    const first = provider.trySyncMentionCompletion();
    const partials = [];
    const final = await provider.getMentionSuggestions(["#1"], 0, 2, new AbortController().signal, (s) => partials.push(s), "vcs");
    expect(partials).toHaveLength(1);
    for (const frame of [first, ...partials, final]) {
      expect(frame.items.map((v) => v.value)).toEqual([`session://${a}`, "pr://1", "issue://1"]);
      expect(frame.items[0]).toMatchObject({ label: "Tab #1", description: "界面重构", insertText: `session://${a}` });
      expect(frame.mention.order).toEqual([frame.items[0].pickerItem.id, "pr", "issue"]);
      expect(frame.mention.pickerItems.map((r) => r.id)).toEqual(frame.mention.order);
    }
    expect(provider.applyMentionCompletion(1)).toBe("issue://1");
    expect(menu.items).toHaveLength(2);

    const tabs = [{ number: 1, id: b, title: "界面重构" }, { number: 2, id: a, title: "界面重构" }];
    writeFileSync(file, JSON.stringify({ tabs }));
    expect(provider.trySyncMentionCompletion().items[0].insertText).toBe(`session://${b}`);
    const sent = [];
    const result = await sendSessionMessage({
      target: first.items[0].insertText, message: "hello", roster: { tabs }, selfPid: 1,
      peers: tabs.map((t) => ({ pid: 1000 + t.number, sessionId: t.id, title: t.title })),
      send: async (path, text) => { sent.push([path, text]); return "Delivered."; },
    });
    expect(result.ok).toBe(true);
    expect(sent).toEqual([["agent://1002?progress", "hello"]]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("tab suggestions leave qualified Git queries, missing tabs, Buddy and other menus untouched", () => {
  const dir = makeTempDir("omp-tabs-mentions-");
  try {
    const id = "11111111-1111-4111-8111-111111111111";
    writeFileSync(join(dir, ROSTER_FILE), JSON.stringify({ tabs: [
      { number: 1, id, title: "Project" }, { number: 2, id, buddy: true }, { number: 3, id: "" },
      { number: 12, id, title: "\u001b[31m休眠\n会话", dormant: true },
    ] }));
    const provider = withTabMentions({ trySyncMentionCompletion: (s) => s }, dir);
    for (const prefix of ["pr #1", "pull #1", "issue #1", "#2", "#3", "#9", "#", "##1", "@#1"]) {
      const menu = { prefix, query: { trigger: "#" }, items: [] };
      expect(provider.trySyncMentionCompletion(menu)).toBe(menu);
    }
    const empty = { prefix: "#12", query: { trigger: "#" }, items: [], mention: { pickerItems: [], order: [] } };
    const frame = provider.trySyncMentionCompletion(empty);
    expect(frame.items[0]).toMatchObject({ label: "Tab #12", description: "休眠 会话" });
    expect(provider.trySyncMentionCompletion(frame).items).toHaveLength(1);
    expect(provider.trySyncMentionCompletion(null)).toBeNull();
    expect(provider.getMentionSuggestions).toBeUndefined();
    const older = { getSuggestions: () => null };
    expect(withTabMentions(older, dir)).toBe(older);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("message_session resolves #N live/dormant/self/invalid and folder:pid with project guard", async () => {
  const tab3Id = "33333333-3333-4333-8333-333333333333";
  const tab4Id = "44444444-4444-4444-8444-444444444444";
  const roster = {
    folder: "omp-tabs",
    tabs: [
      { number: 0, id: "00000000-0000-4000-8000-000000000000", pid: 1000, name: "Buddy", buddy: true },
      { number: 1, id: "11111111-1111-4111-8111-111111111111", pid: 1001, name: "Current" },
      { number: 3, id: tab3Id, pid: 1003, name: "登录鉴权", title: "Auth Flow" },
      { number: 4, id: tab4Id, pid: 0, name: "休眠文档", title: "Docs", dormant: true },
    ],
  };
  const peers = [
    { pid: 1003, sessionId: tab3Id, project: "D:\\work\\omp-tabs", title: "Auth Flow" },
    { pid: 32912, sessionId: "99999999-9999-4999-8999-999999999999", project: "D:\\work\\zzz", title: "Reverse Engineering" },
  ];
  const targets = buildTargets(peers, "", [], roster);

  expect(resolveRelayTarget("#3", targets, { selfPid: 1001, roster })).toMatchObject({
    ok: true,
    target: { pid: 1003, tabNumber: 3, name: "登录鉴权" },
  });
  expect(resolveRelayTarget("#1", targets, { selfPid: 1001, roster })).toMatchObject({
    ok: false,
    reason: "self",
  });
  expect(resolveRelayTarget("#9", targets, { selfPid: 1001, roster })).toMatchObject({
    ok: false,
    reason: "not_found",
  });
  expect(resolveRelayTarget("zzz:32912", targets, { selfPid: 1001, roster, scope: "all" })).toMatchObject({
    ok: true,
    target: { pid: 32912, folder: "zzz" },
  });
  const mismatch = resolveRelayTarget("other:32912", targets, { selfPid: 1001, roster, scope: "all" });
  expect(mismatch.ok).toBe(false);
  expect(mismatch.message).toContain('belongs to project "zzz"');

  const missingHint = resolveRelayTarget("zzz:55555", targets, { selfPid: 1001, roster, scope: "project" });
  expect(missingHint.ok).toBe(false);
  expect(missingHint.message).toContain('scope="all"');

  // Dormant #4 auto-wakes directly from roster.json UUID without a catalog scan.
  const woken = [];
  const sent = [];
  let polled = false;
  const wakeRes = await sendSessionMessage({
    target: "#4",
    message: "please resume docs",
    mode: "aside",
    selfPid: 1001,
    roster,
    peers,
    wakeSession: async (sid) => { woken.push(sid); return true; },
    pollPeers: async () => {
      polled = true;
      return [...peers, { pid: 1004, sessionId: tab4Id, project: "D:\\work\\omp-tabs", title: "Docs" }];
    },
    wakePollMs: 10,
    wakeTimeoutMs: 500,
    send: async (path, content) => { sent.push({ path, content }); return "Delivered."; },
  });
  expect(wakeRes.ok).toBe(true);
  expect(wakeRes.woke).toBe(true);
  expect(woken).toEqual([tab4Id]);
  expect(polled).toBe(true);
  expect(sent).toEqual([{ path: "agent://1004?progress", content: "please resume docs" }]);
});

test("project_overview snapshot includes #N and customName from roster.json", () => {
  const dir = makeTempDir("omp-tabs-obs-roster-");
  try {
    const id = "33333333-3333-4333-8333-333333333333";
    writeFileSync(join(dir, "3.id"), id);
    writeFileSync(join(dir, "3.state"), JSON.stringify({ v: 1, seq: 1, state: "working", mode: "working" }));
    writeFileSync(
      join(dir, ROSTER_FILE),
      JSON.stringify({
        v: 1,
        folder: "omp-tabs",
        tabs: [{ number: 3, id, pid: 30003, name: "登录鉴权", title: "Auth Flow" }],
      }),
    );
    const tabs = collectTabs(dir);
    expect(tabs).toHaveLength(1);
    expect(tabs[0].number).toBe(3);
    expect(tabs[0].customName).toBe("登录鉴权");

    const snap = buildProjectSnapshot({
      at: Date.parse("2026-12-29T00:00:00Z"),
      git: { isRepo: false },
      tabs,
    });
    expect(snap).toContain("- [working] 登录鉴权 · id 33333333 · display #3");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
