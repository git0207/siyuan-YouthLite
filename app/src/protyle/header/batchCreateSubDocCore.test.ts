import {strict as assert} from "node:assert";
import {it} from "node:test";
import {
    BATCH_CREATE_SUB_DOC_LIMIT,
    createSubDocBatch,
    isSubDocBatchWithinLimit,
    planSubDocNames,
} from "./batchCreateSubDocCore";

const firstID = "20261220220000-aaaaaaa";
const secondID = "20261220220000-bbbbbbb";

it("plans unique new child names and counts skipped duplicates", () => {
    const plan = planSubDocNames("  2027年1月 \r\n\r\n2027年2月\n2027年1月\n已存在\n2027年3月\u20282027年4月",
        new Set(["已存在"]), value => value.trim());
    assert.deepEqual(plan, {
        names: ["2027年1月", "2027年2月", "2027年3月", "2027年4月"],
        skipped: 2,
    });
});

it("applies the supplied title normalizer before comparing names", () => {
    const plan = planSubDocNames("a\tb\nab\n  \n", new Set(["ab"]), value => value.replace(/\t/g, "").trim());
    assert.deepEqual(plan, {names: [], skipped: 2});
});

it("allows exactly the configured batch limit", () => {
    assert.equal(BATCH_CREATE_SUB_DOC_LIMIT, 50);
    assert.equal(isSubDocBatchWithinLimit(0), true);
    assert.equal(isSubDocBatchWithinLimit(BATCH_CREATE_SUB_DOC_LIMIT), true);
    assert.equal(isSubDocBatchWithinLimit(BATCH_CREATE_SUB_DOC_LIMIT + 1), false);
});

it("creates pages sequentially and stops at the first failure", async () => {
    const calls: string[] = [];
    const result = await createSubDocBatch(["第一页", "第二页", "第三页"], async (name) => {
        calls.push(name);
        if (name === "第二页") {
            return {code: -1, msg: "创建失败", data: {commitState: "none"}};
        }
        return {code: 0, data: {id: name === "第一页" ? firstID : secondID, document: {}}};
    }, "操作失败");
    assert.deepEqual(calls, ["第一页", "第二页"]);
    assert.deepEqual(result.created, ["第一页"]);
    assert.deepEqual(result.failure, {name: "第二页", message: "创建失败"});
});

it("reports a transport failure with the fallback message and preserves earlier creations", async () => {
    const result = await createSubDocBatch(["第一页", "第二页"], async (name) => {
        if (name === "第二页") {
            throw new Error("");
        }
        return {code: 0, data: {id: firstID, document: {}}};
    }, "操作失败");
    assert.deepEqual(result.created, ["第一页"]);
    assert.deepEqual(result.failure, {name: "第二页", message: "操作失败"});
});

it("does not repeat a page that the kernel reports as committed with an error", async () => {
    const calls: string[] = [];
    const result = await createSubDocBatch(["第一页", "第二页"], async (name) => {
        calls.push(name);
        if (name === "第二页") {
            return {code: -1, msg: "模板失败", data: {id: secondID, document: {}}};
        }
        return {code: 0, data: {id: firstID, document: {}}};
    }, "操作失败");
    assert.deepEqual(calls, ["第一页", "第二页"]);
    assert.deepEqual(result.created, ["第一页", "第二页"]);
    assert.deepEqual(result.failure, {name: "第二页", message: "模板失败"});
});
