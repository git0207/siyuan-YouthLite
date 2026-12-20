import {strict as assert} from "node:assert";
import {it} from "node:test";
import {affectsChildDocs, listChildDocs} from "./childDocs";

it("only refreshes the direct parent, including both sides of a move", () => {
    const changed = (cmd: string, data: unknown) => affectsChildDocs("year", new Set(["month"]), {cmd, data});
    assert.ok(changed("create", {path: "/daily/year/month.sy"}));
    assert.ok(!changed("create", {path: "/daily/year/month/day.sy"}));
    assert.ok(changed("rename", {path: "/daily/year/month.sy"}));
    assert.ok(changed("removeDoc", {ids: ["month"]}));
    assert.ok(!changed("removeDoc", {ids: ["day"]}));
    assert.ok(changed("moveDoc", {fromPath: "/daily/year/month.sy", newPath: "/other/month.sy"}));
    assert.ok(changed("moveDocs", {moves: [{fromPath: "/other/month.sy", newPath: "/daily/year/month.sy"}]}));
});

it("discards stale ranges and lists every page in tree order", async () => {
    const offsets: number[] = [];
    const rows = await listChildDocs(async (offset, revision) => {
        offsets.push(offset);
        if (offset) assert.equal(revision, "v1");
        return {stale: offsets.length === 2, revision: "v1", total: 2,
            files: [{id: String(offsets.length), name: "child"}]};
    }, () => true);
    assert.deepEqual(offsets, [0, 1, 0, 1]);
    assert.deepEqual(rows.map(row => row.id), ["3", "4"]);
});

it("ignores a late response after navigating away", async () => {
    const rows = await listChildDocs(async () => ({files: [{id: "old", name: "child"}], total: 1, stale: false, revision: "a"}), () => false);
    assert.equal(rows, undefined);
});
