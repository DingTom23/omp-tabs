import { appearance } from "../src/omp-tabs-look.ts";
import { applyLookPayload } from "../src/omp-tabs-host.ts";

// Go's TestLookContractWithExtension feeds the exact JSON emitted by the
// launcher and compares the resulting appearance with its own snapshot.
const requests = JSON.parse(await Bun.stdin.text());
const results = [];
for (const payload of requests) {
  const events = { refreshed: 0, queue: [] as string[], themes: [] as string[], restyled: 0 };
  applyLookPayload(payload, {
    statusEffort: { refresh: () => { events.refreshed++; } },
    queueSync: { update: (mode: string) => { events.queue.push(mode); } },
    themeBridge: { applyTheme: (name: string) => { events.themes.push(name); } },
    toggle: { restyle: () => { events.restyled++; } },
    active: {},
  });
  results.push({ appearance: JSON.parse(JSON.stringify(appearance)), events });
}
process.stdout.write(JSON.stringify(results));
