import * as assert from "node:assert/strict";
import {test} from "node:test";
import {
    canCreateMobileSubDoc,
    formatParentButtonLabel,
    resolveMobileParentDocID,
} from "./mobileParentNav";

test("resolveMobileParentDocID extracts parent ID for nested documents and ignores root docs", () => {
    assert.equal(resolveMobileParentDocID({
        notebookId: "nb1",
        path: "/2026year/2026month/2026day.sy",
        block: {rootID: "2026day"} as IProtyle["block"],
    }), "2026month");

    assert.equal(resolveMobileParentDocID({
        notebookId: "nb1",
        path: "/2026year/2026month.sy",
        block: {rootID: "2026month"} as IProtyle["block"],
    }), "2026year");

    assert.equal(resolveMobileParentDocID({
        notebookId: "nb1",
        path: "/2026year.sy",
        block: {rootID: "2026year"} as IProtyle["block"],
    }), undefined);
});

test("resolveMobileParentDocID ignores lite, snapshot, and backlink protyles", () => {
    const base = {
        notebookId: "nb1",
        path: "/parent/child.sy",
        block: {rootID: "child"} as IProtyle["block"],
    };
    assert.equal(resolveMobileParentDocID({...base, lite: true}), undefined);
    assert.equal(resolveMobileParentDocID({...base, options: {history: {snapshot: "s1"}} as IProtyle["options"]}), undefined);
    assert.equal(resolveMobileParentDocID({...base, options: {backlinkData: []} as IProtyle["options"]}), undefined);
});

test("canCreateMobileSubDoc validates editable main document context", () => {
    const valid = {
        notebookId: "nb1",
        path: "/memo/topic.sy",
        block: {rootID: "topic"} as IProtyle["block"],
        options: {render: {title: true}} as IProtyle["options"],
    };
    assert.equal(canCreateMobileSubDoc(valid, false, false), true);
    assert.equal(canCreateMobileSubDoc(valid, true, false), false);
    assert.equal(canCreateMobileSubDoc(valid, false, true), false);
    assert.equal(canCreateMobileSubDoc({...valid, lite: true}, false, false), false);
    assert.equal(canCreateMobileSubDoc({...valid, path: "/memo/other.sy"}, false, false), false);
    assert.equal(canCreateMobileSubDoc({...valid, options: {render: {title: false}} as IProtyle["options"]}, false, false), false);
});

test("formatParentButtonLabel trims titles and falls back to 上级", () => {
    assert.equal(formatParentButtonLabel("  2026.12 record  "), "2026.12 record");
    assert.equal(formatParentButtonLabel("   "), "上级");
    assert.equal(formatParentButtonLabel(undefined), "上级");
});
