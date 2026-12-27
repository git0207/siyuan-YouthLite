import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {resolve} from "node:path";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, ScriptTarget, transpileModule} from "typescript";

const preprocess: (source: string, options: {MOBILE: boolean; BROWSER: boolean}) => string =
    require("ifdef-loader/preprocessor").parse;

const makeEl = (tag: string) => {
    const classes = new Set<string>();
    const el: any = {
        tagName: tag.toUpperCase(),
        className: "",
        dataset: {} as Record<string, string>,
        style: {} as Record<string, string>,
        children: [] as any[],
        title: "",
        disabled: false,
        textContent: "",
        lastElementChild: {textContent: ""},
        classList: {
            add: (...names: string[]) => names.forEach(n => classes.add(n)),
            remove: (...names: string[]) => names.forEach(n => classes.delete(n)),
            toggle: (name: string, force?: boolean) => {
                if (force === undefined) {
                    if (classes.has(name)) classes.delete(name);
                    else classes.add(name);
                } else if (force) {
                    classes.add(name);
                } else {
                    classes.delete(name);
                }
            },
            contains: (name: string) => classes.has(name),
        },
        after(sibling: any) { el.nextSibling = sibling; },
        replaceChildren(...nodes: any[]) { el.children = nodes; },
        remove() {},
        removeAttribute(attr: string) {
            if (attr === "data-child-page") delete el.dataset.childPage;
        },
    };
    return el;
};

test("mobile main editor refreshes child pages without desktop model, marks body pages, and opens via mobile API", async () => {
    const source = readFileSync(resolve(__dirname, "Title.ts"), "utf8");
    const compiled = transpileModule(preprocess(source, {MOBILE: true, BROWSER: true}), {
        compilerOptions: {module: ModuleKind.CommonJS, target: ScriptTarget.ES2021},
    }).outputText;

    const opened: any[] = [];
    let blurred = 0;
    let boundOpen: ((id: string) => void) | undefined;
    let boundVisible: any[] = [];
    const bodyPageBlock = makeEl("div");
    const timers: Array<() => Promise<void> | void> = [];

    const moduleExports: {Title?: {prototype: any}} = {};
    runInNewContext(compiled, {
        exports: moduleExports,
        window: {
            siyuan: {mobile: {}},
            setTimeout: (fn: () => void) => {
                timers.push(fn);
                return timers.length;
            },
        },
        document: {createElement: makeEl},
        clearTimeout: () => {},
        MutationObserver: class {
            observe() {}
            disconnect() {}
        },
        require: (name: string) => {
            if (name === "../../constants") return {Constants: {CB_GET_HL: "cb-get-hl"}};
            if (name === "../../mobile/editor") {
                return {openMobileFileById: (...args: any[]) => opened.push(args)};
            }
            if (name === "../../mobile/util/keyboardToolbar") {
                return {activeBlur: () => { blurred++; }};
            }
            if (name === "../../layout/dock/docTree/dataSource") {
                return {
                    docTreeDataSource: {
                        range: async () => ({
                            total: 2,
                            revision: "r1",
                            stale: false,
                            files: [
                                {id: "child-in-body", name: "In Body"},
                                {id: "child-in-list", name: "In List"},
                            ],
                        }),
                    },
                };
            }
            if (name === "./childDocs") {
                return {
                    affectsChildDocs: () => true,
                    listChildDocs: async (read: (offset: number) => Promise<any>) => (await read(0)).files,
                    pageBlocks: () => new Map([["child-in-body", bodyPageBlock]]),
                };
            }
            if (name === "./childSelection") {
                return {
                    bindChildSelection: (_list: any, _rows: any[], visible: any[], _nb: string, _path: string, _parent: string, open: (id: string) => void) => {
                        boundVisible = visible;
                        boundOpen = open;
                    },
                };
            }
            if (name === "./childFilter") {
                return {
                    shouldShowChildFilter: (count: number, mobile: boolean) => mobile && count >= 6,
                    mountMobileChildFilter: () => {},
                };
            }
            if (name === "../../util/pathName") return {getDocDisplayName: (name: string) => name};
            return {};
        },
    });

    const title = Object.create(moduleExports.Title.prototype);
    title.childIDs = new Set();
    title.childRequest = 0;
    title.element = makeEl("div");
    title.element.style.marginLeft = "16px";
    title.element.style.marginRight = "16px";
    title.summary = "Parent";
    title.protyle = {
        app: {id: "app"},
        element: {id: "editor"},
        model: undefined,
        notebookId: "nb1",
        path: "/parent.sy",
        block: {rootID: "parent", parentID: "parent"},
        options: {},
        wysiwyg: {
            element: {
                querySelectorAll: () => [bodyPageBlock],
            },
        },
    };

    title.refreshChildren();
    assert.equal(timers.length, 1);
    assert.equal(title.element.nextSibling, title.childList);
    assert.equal(title.childList.style.marginLeft, "16px");
    await timers[0]();

    assert.equal(bodyPageBlock.dataset.childPage, "child-in-body");
    assert.deepEqual(boundVisible.map(f => f.id), ["child-in-list"]);
    assert.equal(title.childList.classList.contains("fn__none"), false);

    boundOpen("child-in-list");
    assert.equal(blurred, 1);
    assert.equal(opened.length, 1);
    assert.deepEqual(opened[0][0], {id: "app"});
    assert.equal(opened[0][1], "child-in-list");
    assert.deepEqual([...opened[0][2]], ["cb-get-hl"]);
    assert.equal(opened[0][3], undefined);
    assert.equal(opened[0][4], "nb1");

    // 非主编辑器（如反链/历史）不渲染子页面列表
    const secondary = Object.create(moduleExports.Title.prototype);
    secondary.childIDs = new Set();
    secondary.childRequest = 0;
    secondary.element = makeEl("div");
    secondary.protyle = {
        element: {id: "backlink"},
        model: undefined,
        notebookId: "nb1",
        block: {rootID: "parent", parentID: "parent"},
        options: {backlinkData: []},
        wysiwyg: {element: {querySelectorAll: (): unknown[] => []}},
    };
    secondary.refreshChildren();
    assert.equal(secondary.childList, undefined);
});
