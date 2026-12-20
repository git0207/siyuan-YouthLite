import {strict as assert} from "node:assert";
import {it} from "node:test";
import {affectsChildDocs, childDeletePaths, childSelection, listChildDocs} from "./childDocs";

it("selects ranges in either direction, skips disabled rows and toggles independent items", () => {
    const rows = [{id: "a"}, {id: "b", specTooNew: true}, {id: "c"}, {id: "d"}];
    const selected = childSelection(rows, new Set(), 3, 0, false);
    assert.deepEqual([...selected], ["a", "c", "d"]);
    assert.deepEqual([...childSelection(rows, selected, 2, 2, true)], ["a", "d"]);
    assert.deepEqual([...childSelection(rows, selected, 0, 2, false)], ["a", "c"]);
});

it("only deletes direct children of the requested parent, never the parent or siblings", () => {
    const files = [{id: "a", path: "/root/12/a.sy"}, {id: "b", path: "/root/12/b.sy"}];
    assert.deepEqual(childDeletePaths("/root/12.sy", files), files.map(file => file.path));
    assert.deepEqual(childDeletePaths("/root/12.sy", files, new Set(["b"])), [files[1].path]);
    assert.deepEqual(childDeletePaths("/root/12.sy", files, new Set()), []);
    assert.deepEqual(childDeletePaths("/root/12.sy", files, new Set(["a", "moved"])), []);
    for (const path of ["/root/12.sy", "/root/a.sy", "/root/12/c/a.sy"]) {
        assert.deepEqual(childDeletePaths("/root/12.sy", [{id: "a", path}]), []);
    }
    assert.deepEqual(childDeletePaths("/root/12.sy", [{...files[0], specTooNew: true}]), []);
});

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
