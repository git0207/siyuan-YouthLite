import type {IDocTreeRange} from "../../layout/dock/docTree/types";

type Child = Pick<IFile, "id" | "specTooNew">;

export const pageDeletionIDs = (ids: (string | null | undefined)[], action: "Delete" | "Backspace" | "remove") =>
    new Set<string>(action === "remove" ? [] : ids.filter((id): id is string => !!id));

export const standaloneChildID = (children: ReadonlySet<string>, ref: DOMStringMap, paragraph: string, label: string) => {
    if (ref.type === "block-ref" && ref.subtype === "d" && children.has(ref.id) &&
        paragraph.replace(/\u200b/g, "").trim() === label.replace(/\u200b/g, "").trim()) {
        return ref.id;
    }
};

// 新入口同时绑定段落和目标，复制后的块不能继承原页面的移动或删除行为。
// 旧版只认同秒创建的子页或同秒生成的至少三个不同子页入口，重复候选不参与页面操作。
export const pageBlocks = (editor: ParentNode, children: ReadonlySet<string>) => {
    const pages = new Map<string, HTMLElement>();
    const candidates: {id: string, block: HTMLElement, time?: string}[] = [];
    const groups = new Map<string, Set<string>>();
    for (const ref of editor.querySelectorAll<HTMLElement>('span[data-type="block-ref"][data-subtype="d"]')) {
        const content = ref.parentElement;
        const block = content.parentElement;
        if (block?.dataset.type !== "NodeParagraph" || content !== block.firstElementChild ||
            content.querySelector(":scope > :not(wbr):not([data-type=block-ref])") ||
            content.querySelectorAll(":scope > [data-type=block-ref]").length !== 1 ||
            block.closest(".protyle-wysiwyg__embed, [data-type=NodeBlockQueryEmbed]")) continue;
        const id = standaloneChildID(children, ref.dataset, content.textContent, ref.textContent);
        if (!id) continue;
        const blockID = block.dataset.nodeId;
        const marker = block.getAttribute("custom-sy-child-page");
        if (marker !== null) {
            if (marker === blockID + ":" + id) {
                pages.set(id, block);
                candidates.push({id, block});
            }
            continue;
        }
        if (!blockID || block.parentElement?.closest("[data-node-id][data-type^=Node]:not([data-type=NodeDocument])")) continue;
        const time = blockID.slice(0, 14);
        if (!groups.has(time)) groups.set(time, new Set());
        groups.get(time).add(id);
        candidates.push({id, block, time});
    }
    const ambiguous = new Set<string>();
    const inferred = new Map<string, HTMLElement>();
    for (const {id, block, time} of candidates) {
        if (!time || pages.has(id) || (id.slice(0, 14) !== time && groups.get(time).size < 3)) continue;
        if (inferred.has(id)) ambiguous.add(id);
        inferred.set(id, block);
    }
    const ordered = new Map<string, HTMLElement>();
    for (const {id, block} of candidates) {
        if (!ambiguous.has(id) && (pages.get(id) || inferred.get(id)) === block) ordered.set(id, block);
    }
    return ordered;
};

// 从上到下填回原有页面位置。相邻页面的锚点必须使用前一个位置的新块 ID。
export const pageOrderMoves = (slots: {id: string, parentID: string, previousID?: string}[], order: string[]) => {
    const positions = new Map(slots.map((slot, i) => [slot.id, order[i]]));
    if (positions.size !== order.length || new Set(order).size !== order.length ||
        order.some(id => !positions.has(id))) return [];
    return slots.flatMap(({id, parentID, previousID}, i) => id === order[i] ? [] : [{
        action: "move" as const, id: order[i], parentID, previousID: positions.get(previousID) || previousID,
    }]);
};

// 只交换已有正文占位的子文档，未插入正文的旧页面保留原目录位置。
export const pageOrderPaths = (files: {id: string, path: string}[], order: Iterable<string>) => {
    const paths = new Map(files.map(file => [file.id, file.path]));
    const pages = new Set(Array.from(order).filter(id => paths.has(id)));
    const ids = [...pages];
    let index = 0;
    const sorted = files.map(file => pages.has(file.id) ? paths.get(ids[index++]) : file.path);
    return sorted.some((path, i) => path !== files[i].path) ? sorted : [];
};

export const childDeletePaths = (parent: string, files: (Child & {path: string})[], selection?: ReadonlySet<string>) => {
    if (!parent?.endsWith(".sy")) return [];
    const paths = [];
    for (const file of files) {
        if (!file || file.id.includes("/")) return [];
        if (selection && !selection.has(file.id)) continue;
        if (file.specTooNew || file.path !== parent.slice(0, -3) + "/" + file.id + ".sy") return [];
        paths.push(file.path);
    }
    return selection && paths.length !== selection.size ? [] : paths;
};

export const affectsChildDocs = (parentID: string, children: Set<string>, {cmd, data}: Pick<IWebSocketData, "cmd" | "data">) => {
    const direct = (path?: string) => path?.split("/").at(-2) === parentID;
    const nested = (path?: string) => children.has(path?.split("/").at(-2));
    const moved = (move: {fromPath: string, newPath: string}) => direct(move.fromPath) || direct(move.newPath) ||
        nested(move.fromPath) || nested(move.newPath);
    switch (cmd) {
        case "docPageChanged":
            return children.has(data);
        case "create":
            return direct(data.path) || nested(data.path);
        case "rename":
            return direct(data.path);
        case "moveDoc":
            return moved(data);
        case "moveDocs":
            return data.moves.some(moved);
        case "removeDoc":
            return children.has(data.parentID) || data.ids.some((id: string) => children.has(id));
        case "reloadFiletree":
            return true;
        default:
            return false;
    }
};

type ChildFile = Pick<IFile, "id" | "name" | "titleEmpty" | "specTooNew" | "isDatabase" | "hasContent"> & {subFileCount?: number};
type ChildRange = Pick<IDocTreeRange, "total" | "revision" | "stale"> & {files: ChildFile[]};

export const listChildDocs = async (read: (offset: number, revision?: string) => Promise<ChildRange>, current: () => boolean) => {
    // 目录在分段读取时发生变化，需要从头读取，避免拼接不同版本的列表。
    for (let attempt = 0; attempt < 3; attempt++) {
        const files: ChildRange["files"] = [];
        let revision: string;
        while (true) {
            const page = await read(files.length, revision);
            if (!current()) return;
            if (page.stale) break;
            if (!page.files?.length) return files;
            files.push(...page.files);
            if (files.length >= page.total) return files;
            revision = page.revision;
        }
    }
};
