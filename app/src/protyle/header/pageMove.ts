import {showMessage} from "../../dialog/message";
import {documentParentID} from "../../util/documentCreate";
import {fetchSyncPost} from "../../util/fetch";
import {childDeletePaths, pageBlocks, pageOrderMoves, pageOrderPaths} from "./childDocs";
import {appendPageBlocks} from "./pageReference";

type PageMove = {fromNotebook: string, fromPath: string, toNotebook: string, toPath: string, newPath: string};
const bodyMove = "moveChildPageBlocks";
const failed = (error: unknown) => {
    console.error(error);
    showMessage(window.siyuan.languages.confirmActionFailed, 5000, "error");
    return false;
};

// 只在打开的正文中操作会漏掉未打开的父文档。使用与编辑器相同的独占段落判定。
const readPages = async (id: string, children: Set<string>, notebook?: string) => {
    const result = await fetchSyncPost("/api/block/getBlockDOM", {id, notebook});
    if (result.code !== 0) throw new Error(result.msg);
    const template = document.createElement("template");
    template.innerHTML = result.data.dom;
    const pages = pageBlocks(template.content, children);
    if (pages.size === children.size || children.size >= 3) return pages;
    const refs = template.content.querySelectorAll<HTMLElement>('div[data-type="NodeParagraph"]:not([custom-sy-child-page]) > [contenteditable] > span[data-type="block-ref"][data-subtype="d"]');
    if (refs.length < 3 || !Array.from(refs).some(ref => children.has(ref.dataset.id) && !pages.has(ref.dataset.id))) return pages;
    const info = await fetchSyncPost("/api/block/getBlockInfo", {id, notebook});
    if (info.code !== 0 || !info.data?.path) return pages;
    const list = await fetchSyncPost("/api/filetree/listDocsByPath", {
        notebook: info.data.box, path: info.data.path, maxListCount: 0, showHidden: true,
    });
    if (list.code !== 0) return pages;
    const siblings = new Set([...children, ...list.data.files.map(file => file.id)]);
    return new Map([...pageBlocks(template.content, siblings)].filter(([child]) => children.has(child)));
};

const removePages = async (ids: string[]) => {
    if (!ids.length) return;
    const result = await fetchSyncPost("/api/transactions", {
        reqId: Date.now(),
        transactions: [{doOperations: ids.map(id => ({action: "delete" as const, id}))}],
    });
    if (result.code !== 0) throw new Error(result.msg);
};

const cleanPageLinks = async (paths: string[]) => {
    const parents = new Map<string, Set<string>>();
    const deleted = new Set(paths.map(documentParentID));
    for (const path of paths) {
        const parent = path.split("/").at(-2);
        if (!parent || deleted.has(parent)) continue;
        if (!parents.has(parent)) parents.set(parent, new Set());
        parents.get(parent).add(documentParentID(path));
    }
    for (const [parent, children] of parents) {
        const pages = await readPages(parent, children);
        await removePages(Array.from(pages.values(), page => page.dataset.nodeId));
    }
};

export const removePageLinks = (paths: string[]) => cleanPageLinks(paths).catch(failed);

const syncMove = async (move: PageMove) => {
    const from = move.fromPath.split("/").at(-2);
    const to = documentParentID(move.toPath);
    const id = documentParentID(move.newPath);
    if (from === to || !id || documentParentID(move.fromPath) !== id) return;
    const children = new Set([id]);
    const source = from && (await readPages(from, children, move.fromNotebook)).get(id);
    const existing = to && (await readPages(to, children, move.toNotebook)).get(id);
    const info = await fetchSyncPost("/api/block/getBlockInfo", {id, notebook: move.toNotebook});
    if (info.code !== 0 || info.data.path !== move.newPath) return;
    if (!to || existing) {
        if (source) await removePages([source.dataset.nodeId]);
    } else if (source) {
        const result = await fetchSyncPost("/api/block/moveBlock", {id: source.dataset.nodeId, parentID: to});
        if (result.code !== 0) throw new Error(result.msg);
    } else {
        await appendPageBlocks(move.toPath, new Map([[id, info.data.rootTitleEmpty ? "" : info.data.rootTitle]]));
    }
};

let pending = Promise.resolve();

// 只响应用户在目录里提交的排序，不监听正文排序也会触发的全局刷新通知。
export const syncTreeOrder = (notebook: string, path: string) => {
    if (path === "/" || window.siyuan.config.readonly) return;
    pending = pending.then(async () => {
        const rootID = documentParentID(path);
        const list = await fetchSyncPost("/api/filetree/listDocsByPath", {notebook, path, maxListCount: 0, showHidden: true});
        if (list.code !== 0 || !list.data.files?.length) return;
        const ids = list.data.files.map(file => file.id);
        const pages = await readPages(rootID, new Set(ids), notebook);
        if (pages.size < 2) return;
        const slots = Array.from(pages.values(), page => ({
            id: page.dataset.nodeId,
            parentID: page.parentElement?.closest<HTMLElement>("[data-node-id]")?.dataset.nodeId || rootID,
            previousID: page.previousElementSibling?.getAttribute("data-node-id") || undefined,
        }));
        const order = ids.filter(id => pages.has(id)).map(id => pages.get(id).dataset.nodeId);
        const doOperations = pageOrderMoves(slots, order);
        if (doOperations.length) {
            await fetchSyncPost("/api/transactions", {reqId: Date.now(), transactions: [{doOperations}]});
        }
    }).catch(error => { failed(error); });
    return pending;
};

export const syncPageOrder = (protyle: IProtyle) => {
    const {notebookId: notebook, path, block: {rootID}} = protyle;
    if (window.siyuan.config.readonly || !path?.endsWith(`/${rootID}.sy`)) return;
    pending = pending.then(async () => {
        const list = await fetchSyncPost("/api/filetree/listDocsByPath", {notebook, path, maxListCount: 0, showHidden: true});
        if (list.code !== 0 || !list.data.files?.length) return;
        const files = list.data.files;
        // 编辑器可能只渲染一段正文，按事务落盘后的完整文档确定顺序。
        const pages = await readPages(rootID, new Set(files.map(file => file.id)), notebook);
        const paths = pageOrderPaths(files, pages.keys());
        if (!paths.length) return;
        const result = await fetchSyncPost("/api/filetree/changeSort", {notebook, paths});
        if (result.code !== 0) return;
        const customSort = 6;
        if (list.data.effectiveSortMode !== customSort) {
            await fetchSyncPost("/api/filetree/setDocSortMode", {id: rootID, sortMode: customSort});
        }
    }).catch(error => { failed(error); });
};

export const syncPageMoves = (event: IWebSocketData) => {
    // 只处理最终批次。每个后代的 moveDoc 通知并不表示它换了直属父级。
    if (event.callback === bodyMove || window.siyuan.config.readonly) return;
    for (const move of event.data.moves as PageMove[]) {
        pending = pending.then(() => syncMove(move)).catch(error => { failed(error); });
    }
};

// 正文移动由原生块事务保留精确落点。先核对真实源块和层级，避免把复制或普通引用当成页面移动。
const movePages = async (elements: Element[], target: string) => {
    const pages = elements.filter(element => element.hasAttribute("data-child-page"));
    if (!pages.length) return true;
    const ids = new Set(pages.map(page => page.getAttribute("data-child-page")));
    const source = await fetchSyncPost("/api/block/getBlockInfo", {id: pages[0].getAttribute("data-node-id")});
    if (source.code !== 0 || !source.data.path) return false;
    const {rootID, path, box} = source.data;
    if (rootID === target) return true;
    const children = await fetchSyncPost("/api/filetree/listDocsByPath", {
        notebook: box, path, maxListCount: 0, showHidden: true,
    });
    if (children.code !== 0 || childDeletePaths(path, children.data.files || [], ids).length !== ids.size) {
        throw new Error("Child page hierarchy changed");
    }
    const saved = await readPages(rootID, new Set(children.data.files.map(file => file.id)), box);
    if (pages.some(page => saved.get(page.getAttribute("data-child-page"))?.dataset.nodeId !== page.getAttribute("data-node-id"))) {
        throw new Error("Child page block changed");
    }
    // 目标已有独占引用时复用该位置，由目录同步清理原占位。
    const reuse = (await readPages(target, ids)).size > 0;
    if (reuse && pages.length !== elements.length) throw new Error("Mixed selection would duplicate a page");
    const result = await fetchSyncPost("/api/filetree/moveDocsByID", {
        fromIDs: [...ids], toID: target, callback: reuse ? undefined : bodyMove,
    });
    return result.code === 0 && !reuse;
};

export const movePageDocuments = (elements: Element[], target: string) => movePages(elements, target).catch(failed);
