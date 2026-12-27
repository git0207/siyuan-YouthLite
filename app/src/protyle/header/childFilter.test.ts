import * as assert from "node:assert/strict";
import {test} from "node:test";
import {
    matchesChildFilter,
    MOBILE_CHILD_FILTER_THRESHOLD,
    shouldShowChildFilter,
} from "./childFilter";

test("shouldShowChildFilter only enables on mobile when child count reaches threshold", () => {
    assert.equal(shouldShowChildFilter(MOBILE_CHILD_FILTER_THRESHOLD - 1, true), false);
    assert.equal(shouldShowChildFilter(MOBILE_CHILD_FILTER_THRESHOLD, true), true);
    assert.equal(shouldShowChildFilter(MOBILE_CHILD_FILTER_THRESHOLD + 5, false), false);
});

test("matchesChildFilter performs case-insensitive trimmed substring matching", () => {
    assert.equal(matchesChildFilter("2026.12 record", ""), true);
    assert.equal(matchesChildFilter("2026.12 record", "   "), true);
    assert.equal(matchesChildFilter("2026.12 record", "12 RECORD"), true);
    assert.equal(matchesChildFilter("备忘录-旅行清单", "旅行"), true);
    assert.equal(matchesChildFilter("备忘录-旅行清单", "账单"), false);
});
