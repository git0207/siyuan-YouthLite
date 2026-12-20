import {strict as assert} from "node:assert";
import {it} from "node:test";
import {dateGroups, planDates} from "./dateSubDocs";

it("includes both endpoints across years and rejects invalid or oversized ranges", () => {
    assert.deepEqual(dateGroups("range", "2026-12-31", "2027-01-01", "YYYY.MM.DD")[0].days,
        ["2026.12.31", "2027.01.01"]);
    for (const [start, end] of [["", ""], ["2025-02-29", "2025-03-01"], ["2026-03-02", "2026-03-01"],
        ["2024-01-01", "2025-01-01"]]) {
        assert.deepEqual(dateGroups("range", start, end, "YYYY.MM.DD"), []);
    }
});

it("creates one flat month or twelve groups with Gregorian leap days", () => {
    assert.equal(dateGroups("month", "1900-02", "", "YYYY-MM-DD")[0].days.length, 28);
    const groups = dateGroups("year", "2000", "", "YYYY-MM-DD");
    assert.equal(groups.length, 12);
    assert.equal(groups[1].month, "2000.02 record");
    assert.equal(groups[1].days.at(-1), "2000-02-29");
    assert.equal(groups.flatMap(group => group.days).length, 366);
    assert.equal(groups[3].days.length, 30);
});

it("reuses existing months and skips only matching days under that month", async () => {
    const groups = dateGroups("year", "2026", "", "YYYY.MM.DD");
    const plan = await planDates(groups, new Map([["2026.01 record", "jan"], ["2026.02.01", "other"]]),
        async path => {
            assert.equal(path, "jan");
            return new Map([["2026.01.01", "day"]]);
        });
    assert.equal(plan.count, 364 + 11);
    assert.equal(plan.skipped, 2);
    assert.equal(plan.groups[0].path, "jan");
    assert.equal(plan.groups[0].days[0], "2026.01.02");
    assert.equal(plan.groups[1].days[0], "2026.02.01");
});
