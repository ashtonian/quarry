import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { createClient } from "./client.js";
import { ResponseError } from "./core/index.js";
import { KEY_CONFLICT } from "./schema.js";

interface AnswerCase {
  name: string;
  exchange: "create" | "create_upsert" | "patch_many" | "delete_many";
  body: unknown;
  valid: boolean;
}

const answers = new URL("../../../testdata/answer_shapes.json", import.meta.url);
const cases = JSON.parse(readFileSync(answers, "utf8")) as AnswerCase[];

it.each(cases)("write answer $name", async ({ body, valid, exchange }) => {
  const fetch: typeof globalThis.fetch = () => Promise.resolve(Response.json(body, { status: exchange === "create" ? 201 : 200 }));
  const items = createClient({ baseURL: "https://api.test", fetch }).resource<{ id: string; name: string }>("items");
  const row = { id: "a", name: "alpha" };
  const calls = {
    create: () => items.create(row),
    create_upsert: () => items.create(row, { onConflict: { target: KEY_CONFLICT, action: "merge" } }),
    patch_many: () => items.patchMany(["a"], { name: "alpha" }),
    delete_many: () => items.deleteMany(["a"]),
  };
  const result = calls[exchange]();
  if (valid) await expect(result).resolves.toBeDefined();
  else await expect(result).rejects.toBeInstanceOf(ResponseError);
});
