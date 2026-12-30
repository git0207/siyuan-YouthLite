import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {resolve} from "node:path";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, ScriptTarget, transpileModule} from "typescript";

const preprocess: (source: string, options: {MOBILE: boolean; BROWSER: boolean}) => string =
    require("ifdef-loader/preprocessor").parse;

for (const mobile of [false, true]) {
    test(`${mobile ? "mobile" : "desktop"} marks body pages without adding a list below the title`, async () => {
        const source = readFileSync(resolve(__dirname, "Title.ts"), "utf8");
        const compiled = transpileModule(preprocess(source, {MOBILE: mobile, BROWSER: mobile}), {
            compilerOptions: {module: ModuleKind.CommonJS, target: ScriptTarget.ES2021},
        }).outputText;
        const page = {dataset: {} as DOMStringMap};
        const text = {dataset: {} as DOMStringMap};
        const parent = {dataset: {} as DOMStringMap};
        const table = {dataset: {} as DOMStringMap};
        const timers: Array<() => Promise<void>> = [];
        const moduleExports: {Title?: {prototype: any}} = {};
        runInNewContext(compiled, {
            exports: moduleExports,
            window: {siyuan: {mobile: {}}, setTimeout: (fn: () => Promise<void>) => timers.push(fn)},
            clearTimeout: () => {},
            MutationObserver: class { observe() {} },
            require: (name: string) => {
                if (name === "../../layout/dock/docTree/dataSource") {
                    return {docTreeDataSource: {range: async () => ({files: [{id: "body"}, {id: "text", hasContent: true}, {id: "parent", subFileCount: 1}, {id: "ledger", isDatabase: true}]})}};
                }
                if (name.endsWith("/pageIcon")) return require("../../emoji/pageIcon");
                if (name === "./childDocs") {
                    return {
                        listChildDocs: async (read: (offset: number) => Promise<any>) => (await read(0)).files,
                        pageBlocks: (_editor: unknown, ids: Set<string>) => ids.has("body") ? new Map([["body", page], ["text", text], ["parent", parent], ["ledger", table]]) : new Map(),
                    };
                }
                return {};
            },
        });
        const title = Object.create(moduleExports.Title.prototype);
        title.childIDs = new Set();
        title.childRequest = 0;
        title.element = {after: () => assert.fail("unexpected title list")};
        title.protyle = {
            element: {id: "editor"}, model: mobile ? undefined : {}, notebookId: "nb",
            block: {rootID: "parent", parentID: "parent"}, options: {},
            wysiwyg: {element: {querySelectorAll: (): unknown[] => []}},
        };
        title.refreshChildren();
        assert.equal(timers.length, 1);
        await timers[0]();
        assert.equal(page.dataset.childPage, "body");
        assert.equal(page.dataset.childDatabase, undefined);
        assert.equal(page.dataset.childEmpty, "true");
        assert.equal(text.dataset.childEmpty, undefined);
        assert.equal(parent.dataset.childEmpty, undefined);
        assert.equal(table.dataset.childEmpty, undefined);
        assert.equal(table.dataset.childPage, "ledger");
        assert.equal(table.dataset.childDatabase, "true");
    });
}
