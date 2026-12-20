import type {IDocTreeRange} from "../../layout/dock/docTree/types";

type Child = Pick<IFile, "id" | "specTooNew">;

export const childSelection = (files: Child[], previous: Set<string>, start: number, end: number, toggle: boolean) => {
    const result = toggle ? new Set(previous) : new Set<string>();
    for (let i = Math.min(start, end); i <= Math.max(start, end); i++) {
        const file = files[i];
        if (!file || file.specTooNew) continue;
        if (result.has(file.id)) result.delete(file.id);
        else result.add(file.id);
    }
    return result;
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
    const moved = (move: {fromPath: string, newPath: string}) => direct(move.fromPath) || direct(move.newPath);
    switch (cmd) {
        case "create":
        case "rename":
            return direct(data.path);
        case "moveDoc":
            return moved(data);
        case "moveDocs":
            return data.moves.some(moved);
        case "removeDoc":
            return data.ids.some((id: string) => children.has(id));
        case "reloadFiletree":
            return true;
        default:
            return false;
    }
};

type ChildRange = Pick<IDocTreeRange, "total" | "revision" | "stale"> & {files: Pick<IFile, "id" | "name" | "titleEmpty" | "specTooNew">[]};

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
