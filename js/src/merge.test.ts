import { describe, expect, it } from "vitest";

import { merge, toJson, type JsonValue, type MergeValue } from "./merge.js";

// Each diff is what live/diff.go sends for `previous` -> `next`.
const groundTruth: ReadonlyArray<{
  name: string;
  previous: JsonValue;
  diff: JsonValue;
  next: JsonValue;
}> = [
  {
    name: "map: change, delete and add fields",
    previous: { address: { city: "sf", state: "ca" }, age: 30, name: "bob" },
    diff: {
      address: { city: "oakland" },
      age: [],
      friends: [["bob", "charlie"]],
      name: "alice",
    },
    next: {
      address: { city: "oakland", state: "ca" },
      friends: ["bob", "charlie"],
      name: "alice",
    },
  },
  {
    name: "list: compressed reorder plus a new item",
    previous: [0, 1, 2, 3],
    diff: { $: [[1, 3], -1], "3": 4 },
    next: [1, 2, 3, 4],
  },
  {
    name: "list: items swapped by id, then one edited",
    previous: [
      { id: 10, age: 20, name: "bob" },
      { id: 13, name: "alice" },
    ],
    diff: { $: [1, 0], "1": { age: 23 } },
    next: [
      { id: 13, name: "alice" },
      { id: 10, age: 23, name: "bob" },
    ],
  },
  {
    name: "shapes: 0123 -> 3 -1 0 1 4",
    previous: ["0", "1", "2", "3"],
    diff: { $: [3, -1, [0, 2], -1], "1": "-1", "4": "4" },
    next: ["3", "-1", "0", "1", "4"],
  },
  {
    name: "shapes: abcd -> bcde",
    previous: ["a", "b", "c", "d"],
    diff: { $: [[1, 3], -1], "3": "e" },
    next: ["b", "c", "d", "e"],
  },
  {
    name: "shapes: abcd -> zcd",
    previous: ["a", "b", "c", "d"],
    diff: { $: [-1, [2, 2]], "0": "z" },
    next: ["z", "c", "d"],
  },
  {
    name: "shapes: abc -> ca",
    previous: ["a", "b", "c"],
    diff: { $: [2, 0] },
    next: ["c", "a"],
  },
  {
    name: "shapes: ab -> xy",
    previous: ["a", "b"],
    diff: { $: [-1, -1], "0": "x", "1": "y" },
    next: ["x", "y"],
  },
  {
    name: "shapes: abc -> ab",
    previous: ["a", "b", "c"],
    diff: { $: [[0, 2]] },
    next: ["a", "b"],
  },
  {
    name: "shapes: a -> empty",
    previous: ["a"],
    diff: { $: [] },
    next: [],
  },
  {
    name: "shapes: empty -> a",
    previous: [],
    diff: { $: [-1], "0": "a" },
    next: ["a"],
  },
  {
    name: "initial snapshot (previous nil)",
    previous: null,
    diff: [{ users: [{ id: 10, age: 20, name: "bob" }, { id: 13, name: "alice" }] }],
    next: {
      users: [
        { id: 10, age: 20, name: "bob" },
        { id: 13, name: "alice" },
      ],
    },
  },
  {
    name: "scalar -> scalar",
    previous: 1,
    diff: 2,
    next: 2,
  },
  {
    name: "value -> null",
    previous: 1,
    diff: [null],
    next: null,
  },
  {
    name: "null -> scalar",
    previous: null,
    diff: "a",
    next: "a",
  },
  {
    name: "map: field removed",
    previous: { a: 1, b: 2 },
    diff: { b: [] },
    next: { a: 1 },
  },
  {
    name: "map: nested recursive",
    previous: { a: { b: 1, c: 2 } },
    diff: { a: { b: 9 } },
    next: { a: { b: 9, c: 2 } },
  },
  {
    name: "map: id changed in slot",
    previous: { id: 1, n: "a" },
    diff: [{ id: 2, n: "b" }],
    next: { id: 2, n: "b" },
  },
  {
    name: "map: scalar -> object",
    previous: { a: 1 },
    diff: { a: [{ b: 2 }] },
    next: { a: { b: 2 } },
  },
  {
    name: "map: object -> scalar",
    previous: { a: { b: 2 } },
    diff: { a: 1 },
    next: { a: 1 },
  },
  {
    name: "map: array field replaced wholesale",
    previous: { a: [1, 2] },
    diff: { a: "x" },
    next: { a: "x" },
  },
  {
    name: "new field: empty array",
    previous: { a: 1 },
    diff: { b: [[]] },
    next: { a: 1, b: [] },
  },
  {
    name: "new field: one-element array",
    previous: { a: 1 },
    diff: { b: [["x"]] },
    next: { a: 1, b: ["x"] },
  },
  {
    name: "new field: longer array",
    previous: { a: 1 },
    diff: { b: [["x", "y"]] },
    next: { a: 1, b: ["x", "y"] },
  },
  {
    name: "new field: object",
    previous: { a: 1 },
    diff: { b: [{ c: 2 }] },
    next: { a: 1, b: { c: 2 } },
  },
  {
    name: "new field: null",
    previous: { a: 1 },
    diff: { b: [null] },
    next: { a: 1, b: null },
  },
  {
    name: "new field: scalar stays bare",
    previous: { a: 1 },
    diff: { b: "x" },
    next: { a: 1, b: "x" },
  },
  {
    name: "new field: object with an id",
    previous: { a: 1 },
    diff: { b: [{ id: 7, c: 2 }] },
    next: { a: 1, b: { id: 7, c: 2 } },
  },
  {
    name: "new field: nested one execution down",
    previous: { u: { n: "bob" } },
    diff: { u: { tags: [["x"]] } },
    next: { u: { n: "bob", tags: ["x"] } },
  },
  {
    name: "new field: value appearing where there was null",
    previous: { a: null },
    diff: { a: [[1, 2]] },
    next: { a: [1, 2] },
  },
  {
    name: 'object carrying a "$" field',
    previous: { a: { $: 1, b: 2 } },
    diff: { a: { $: 2 } },
    next: { a: { $: 2, b: 2 } },
  },
  {
    name: "by id: append carol",
    previous: [
      { id: 10, name: "bob" },
      { id: 13, name: "alice" },
    ],
    diff: { $: [[0, 2], -1], "2": [{ id: 99, name: "carol" }] },
    next: [
      { id: 10, name: "bob" },
      { id: 13, name: "alice" },
      { id: 99, name: "carol" },
    ],
  },
  {
    name: "by id: prepend + edit",
    previous: [
      { id: "a", n: 1 },
      { id: "b", n: 2 },
    ],
    diff: { $: [-1, [0, 2]], "0": [{ id: "c", n: 3 }], "2": { n: 22 } },
    next: [
      { id: "c", n: 3 },
      { id: "a", n: 1 },
      { id: "b", n: 22 },
    ],
  },
  {
    name: "by id: remove middle",
    previous: [{ id: "a" }, { id: "b" }, { id: "c" }],
    diff: { $: [0, 2] },
    next: [{ id: "a" }, { id: "c" }],
  },
  {
    name: "connection edges",
    previous: {
      viewer: {
        feed: {
          edges: [
            { cursor: "MQ==", node: { id: "1", title: "one" } },
            { cursor: "Mg==", node: { id: "2", title: "two" } },
          ],
          pageInfo: { endCursor: "Mg==", hasNextPage: true },
        },
      },
    },
    diff: {
      viewer: {
        feed: {
          edges: {
            $: [1, -1],
            "0": { node: { title: "TWO" } },
            "1": [{ cursor: "Mw==", node: { id: "3", title: "three" } }],
          },
          pageInfo: { endCursor: "Mw==", hasNextPage: false },
        },
      },
    },
    next: {
      viewer: {
        feed: {
          edges: [
            { cursor: "Mg==", node: { id: "2", title: "TWO" } },
            { cursor: "Mw==", node: { id: "3", title: "three" } },
          ],
          pageInfo: { endCursor: "Mw==", hasNextPage: false },
        },
      },
    },
  },
  {
    name: "repeated: 1,3 -> 1,1,3",
    previous: [1, 3],
    diff: { $: [0, -1, 1], "1": 1 },
    next: [1, 1, 3],
  },
  {
    name: "repeated: 1,1,3 -> 1,1",
    previous: [1, 1, 3],
    diff: { $: [[0, 2]] },
    next: [1, 1],
  },
  {
    name: "array with nulls and ids",
    previous: [
      { id: "0" },
      { id: "1" },
      { id: "2" },
      { id: "3" },
      null,
    ],
    diff: { $: [4, 3, -1, [0, 2], -1], "2": [{ id: "-1" }], "5": [{ id: "4" }] },
    next: [
      null,
      { id: "3" },
      { id: "-1" },
      { id: "0" },
      { id: "1" },
      { id: "4" },
    ],
  },
  {
    name: "array of arrays",
    previous: [["a"], ["b"]],
    diff: { "1": { $: [-1], "0": "c" } },
    next: [["a"], ["c"]],
  },
  {
    name: "deep nested change",
    previous: {
      a: { b: { c: [{ id: 1, d: "x" }, { id: 2, d: "y" }] } },
    },
    diff: { a: { b: { c: { "1": { d: "z" } } } } },
    next: {
      a: { b: { c: [{ id: 1, d: "x" }, { id: 2, d: "z" }] } },
    },
  },
  {
    name: "bool flip",
    previous: { ok: true },
    diff: { ok: false },
    next: { ok: false },
  },
];

describe("merge against real server diffs", () => {
  for (const testCase of groundTruth) {
    it(testCase.name, () => {
      const merged = merge(testCase.previous, testCase.diff);
      expect(toJson(merged)).toEqual(toJson(testCase.next));
    });
  }
});

describe("worked examples", () => {
  const docMapPrevious = {
    name: "bob",
    address: { state: "ca", city: "sf" },
    age: 30,
  };
  const docMapNext = {
    name: "alice",
    address: { state: "ca", city: "oakland" },
    friends: ["bob", "charlie"],
  };

  it("updates a scalar, recurses into a map, deletes a field and adds a complex one", () => {
    const merged = merge(docMapPrevious, {
      name: "alice",
      address: { city: "oakland" },
      age: [],
      friends: [["bob", "charlie"]],
    });

    expect(merged).toEqual(docMapNext);
  });

  it("applies a compressed reordering", () => {
    expect(merge([0, 1, 2, 3], { $: [[1, 3], -1], "3": 4 })).toEqual([
      1, 2, 3, 4,
    ]);
  });

  it("applies the same reordering uncompressed", () => {
    expect(merge([0, 1, 2, 3], { $: [1, 2, 3, -1], "3": 4 })).toEqual([
      1, 2, 3, 4,
    ]);
  });

  it("reorders objects by id and then updates one of them", () => {
    const merged = merge(
      [
        { id: 10, name: "bob", age: 20 },
        { id: 13, name: "alice" },
      ],
      { $: [1, 0], "1": { age: 23 } },
    );

    expect(merged).toEqual([
      { id: 13, name: "alice" },
      { id: 10, name: "bob", age: 23 },
    ]);
  });
});

describe("the reorder field", () => {
  it("treats an absent $ as unchanged order, not as an empty array", () => {
    expect(merge(["a", "b", "c"], { "1": "B" })).toEqual(["a", "B", "c"]);
  });

  it('treats "$": [] as an empty array, not as an absent reordering', () => {
    expect(merge(["a", "b", "c"], { $: [] })).toEqual([]);
  });

  it("reads [start, length] as a count, not as an end index", () => {
    expect(
      merge(["a", "b", "c", "d", "e"], { $: [[0, 3], -1], "3": "X" }),
    ).toEqual(["a", "b", "c", "X"]);
  });

  it("does not lose the tail of a run that does not start at 1", () => {
    expect(merge(["a", "b", "c", "d"], { $: [-1, [2, 2]], "0": "z" })).toEqual([
      "z",
      "c",
      "d",
    ]);
  });

  it("indexes the array after reordering, not before", () => {
    expect(merge(["a", "b"], { $: [1, 0], "0": "B" })).toEqual(["B", "a"]);
  });

  it("leaves a slot empty when a -1 is not filled by the diff", () => {
    expect(toJson(merge(["a"], { $: [-1, 0] }))).toEqual([null, "a"]);
  });

  it("survives a source index past the end of the previous array", () => {
    expect(toJson(merge(["a"], { $: [5] }))).toEqual([null]);
  });

  it("keeps later slots aligned when a run is malformed", () => {
    expect(
      toJson(
        merge(["a", "b", "c"], { $: [["x", 2], 2], "0": "A", "1": "B" }),
      ),
    ).toEqual(["A", "B", "c"]);
  });

  it("ignores an index key that is not a plain decimal index", () => {
    expect(toJson(merge(["a", "b"], { "": "X" }))).toEqual(["a", "b"]);
    expect(toJson(merge(["a", "b"], { "01": "X" }))).toEqual(["a", "b"]);
    expect(toJson(merge(["a", "b"], { " 1": "X" }))).toEqual(["a", "b"]);
  });
});

describe("the four diff encodings", () => {
  it("replaces a complex value without merging into it", () => {
    expect(merge({ keep: 1, sub: { keep: 2, a: 3 } }, { sub: [{ a: 4 }] })).toEqual(
      { keep: 1, sub: { a: 4 } },
    );
  });

  it("deletes a field given a 0-element array", () => {
    expect(merge({ a: 1, b: { c: 2 } }, { b: [] })).toEqual({ a: 1 });
  });

  it("deletes a list field given [] rather than emptying it", () => {
    expect(merge({ list: ["x"] }, { list: [] })).toEqual({});
  });

  it("replaces a scalar with a bare value", () => {
    expect(merge({ n: 1 }, { n: 2 })).toEqual({ n: 2 });
    expect(merge({ n: "a" }, { n: false })).toEqual({ n: false });
  });

  it("encodes a value becoming null as a replacement, not a deletion", () => {
    expect(merge({ n: 1 }, { n: [null] })).toEqual({ n: null });
  });

  it("merges an empty diff to an empty object", () => {
    expect(merge(undefined, {})).toEqual({});
  });

  it("leaves a value untouched when the diff mentions nothing", () => {
    expect(merge({ a: 1 }, {})).toEqual({ a: 1 });
  });

  it("reads a multi-element array as a literal value", () => {
    expect(merge({ a: 1 }, { b: ["x", "y"] })).toEqual({ a: 1, b: ["x", "y"] });
  });
});

describe("immutability and sharing", () => {
  it("does not mutate the previous value", () => {
    const previous = { a: 1, list: ["x", "y"] };
    const snapshot = JSON.parse(JSON.stringify(previous)) as unknown;

    merge(previous, { a: 2, list: { $: [1, 0] } });

    expect(previous).toEqual(snapshot);
  });

  it("does not mutate the incoming diff", () => {
    const diff = { $: [1, 0], "1": { n: 2 } };

    merge([{ n: 1 }, { n: 2 }], diff);

    expect(diff).toEqual({ $: [1, 0], "1": { n: 2 } });
  });

  it("does not freeze or adopt a replacement out of the incoming diff", () => {
    const replacement = { list: [{ n: 1 }] };
    const diff = { a: [replacement] };

    const merged = merge({ a: 0 }, diff) as { a: { list: { n: number }[] } };

    expect(Object.isFrozen(replacement)).toBe(false);
    expect(Object.isFrozen(replacement.list[0])).toBe(false);
    expect(merged.a).not.toBe(replacement);
    expect(merged.a.list[0]).not.toBe(replacement.list[0]);
    expect(Object.isFrozen(merged.a.list[0])).toBe(true);
    expect(merged.a).toEqual(replacement);
  });

  it("does not read a previous value off the prototype chain", () => {
    const diff = JSON.parse('{"__proto__": {"$": [-1], "0": "a"}}') as JsonValue;

    const merged = merge({}, diff) as Record<string, unknown>;

    expect(merged["__proto__"]).toEqual(["a"]);
  });

  it("shares subtrees the diff did not touch", () => {
    const previous = { kept: { deep: [1, 2, 3] }, changed: 1 };
    const merged = merge(previous, { changed: 2 }) as {
      kept: unknown;
      changed: number;
    };

    expect(merged.kept).toBe(previous.kept);
    expect(merged.changed).toBe(2);
  });

  it("freezes what it produces", () => {
    const merged = merge({ a: 1 }, { a: 2 });
    expect(Object.isFrozen(merged)).toBe(true);
  });

  it("keeps a payload out of the prototype chain", () => {
    // Parsed, because an object literal would set the prototype.
    const diff = JSON.parse('{"__proto__": {"polluted": true}}') as JsonValue;

    const merged = merge({ a: 1 }, diff) as Record<string, unknown>;

    expect(({} as Record<string, unknown>)["polluted"]).toBeUndefined();
    expect(Object.getPrototypeOf(merged)).toBe(Object.prototype);
  });
});

describe("applying a sequence of diffs", () => {
  it("accumulates a live query the way a subscription does", () => {
    let payload: MergeValue = merge(undefined, [
      { users: [{ name: "bob" }, { name: "alice" }] },
    ]);
    expect(payload).toEqual({ users: [{ name: "bob" }, { name: "alice" }] });

    payload = merge(payload, { users: { "1": { name: "alex" } } });
    expect(payload).toEqual({ users: [{ name: "bob" }, { name: "alex" }] });

    payload = merge(payload, {
      users: { $: [[0, 2], -1], "2": [{ name: "carol" }] },
    });
    expect(payload).toEqual({
      users: [{ name: "bob" }, { name: "alex" }, { name: "carol" }],
    });

    payload = merge(payload, { users: { $: [[1, 2]] } });
    expect(payload).toEqual({
      users: [{ name: "alex" }, { name: "carol" }],
    });
  });

  it("starts over from a snapshot after a reconnect", () => {
    const beforeDrop = merge(undefined, [{ users: [{ name: "bob" }] }]);
    expect(beforeDrop).toEqual({ users: [{ name: "bob" }] });

    const afterReconnect = merge(undefined, [{ users: [{ name: "zoe" }] }]);
    expect(afterReconnect).toEqual({ users: [{ name: "zoe" }] });
  });
});

describe("toJson", () => {
  it("copies, so the merge state stays apart from what Relay holds", () => {
    const payload = merge(undefined, [{ id: 1, a: { id: 2, b: 3 } }]);

    const copy = toJson(payload) as Record<string, unknown>;

    expect(copy).toEqual({ id: 1, a: { id: 2, b: 3 } });
    expect(copy["a"]).not.toBe((payload as Record<string, unknown>)["a"]);
  });

  it("leaves everything else alone", () => {
    expect(toJson({ a: [1, "two", true, null] })).toEqual({
      a: [1, "two", true, null],
    });
  });

  it("renders an unfilled array slot as null", () => {
    expect(toJson([undefined, 1])).toEqual([null, 1]);
  });
});
