import {strict as assert} from "node:assert";
import {it} from "node:test";
import {affectsChildDocs, childDeletePaths, listChildDocs, pageBlocks, pageDeletionIDs, pageOrderMoves, pageOrderPaths, standaloneChildID} from "./childDocs";

it("replays tree order into the original page slots without moving intervening text", () => {
    const slots = [
        {id: "a", parentID: "doc", previousID: undefined},
        {id: "b", parentID: "doc", previousID: "text"},
        {id: "c", parentID: "doc", previousID: "b"},
    ];
    assert.deepEqual(pageOrderMoves(slots, ["a", "b", "c"]), []);
    assert.deepEqual(pageOrderMoves(slots, ["c", "a", "b"]), [
        {action: "move", id: "c", parentID: "doc", previousID: undefined},
        {action: "move", id: "a", parentID: "doc", previousID: "text"},
        {action: "move", id: "b", parentID: "doc", previousID: "a"},
    ]);
    assert.deepEqual(pageOrderMoves(slots, ["b", "c"]), []);
});

it("orders only page slots, keeping unlinked siblings and ignoring duplicates and foreign references", () => {
    const files = ["a", "legacy", "b", "c"].map(id => ({id, path: "/parent/" + id + ".sy"}));
    assert.deepEqual(pageOrderPaths(files, ["c", "other", "a", "a", "b"]),
        ["/parent/c.sy", "/parent/legacy.sy", "/parent/a.sy", "/parent/b.sy"]);
    assert.deepEqual(pageOrderPaths(files, ["a", "b", "c"]), []);
    assert.deepEqual(pageOrderPaths(files, ["c"]), []);
});

it("deletes only marked page blocks, once per child, never on cut or replacement", () => {
    const ids = ["a", null, "b", "a"];
    assert.deepEqual([...pageDeletionIDs(ids, "Delete")], ["a", "b"]);
    assert.deepEqual([...pageDeletionIDs(ids, "Backspace")], ["a", "b"]);
    assert.equal(pageDeletionIDs(ids, "remove").size, 0);
    assert.equal(pageDeletionIDs([null, undefined], "Delete").size, 0);
});

it("only recognizes a standalone dynamic reference to a direct child, including version 10 links", () => {
    const children = new Set(["child"]);
    const ref = {id: "child", subtype: "d", type: "block-ref"};
    assert.equal(standaloneChildID(children, ref, "\u200b1111", "1111"), "child");
    assert.equal(standaloneChildID(children, ref, "see 1111", "1111"), undefined);
    assert.equal(standaloneChildID(children, {...ref, id: "sibling"}, "1111", "1111"), undefined);
    assert.equal(standaloneChildID(children, {...ref, subtype: "s"}, "1111", "1111"), undefined);
    assert.equal(standaloneChildID(children, {...ref, type: "a"}, "1111", "1111"), undefined);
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

it("refreshes child icons for body changes and changes to direct descendants", () => {
    const changed = (cmd: string, data: unknown) => affectsChildDocs("year", new Set(["month"]), {cmd, data});
    assert.ok(changed("create", {path: "/daily/year/month.sy"}));
    assert.ok(changed("create", {path: "/daily/year/month/day.sy"}));
    assert.ok(!changed("create", {path: "/daily/year/month/day/detail.sy"}));
    assert.ok(changed("docPageChanged", "month"));
    assert.ok(!changed("docPageChanged", "elsewhere"));
    assert.ok(changed("removeDoc", {ids: ["day"], parentID: "month"}));
    assert.ok(changed("moveDoc", {fromPath: "/daily/year/month/day.sy", newPath: "/other/day.sy"}));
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

it("keeps manual links out of child page actions and prefers the original marked block", () => {
    const target = "20261230000000-child01";
    const original = "20261230000100-source1";
    const marker = original + ":" + target;
    const make = (nodeId: string, source?: string, id = target) => {
        const block = {dataset: {type: "NodeParagraph", nodeId}, getAttribute: () => source ?? null, closest: () => false};
        const content = {parentElement: block, textContent: "Title", querySelector: (): null => null, querySelectorAll: () => [1]};
        Object.assign(block, {firstElementChild: content});
        return {parentElement: content, textContent: "Title", dataset: {type: "block-ref", subtype: "d", id}};
    };
    const scan = (...refs: ReturnType<typeof make>[]) => pageBlocks({querySelectorAll: () => refs} as unknown as ParentNode,
        new Set(refs.map(ref => ref.dataset.id)));
    const manual = make("20261230000200-manual1");
    const copy = make("20261230000200-copy001", marker);
    const page = make(original, marker);
    assert.equal(scan(manual, copy).size, 0);
    assert.equal(scan(manual, copy, page).get(target)?.dataset.nodeId, original);
    assert.equal(scan(make(original, marker, "20261230000000-another")).size, 0);
    const legacy = make("20261230000000-legacy1");
    assert.equal(scan(legacy, manual).get(target)?.dataset.nodeId, legacy.parentElement.parentElement.dataset.nodeId);
    assert.equal(scan(legacy, make("20261230000000-legacy2")).size, 0);
    assert.equal(scan(make(original), make("20261230000100-source2", undefined, "20261230000003-child02"),
        make("20261230000100-source3", undefined, "20261230000005-child03")).size, 3);
});
