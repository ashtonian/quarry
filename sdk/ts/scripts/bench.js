// Time and heap bytes of one call of each operation, in the form `go test
// -bench` prints, which benchstat reads:
//
//	pnpm run bench | benchstat /dev/stdin
//
// The server is a function that answers at once, so a result is the client's
// own work and that of the Response it reads.

import console from "node:console";
import { readFileSync } from "node:fs";
import process from "node:process";
import { URL } from "node:url";
import { createClient, filter } from "../dist/index.js";

const WARM_UP = 2_000;
const CALLS = 500;
const RUNS = Number(process.env["BENCH_COUNT"] ?? 5);

const wire = JSON.parse(readFileSync(new URL("../../../testdata/sdk_wire.json", import.meta.url), "utf8"));
const schema = wire.exchanges.schema.response.body;
const rows = Array.from({ length: 50 }, (_, i) => ({
  item: { id: `item-${i}`, name: `item ${i}`, labels: { rack: String(i % 8), depth: i } },
  relations: { tags: ["new", "sale"] },
}));
const page = JSON.stringify({ items: rows, page_info: { has_next_page: false, has_prev_page: false } });
const row = JSON.stringify(rows[0]);
const patched = JSON.stringify({ updated: [rows[0].item] });

const json = { "Content-Type": "application/json" };

function answer(method, url) {
  if (method === "PATCH") return patched;
  if (url.includes("schema")) return JSON.stringify(schema);
  return url.includes("item-1") ? row : page;
}

const server = (input, init) => Promise.resolve(new globalThis.Response(answer(init?.method, String(input)), { status: 200, headers: json }));
const plain = createClient({ baseURL: "https://api.test", fetch: server }).resource("items", { schema: "wire_items" });
const validating = createClient({ baseURL: "https://api.test", fetch: server, validateBeforeSend: true }).resource("items", { schema: "wire_items" });

const list = (resource) => () => resource.list({ filter: filter().where("name", "alpha").build(), sort: [{ field: "name", order: "asc" }], pageSize: 50 });
const operations = {
  Get: () => plain.get("item-1"),
  List: list(plain),
  ListValidated: list(validating),
  Patch: () => plain.patch("item-1", { name: "bravo" }),
  PatchValidated: () => validating.patch("item-1", { name: "bravo" }),
};

// measure is nanoseconds and heap bytes a call. Nothing is collected while
// the calls run: the young generation the script is started with holds them.
async function measure(operation) {
  globalThis.gc();
  const before = process.memoryUsage().heapUsed;
  const start = process.hrtime.bigint();
  for (let i = 0; i < CALLS; i++) await operation();
  const elapsed = Number(process.hrtime.bigint() - start);
  const allocated = process.memoryUsage().heapUsed - before;
  return { time: elapsed / CALLS, bytes: allocated / CALLS };
}

for (const [name, operation] of Object.entries(operations)) {
  for (let i = 0; i < WARM_UP; i++) await operation();
  for (let run = 0; run < RUNS; run++) {
    const { time, bytes } = await measure(operation);
    console.log(`Benchmark${name}\t${CALLS}\t${time.toFixed(0)} ns/op\t${bytes.toFixed(0)} B/op`);
  }
}
