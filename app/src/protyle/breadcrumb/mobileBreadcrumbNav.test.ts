import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {resolve} from "node:path";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, ScriptTarget, transpileModule} from "typescript";

const preprocess: (source: string, options: {MOBILE: boolean; BROWSER: boolean}) => string =
    require("ifdef-loader/preprocessor").parse;

test("mobile breadcrumb wires parent-doc back button, keeps space sibling, and enables new-sub-doc", async () => {
    const source = readFileSync(resolve(__dirname, "index.ts"), "utf8");
    const compiled = transpileModule(preprocess(source, {MOBILE: true, BROWSER: true}), {
        compilerOptions: {module: ModuleKind.CommonJS, target: ScriptTarget.ES2021},
    }).outputText;

    const opened: any[] = [];
    const created: any[] = [];
    const batchCreated: any[] = [];
    const docInfoCallbacks: Array<(resp: any) => void> = [];
    let blurred = 0;

    const makeClassList = (initial: string[] = []) => {
        const set = new Set(initial);
        return {
            add: (...names: string[]) => names.forEach(n => set.add(n)),
            remove: (...names: string[]) => names.forEach(n => set.delete(n)),
            toggle: (name: string, force?: boolean) => {
                if (force === undefined) {
                    if (set.has(name)) set.delete(name);
                    else set.add(name);
                } else if (force) set.add(name);
                else set.delete(name);
            },
            contains: (name: string) => set.has(name),
        };
    };

    const parentSpan = {textContent: "上级"};
    const parentBtn: any = {
        attrs: {"data-type": "parent-doc"} as Record<string, string>,
        dataset: {} as Record<string, string>,
        classList: makeClassList(["protyle-breadcrumb__icon", "protyle-breadcrumb__parent", "fn__none"]),
        getAttribute(k: string) {
            if (k === "data-parent-id") return this.dataset.parentId ?? null;
            return this.attrs[k] ?? null;
        },
        setAttribute(k: string, v: string) { this.attrs[k] = v; },
        removeAttribute(k: string) {
            if (k === "data-parent-id") delete this.dataset.parentId;
            delete this.attrs[k];
        },
        querySelector(sel: string) { return sel === "span" ? parentSpan : null; },
        closest: (): null => null,
        isEqualNode: (other: any) => other === parentBtn,
    };
    const subDocBtn: any = {
        attrs: {"data-type": "new-sub-doc"} as Record<string, string>,
        classList: makeClassList(["block__icon"]),
        getAttribute(k: string) { return this.attrs[k] ?? null; },
        closest: (): null => null,
        isEqualNode: (other: any) => other === subDocBtn,
    };
    const batchSubDocBtn: any = {
        attrs: {"data-type": "batch-create-sub-doc"} as Record<string, string>,
        classList: makeClassList(["block__icon"]),
        getAttribute(k: string) { return this.attrs[k] ?? null; },
        closest: (): null => null,
        isEqualNode: (other: any) => other === batchSubDocBtn,
    };
    const spaceEl: any = {className: "protyle-breadcrumb__space"};
    const mobileMenuBtn: any = {
        attrs: {"data-type": "mobile-menu"} as Record<string, string>,
        nextElementSibling: spaceEl,
        isEqualNode: (other: any) => other === mobileMenuBtn,
    };

    let clickHandler: ((event: any) => Promise<void> | void) | undefined;
    const container: any = {
        className: "",
        _innerHTML: "",
        set innerHTML(val: string) { this._innerHTML = val; },
        get innerHTML() { return this._innerHTML; },
        firstElementChild: parentBtn,
        querySelector(sel: string) {
            if (sel === '[data-type="mobile-menu"]') return mobileMenuBtn;
            if (sel === '[data-type="parent-doc"]') return parentBtn;
            if (sel === '[data-type="new-sub-doc"]') return subDocBtn;
            if (sel === '[data-type="batch-create-sub-doc"]') return batchSubDocBtn;
            if (sel === ".protyle-breadcrumb__plugin") return {};
            return null;
        },
        addEventListener(type: string, fn: any) {
            if (type === "click") clickHandler = fn;
        },
        isEqualNode: (other: any) => other === container,
    };
    mobileMenuBtn.parentElement = container;
    parentBtn.parentElement = container;
    subDocBtn.parentElement = container;
    batchSubDocBtn.parentElement = container;

    const moduleExports: {Breadcrumb?: any} = {};
    runInNewContext(compiled, {
        exports: moduleExports,
        window: {
            siyuan: {
                isPublish: false,
                config: {
                    readonly: false,
                    keymap: {editor: {general: {exitFocus: {custom: ""}}}},
                },
                languages: {
                    breadcrumb: "面包屑",
                    exitFocus: "退出聚焦",
                    commandPanel: "命令面板",
                    newSubDoc: "新建子文档",
                    batchCreateSubDoc: "批量创建子文档",
                    lockEdit: "锁定",
                    gutterTip2: "文档菜单",
                    more: "更多",
                    context: "上下文",
                },
            },
        },
        document: {
            createElement: () => container,
        },
        HTMLElement: class {},
        require: (name: string) => {
            if (name === "../../constants") return {Constants: {CB_GET_SCROLL: "cb-scroll"}};
            if (name === "../../util/functions") return {isMobile: () => true};
            if (name === "../../util/escape") return {escapeAttr: String, escapeAriaLabel: String};
            if (name === "../util/compatibility") {
                return {isInAndroid: () => true, isInHarmony: () => false, isIPad: () => false, isMac: () => false, isPhablet: () => false, updateHotkeyTip: String};
            }
            if (name === "../../plugin/breadcrumbButton") return {mountBreadcrumbButtons: () => {}};
            if (name === "../../mobile/util/keyboardToolbar") {
                return {
                    bindMobileMenuKeyboard: () => () => {},
                    activeBlur: () => { blurred++; },
                };
            }
            if (name === "./history") return {DocumentHistory: class { destroy() {} }};
            if (name === "../undo/globalUndo") return {refreshUndoButtons: () => {}};
            if (name === "../../util/newFile") {
                return {newFileInTree: (...args: any[]) => created.push(args)};
            }
            if (name === "../header/batchCreateSubDoc") {
                return {openBatchCreateSubDocDialog: (...args: any[]) => batchCreated.push(args)};
            }
            if (name === "../../mobile/editor") {
                return {openMobileFileById: (...args: any[]) => opened.push(args)};
            }
            if (name === "../../util/pathName") {
                return {getDocDisplayName: (n: string) => n, isEncryptedBox: () => false};
            }
            if (name === "../../util/fetch") {
                return {
                    fetchPost: (_url: string, _data: any, cb: (resp: any) => void) => {
                        docInfoCallbacks.push(cb);
                    },
                };
            }
            if (name === "./mobileParentNav") {
                return require("./mobileParentNav");
            }
            return {};
        },
    });

    const protyle: any = {
        app: {id: "app"},
        lite: false,
        notebookId: "nb1",
        path: "/year2026/month12/day27.sy",
        block: {rootID: "day27"},
        element: {getAttribute: (): null => null},
        options: {render: {title: true}},
    };

    const breadcrumb = new moduleExports.Breadcrumb(protyle);
    assert.equal(breadcrumb.element, mobileMenuBtn);
    assert.equal(breadcrumb.element.nextElementSibling, spaceEl);
    assert.match(container.innerHTML, /data-type="parent-doc"/);
    assert.match(container.innerHTML, /data-type="new-sub-doc"/);
    assert.match(container.innerHTML, /data-type="batch-create-sub-doc"/);

    // 渲染嵌套子文档：展示返回上级按钮并异步更新父文档名称
    void breadcrumb.render(protyle);
    assert.equal(parentBtn.classList.contains("fn__none"), false);
    assert.equal(parentBtn.dataset.parentId, "month12");
    assert.equal(parentSpan.textContent, "上级");
    assert.equal(docInfoCallbacks.length, 1);
    docInfoCallbacks[0]({code: 0, data: {name: "2026.12 record", titleEmpty: false}});
    assert.equal(parentSpan.textContent, "2026.12 record");

    // 点击返回上级按钮
    await clickHandler({
        target: parentBtn,
        composedPath: () => [parentBtn],
        preventDefault() {},
        stopPropagation() {},
    });
    assert.equal(blurred, 1);
    assert.equal(opened.length, 1);
    assert.equal(opened[0][1], "month12");
    assert.equal(opened[0][4], "nb1");

    // 点击新建子文档按钮
    await clickHandler({
        target: subDocBtn,
        composedPath: () => [subDocBtn],
        preventDefault() {},
        stopPropagation() {},
    });
    assert.equal(blurred, 2);
    assert.equal(created.length, 1);
    assert.equal(created[0][1], "nb1");
    assert.equal(created[0][2], "/year2026/month12/day27.sy");

    // 点击批量创建子文档按钮
    await clickHandler({
        target: batchSubDocBtn,
        composedPath: () => [batchSubDocBtn],
        preventDefault() {},
        stopPropagation() {},
    });
    assert.equal(blurred, 3);
    assert.equal(batchCreated.length, 1);
    assert.equal(batchCreated[0][0], protyle);

    // 切换到顶层文档：隐藏返回上级按钮
    protyle.path = "/year2026.sy";
    protyle.block.rootID = "year2026";
    void breadcrumb.render(protyle);
    assert.equal(parentBtn.classList.contains("fn__none"), true);
    assert.equal(parentBtn.dataset.parentId, undefined);
});
