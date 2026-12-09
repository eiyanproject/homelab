import { test } from "node:test";
import assert from "node:assert/strict";
import { next } from "./counter.js";

test("counts up", () => assert.equal(next(1, 10), 2));
test("wraps at max", () => assert.equal(next(9, 10), 0));
test("rejects a bad max", () => assert.throws(() => next(0, 0), RangeError));
