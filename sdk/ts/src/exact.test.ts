// What the client makes of numbers a JavaScript number cannot hold: refused
// by default, read as bigints where exactIntegers says the schema document
// types a 64-bit integer, and written exactly either way.

import { describe, expect, expectTypeOf, it } from "vitest";

import { type ClientConfig, createClient } from "./client.js";
import { ApiError, InexactNumberError, ResponseError, SchemaValidationError } from "./core/errors.js";
import { filter } from "./filter/builder.js";
import { type ResourceSchema, SCHEMA_VERSION } from "./schema.js";

const BIG = "9007199254740993";
const MAX_UINT64 = "18446744073709551615";

const int64 = { data_type: "int", number_kind: "int64" } as const;
const ops = ["add", "remove", "replace"] as const;
const compared = ["eq", "in", "gt"] as const;

// A resource with a 64-bit integer everywhere a document types one: a
// column, a list, a document's member, an array of documents, a typed
// document that holds itself, a map by a pattern, and one no filter names.
const events: ResourceSchema = {
  version: SCHEMA_VERSION,
  resource: "events",
  revision: "e1",
  key: ["id"],
  filter: {
    fields: {
      id: { name: "id", ...int64, operators: [...compared] },
      counter: { name: "counter", ...int64, operators: [...compared] },
      seen: { name: "seen", data_type: "int", operators: [...compared] },
      small: { name: "small", data_type: "int", number_kind: "int32", operators: [...compared] },
      quoted: { name: "quoted", ...int64, wire: "string", operators: [...compared] },
      ratio: { name: "ratio", data_type: "float", number_kind: "float64", operators: [...compared] },
      price: { name: "price", data_type: "decimal", operators: [...compared] },
      marks: { name: "marks", data_type: "array", elem: "int", number_kind: "uint64", operators: ["contains", "some"], element: { name: "marks", data_type: "int", number_kind: "uint64", operators: [...compared] } },
      "meta.size": { name: "meta.size", ...int64, operators: [...compared] },
      stops: { name: "stops", data_type: "json", operators: ["some"], elements: { "at.tick": { name: "at.tick", ...int64, operators: [...compared] } } },
      "tree.left.weight": { name: "tree.left.weight", ...int64, operators: [...compared] },
      owner: { name: "owner", ...int64, operators: ["some"], includable: true, expandable: true, relation: { kind: "belongs_to", target: "owners" } },
    },
  },
  patch: {
    max_operations: 0,
    paths: {
      "/counter": { ...int64, allowed_ops: [...ops] },
      "/small": { data_type: "int", number_kind: "int32", allowed_ops: [...ops] },
      "/ratio": { data_type: "float", number_kind: "float64", minimum: "0", allowed_ops: [...ops] },
      "/dims/*": { ...int64, allowed_ops: [...ops] },
      "/dims/scale": { data_type: "float", number_kind: "float64", allowed_ops: [...ops] },
      "/tree": { data_type: "json", allowed_ops: [...ops], members: { left: { data_type: "object", repeats: 1 }, count: { ...int64, maximum: BIG } } },
    },
  },
  create: { max_relation_values: 0, fields: { counter: { ...int64, default: 7 }, serial: int64, rating: { data_type: "float", number_kind: "float32" } } },
  replace: { max_relation_values: 0, fields: { counter: int64, ratio: { data_type: "float" } }, held: ["id"] },
  list: { default_page_size: 10, max_page_size: 100, max_expand_rows: 100, deleted_rows: false, totals: ["exact", "estimated"], expand_depth: 2, expand_paths: { "owner.team": { kind: "belongs_to", target: "teams", expand_limit: 1 } } },
};

const target = (resource: string): ResourceSchema => ({
  version: SCHEMA_VERSION,
  resource,
  revision: `${resource}1`,
  filter: { fields: { quota: { name: "quota", ...int64, operators: ["eq"] } } },
});

const schemas: Record<string, ResourceSchema> = { events, owners: target("owners"), teams: target("teams") };

interface Sent {
  method: string;
  url: URL;
  body: string | undefined;
}

// serve answers the schema routes with the documents above, and any other
// request with the JSON text given, as written.
function serve(text: string, status = 200, served = schemas) {
  const sent: Sent[] = [];
  const documents: string[] = [];
  const fetchFn: typeof globalThis.fetch = (input, init) => {
    const url = new URL(input instanceof Request ? input.url : String(input));
    const [, name] = /^\/schemas\/(.+)$/.exec(url.pathname) ?? [];
    if (name !== undefined) {
      documents.push(name);
      const doc = served[name];
      const missing = { code: "E2078", message: "no such resource" };
      return Promise.resolve(new Response(JSON.stringify(doc ?? missing), { status: doc ? 200 : 404 }));
    }
    sent.push({ method: init?.method ?? "GET", url, body: typeof init?.body === "string" ? init.body : undefined });
    return Promise.resolve(new Response(text, { status, headers: { "Content-Type": "application/json" } }));
  };
  const client = (config: Partial<ClientConfig> = {}) => createClient({ baseURL: "https://api.test", fetch: fetchFn, ...config });
  return { sent, documents, client };
}

interface Event {
  id: bigint;
  counter: bigint;
  ratio: number;
  marks: bigint[];
  meta: { size: bigint };
  dims: Record<string, bigint>;
}

const page = (items: string, rest = "") => `{"items":[${items}],"page_info":{"has_next_page":false,"has_prev_page":false}${rest}}`;

async function thrownBy(call: Promise<unknown>): Promise<unknown> {
  return call.then(() => undefined, (err: unknown) => err);
}

describe("a number a JavaScript number would round", () => {
  const row = `{"id":1,"counter":${BIG}}`;
  const calls: { name: string; answer: string; pointer: string; call: (c: ReturnType<ReturnType<typeof serve>["client"]>) => Promise<unknown> }[] = [
    { name: "a list's item", answer: page(`{"id":1},${row}`), pointer: "/items/1/counter", call: (c) => c.resource("events").list() },
    { name: "a walk's page", answer: page(row), pointer: "/items/0/counter", call: (c) => c.resource("events").listAll().next() },
    { name: "an expanded row", answer: page('{"id":1}', `,"_expanded":{"owner":{"o/1":{"quota":${BIG}}}}`), pointer: "/_expanded/owner/o~11/quota", call: (c) => c.resource("events").list({ expand: ["owner"] as never }) },
    { name: "a get's row", answer: row, pointer: "/counter", call: (c) => c.resource("events").get(1) },
    { name: "a create's answer", answer: `{"created":[${row}]}`, pointer: "/created/0/counter", call: (c) => c.resource("events").create({ id: 1 }) },
    { name: "a patch's answer", answer: `{"updated":[${row}]}`, pointer: "/updated/0/counter", call: (c) => c.resource("events").patch(1, {}) },
    { name: "a batch patch's answer", answer: `{"updated":[${row}]}`, pointer: "/updated/0/counter", call: (c) => c.resource("events").patchMany([1], {}) },
    { name: "a replace's answer", answer: `{"updated":[${row}]}`, pointer: "/updated/0/counter", call: (c) => c.resource("events").replace(1, {}) },
    { name: "a delete's answer", answer: `{"deleted":[${row}]}`, pointer: "/deleted/0/counter", call: (c) => c.resource("events").delete(1) },
    { name: "a request's answer", answer: `[${row}]`, pointer: "/0/counter", call: (c) => c.request("GET", "report") },
  ];

  it.each(calls)("is refused in $name, naming its place", async ({ answer, pointer, call }) => {
    const server = serve(answer);
    const err = await thrownBy(call(server.client()));
    expect(err).toBeInstanceOf(InexactNumberError);
    expect(err).toBeInstanceOf(ResponseError);
    expect(err).toMatchObject({ name: "InexactNumberError", status: 200, code: "", pointer, text: BIG });
    expect((err as Error).message).toContain(`the number at ${pointer} is ${BIG}, which a JavaScript number would round to 9007199254740992`);
    // The default needs no schema document.
    expect(server.documents).toEqual([]);
  });

  it("is refused as a decimal of more digits than a double holds", async () => {
    const err = await thrownBy(serve('{"price":12345678901.123456789}').client().resource("events").get(1));
    expect(err).toMatchObject({ name: "InexactNumberError", pointer: "/price", text: "12345678901.123456789" });
  });

  it("is refused in a schema document", async () => {
    const doc = JSON.stringify(target("events")).replace('"quota":{', `"quota":{"default":${BIG},`);
    const fetchFn = () => Promise.resolve(new Response(doc));
    const err = await thrownBy(createClient({ baseURL: "https://api.test", fetch: fetchFn }).resource("events").schema());
    expect(err).toMatchObject({ name: "InexactNumberError", pointer: "/filter/fields/quota/default" });
  });

  it("leaves a refused request its status, code and message, and is the cause", async () => {
    const server = serve(`{"code":"E2073","message":"too large","details":{"value":${BIG}}}`, 422);
    const err = await thrownBy(server.client().resource("events").list());
    expect(err).toBeInstanceOf(ApiError);
    expect(err).not.toBeInstanceOf(ResponseError);
    expect(err).toMatchObject({ status: 422, code: "E2073", message: "too large", body: { code: "E2073", message: "too large" } });
    expect((err as ApiError).body.details).toBeUndefined();
    expect((err as ApiError).cause).toMatchObject({ name: "InexactNumberError", status: 422, pointer: "/details/value", text: BIG });
  });

  it("is not a float in its shortest text, an integer to 2^53 or a facet's key", async () => {
    const numbers = "[0.1,0.30000000000000004,1e21,1.7976931348623157e+308,5e-324,1e-7,-0,9007199254740991,3.4028235e+38]";
    const rows = await serve(`{"ratios":${numbers}}`).client().resource<{ ratios: number[] }>("events").get(1);
    expect(rows.item.ratios).toEqual(JSON.parse(numbers));
    const facets = await serve(page("", `,"facets":{"counter":[{"key":"${BIG}","count":2}]}`)).client().resource<Event>("events").facets(["counter"]);
    expect(facets).toEqual({ counter: [{ key: BIG, count: 2 }] });
  });
});

describe("exactIntegers", () => {
  const exact = { exactIntegers: true };

  it("reads a member the document types as a 64-bit integer as a bigint, whatever its magnitude", async () => {
    const row = `{"id":1,"counter":${BIG},"seen":2,"small":3,"quoted":"${BIG}","ratio":4,"price":5.5,"marks":[6,${MAX_UINT64}],
      "meta":{"size":7,"other":8},"stops":[{"at":{"tick":9,"lap":10}}],"dims":{"w":11,"scale":12},
      "tree":{"count":13,"left":{"count":14,"weight":15,"left":{"count":16,"weight":17}}},"serial":18,"unlisted":19,"owner":20}`;
    const { item } = await serve(row).client(exact).resource("events").get(1n);
    expect(item).toStrictEqual({
      id: 1n, counter: 9007199254740993n, seen: 2n, small: 3, quoted: BIG, ratio: 4, price: 5.5, marks: [6n, 18446744073709551615n],
      meta: { size: 7n, other: 8 }, stops: [{ at: { tick: 9n, lap: 10 } }], dims: { w: 11n, scale: 12 },
      tree: { count: 13n, left: { count: 14n, weight: 15n, left: { count: 16n, weight: 17n } } }, serial: 18n, unlisted: 19, owner: 20,
    });
  });

  const read = { id: 1n, counter: 2n };
  const calls: { name: string; answer: string; want: unknown; call: (c: ReturnType<ReturnType<typeof serve>["client"]>) => Promise<unknown> }[] = [
    { name: "a list's items", answer: page('{"id":1,"counter":2}'), want: { items: [read] }, call: (c) => c.resource("events").list() },
    { name: "a create's answer", answer: '{"created":[{"id":1,"counter":2}]}', want: { created: [read] }, call: (c) => c.resource("events").create({}) },
    { name: "an upsert's answer", answer: '{"created":[],"updated":[{"id":1,"counter":2}],"existing":[{"id":1,"counter":2}],"indexes":{"created":[],"updated":[0],"existing":[1]}}', want: { updated: [read], existing: [read], indexes: { created: [], updated: [0], existing: [1] } }, call: (c) => c.resource("events").createMany([{}, {}] as never, { onConflict: { target: "$key", action: "merge" } }) },
    { name: "a patch's answer", answer: '{"updated":[{"id":1,"counter":2}]}', want: { updated: [read] }, call: (c) => c.resource("events").patch(1n, {}) },
    { name: "a batch patch's answer", answer: '{"updated":[{"id":1,"counter":2}]}', want: { updated: [read] }, call: (c) => c.resource("events").patchMany([1n], {}) },
    { name: "a replace's answer", answer: '{"updated":[{"id":1,"counter":2}]}', want: { updated: [read] }, call: (c) => c.resource("events").replace(1n, {}) },
    { name: "a restore's answer", answer: '{"updated":[{"id":1,"counter":2}]}', want: { updated: [read] }, call: (c) => c.resource("events").restore(1n) },
    { name: "a delete's answer", answer: '{"deleted":[{"id":1,"counter":2}]}', want: { deleted: [read] }, call: (c) => c.resource("events").delete(1n) },
    { name: "a batch delete's answer", answer: '{"deleted":[{"id":1,"counter":2}]}', want: { deleted: [read] }, call: (c) => c.resource("events").deleteMany([1n]) },
  ];

  it.each(calls)("holds for $name", async ({ answer, want, call }) => {
    expect(await call(serve(answer).client(exact))).toMatchObject(want as object);
  });

  it("reads each expanded row by its own resource's document", async () => {
    const expanded = `"_expanded":{"owner":{"5":{"quota":1,"counter":2}},"owner.team":{"6":{"quota":3}}}`;
    const want = { owner: { "5": { quota: 1n, counter: 2 } }, "owner.team": { "6": { quota: 3n } } };
    const listed = serve(page('{"id":1}', `,"_relations":{"owner":{"1":["5"]}},${expanded}`));
    const answer = await listed.client(exact).resource("events").list({ expand: ["owner.team"] as never });
    expect(answer._expanded).toStrictEqual(want);
    expect(answer._relations).toEqual({ owner: { "1": ["5"] } });
    expect(listed.documents.toSorted()).toEqual(["events", "owners", "teams"]);
    const got = await serve(`{"id":1,${expanded}}`).client(exact).resource("events").get(1n, { expand: ["owner.team"] as never });
    expect(got._expanded).toStrictEqual(want);
    expect(got.item).toStrictEqual({ id: 1n });
  });

  it("refuses a rounded number of a member no document lists", async () => {
    const err = await thrownBy(serve(`{"counter":${BIG},"unlisted":${BIG}}`).client(exact).resource("events").get(1n));
    expect(err).toMatchObject({ name: "InexactNumberError", pointer: "/unlisted" });
  });

  it("reads a schema document's defaults as it reads their members", async () => {
    const doc = JSON.stringify(events).replace('"default":7', `"default":${BIG}`);
    const fetchFn = () => Promise.resolve(new Response(doc));
    const schema = await createClient({ baseURL: "https://api.test", fetch: fetchFn, ...exact }).resource("events").schema();
    expect(schema.create?.fields["counter"]?.default).toBe(9007199254740993n);
    const listFn = () => Promise.resolve(new Response(`{"schemas":[${doc}]}`));
    const [listed] = await createClient({ baseURL: "https://api.test", fetch: listFn, ...exact }).schemas();
    expect(listed?.create?.fields["counter"]?.default).toBe(9007199254740993n);
  });

  it("fetches the document once, before the request, which is not sent without it", async () => {
    const server = serve('{"updated":[{"counter":1}]}');
    const handle = server.client(exact).resource("events");
    await handle.patch(1n, {});
    await handle.patch(1n, {});
    expect(server.documents).toEqual(["events"]);
    expect(server.sent).toHaveLength(2);
    const without = serve('{"updated":[]}', 200, {});
    expect(await thrownBy(without.client(exact).resource("events").patch(1n, {}))).toMatchObject({ status: 404, code: "E2078" });
    expect(without.sent).toEqual([]);
  });

  it("reads no document for a request of the application's own", async () => {
    const server = serve('{"counter":1}');
    expect(await server.client(exact).resource("events").request("GET", { key: 1n })).toEqual({ counter: 1 });
    expect(server.documents).toEqual([]);
  });
});

describe.each([
  { validateBeforeSend: false, exactIntegers: false },
  { validateBeforeSend: true, exactIntegers: false },
  { validateBeforeSend: true, exactIntegers: true },
])("a bigint in a request, with %o", (config) => {
  it("is sent as the number it is in a filter, on either transport", async () => {
    const server = serve(page(""));
    const handle = server.client(config).resource<Event>("events");
    const conditions = filter<Event>().where("counter", { $in: [9007199254740993n, 1n] }).where("marks", { $some: { $gt: 18446744073709551614n } }).build();
    await handle.list({ filter: conditions });
    await handle.list({ filter: conditions }, { method: "POST" });
    const text = `{"counter":{"$in":[${BIG},1]},"marks":{"$some":{"$gt":18446744073709551614}}}`;
    expect(server.sent[0]?.url.searchParams.get("filter")).toBe(text);
    expect(server.sent[1]?.body).toBe(`{"filter":${text}}`);
  });

  it("is sent as the number it is in a create, a replace, a patch and a key", async () => {
    const created = serve('{"created":[{}]}');
    await created.client(config).resource("events").create({ counter: 9007199254740993n, serial: -9223372036854775808n, rating: 2n });
    expect(created.sent[0]?.body).toBe(`{"counter":${BIG},"serial":-9223372036854775808,"rating":2}`);
    const updated = serve('{"updated":[{}]}');
    const handle = updated.client(config).resource("events");
    await handle.replace(9007199254740993n, { id: 9007199254740993n, counter: 5n });
    await handle.patch(9007199254740993n, { counter: 9007199254740993n, tree: { count: 9007199254740993n } });
    expect(updated.sent.map(({ url, body }) => [url.pathname, body])).toEqual([
      [`/events/${BIG}`, `{"id":${BIG},"counter":5}`],
      [`/events/${BIG}`, `{"counter":${BIG},"tree":{"count":${BIG}}}`],
    ]);
  });
});

describe("validation of a bigint", () => {
  const handle = serve('{"updated":[{}]}').client({ validateBeforeSend: true }).resource("events");

  it.each([
    { name: "past its kind's range", input: { counter: 9223372036854775808n } },
    { name: "past a narrower kind's range", input: { small: 2147483648n } },
    { name: "past a document member's bound, by one", input: { tree: { count: 9007199254740994n } } },
    { name: "below a float's bound", input: { ratio: -1n } },
  ])("refuses one $name", async ({ input }) => {
    expect(await thrownBy(handle.patch(1, input))).toBeInstanceOf(SchemaValidationError);
  });

  it("refuses one for a string or a field its server carries as a string", async () => {
    for (const operand of [{ quoted: 5n }, { counter: { $in: ["5"] } }]) {
      expect(await thrownBy(handle.list({ filter: operand }))).toBeInstanceOf(SchemaValidationError);
    }
  });
});

it("a row's bigint members take bigint operands", () => {
  const handle = serve("").client().resource<Event, bigint>("events");
  expectTypeOf(handle.list).parameter(0).toExtend<{ filter?: object } | undefined>();
  expectTypeOf<{ counter: { $gt: bigint } }>().toExtend<NonNullable<NonNullable<Parameters<typeof handle.list>[0]>["filter"]>>();
  expectTypeOf<{ marks: { $some: { $in: bigint[] } } }>().toExtend<NonNullable<NonNullable<Parameters<typeof handle.list>[0]>["filter"]>>();
  expectTypeOf<{ counter: bigint; meta: { size: bigint } }>().toExtend<Parameters<typeof handle.patch>[1]>();
});
