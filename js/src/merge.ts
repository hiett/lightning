/** A JSON scalar. */
export type JsonScalar = string | number | boolean | null;

/** Any value that can be transported as JSON. */
export type JsonValue = JsonScalar | JsonValue[] | { [key: string]: JsonValue };

/** A JSON object. */
export type JsonObject = { [key: string]: JsonValue };

/**
 * An accumulated payload: JSON, plus `undefined` before the first update and
 * in unfilled list slots.
 */
export type MergeValue =
  | JsonScalar
  | undefined
  | MergeValue[]
  | { [key: string]: MergeValue };

const REORDER_KEY = "$";

/**
 * Applies a server diff to the value it was computed against, returning a new
 * frozen value that shares unchanged subtrees with `original`. Neither argument
 * is mutated.
 *
 * A diff is a scalar (the new value), `[v]` (replaced by v), `[]` (deleted), or
 * an object of changes. For a list, the keys are indices and `"$"` says where
 * each item came from: an old index, a `[start, length]` run, or -1 for new.
 */
export function merge(original: MergeValue, update: JsonValue): MergeValue {
  if (Array.isArray(update)) {
    return mergeReplacement(update);
  }

  if (update === null || typeof update !== "object") {
    return update;
  }

  if (Array.isArray(original)) {
    return mergeArray(original, update);
  }

  // Against an object, "$" is an ordinary field name, e.g. inside a JSON scalar.
  if (isPlainObject(original)) {
    return mergeMap(original, update);
  }

  if (hasOwn(update, REORDER_KEY)) {
    return mergeArray([], update);
  }

  return mergeMap(original, update);
}

function mergeReplacement(update: JsonValue[]): MergeValue {
  if (update.length === 1) {
    return copyValue(update[0]);
  }

  if (update.length === 0) {
    return undefined;
  }

  return copyValue(update);
}

/** Deep-copies and freezes a value from a diff, leaving the diff untouched. */
function copyValue(value: MergeValue): MergeValue {
  if (Array.isArray(value)) {
    const copy: MergeValue[] = [];
    for (const item of value) {
      copy.push(copyValue(item));
    }
    Object.freeze(copy);
    return copy;
  }

  if (isPlainObject(value)) {
    const copy: { [key: string]: MergeValue } = {};
    for (const key of Object.keys(value)) {
      defineField(copy, key, copyValue(value[key]));
    }
    Object.freeze(copy);
    return copy;
  }

  return value;
}

function mergeArray(
  original: readonly MergeValue[],
  update: JsonObject,
): MergeValue {
  const merged: MergeValue[] = [];

  if (hasOwn(update, REORDER_KEY)) {
    const reorder = update[REORDER_KEY];
    if (Array.isArray(reorder)) {
      for (const entry of reorder) {
        if (Array.isArray(entry)) {
          const start = entry[0];
          const length = entry[1];
          if (typeof start === "number" && typeof length === "number") {
            for (let i = start; i < start + length; i++) {
              merged.push(original[i]);
            }
          } else {
            // Keep the slots, so later index keys still line up.
            const slots = typeof length === "number" && length > 0 ? length : 1;
            for (let i = 0; i < slots; i++) {
              merged.push(undefined);
            }
          }
        } else if (typeof entry === "number" && entry >= 0) {
          merged.push(original[entry]);
        } else {
          // -1: a new item, filled in by its index key below.
          merged.push(undefined);
        }
      }
    }
  } else {
    // No "$" means same order; {"$": []} means empty.
    for (const item of original) {
      merged.push(item);
    }
  }

  for (const key of Object.keys(update)) {
    if (key === REORDER_KEY) {
      continue;
    }

    // Only canonical decimal keys: Number() also accepts "", " 1" and "1e3".
    const index = Number(key);
    if (!Number.isInteger(index) || index < 0 || String(index) !== key) {
      continue;
    }

    // Index keys address the list after reordering.
    merged[index] = merge(merged[index], update[key]);
  }

  Object.freeze(merged);
  return merged;
}

function mergeMap(original: MergeValue, update: JsonObject): MergeValue {
  const merged: Record<string, MergeValue> = isPlainObject(original)
    ? { ...original }
    : {};

  for (const key of Object.keys(update)) {
    const value = update[key];

    if (Array.isArray(value) && value.length === 0) {
      delete merged[key];
    } else {
      // Own properties only, so a field named "toString" has no previous value.
      const previous = hasOwn(merged, key) ? merged[key] : undefined;
      defineField(merged, key, merge(previous, value));
    }
  }

  Object.freeze(merged);
  return merged;
}

/** Returns a deep copy of a merged payload, with holes as null. */
export function toJson(value: MergeValue): JsonValue {
  if (Array.isArray(value)) {
    const out: JsonValue[] = [];
    // Not .map, which would keep holes.
    for (let i = 0; i < value.length; i++) {
      out.push(toJson(value[i]));
    }
    return out;
  }

  if (isPlainObject(value)) {
    const out: JsonObject = {};
    for (const key of Object.keys(value)) {
      defineField(out, key, toJson(value[key]));
    }
    return out;
  }

  return value === undefined ? null : value;
}

function isPlainObject(
  value: MergeValue,
): value is { [key: string]: MergeValue } {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function hasOwn(object: object, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(object, key);
}

/** Sets a field without letting a key named "__proto__" reach the prototype. */
function defineField<T>(target: Record<string, T>, key: string, value: T): void {
  if (key === "__proto__") {
    Object.defineProperty(target, key, {
      value,
      writable: true,
      enumerable: true,
      configurable: true,
    });
  } else {
    target[key] = value;
  }
}
