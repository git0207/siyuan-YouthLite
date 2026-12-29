import type {BlockQueryRequestInput} from "../types/api";
import {fetchPost, fetchSyncPost} from "../util/fetch";
import {getDisplayName, getNotebookName, isEncryptedBox} from "../util/pathName";
import {confirmDialog} from "../dialog/confirmDialog";
import {escapeHtml, escapeHtmlTextAndAttr} from "../util/escape";
import {Constants} from "../constants";
import {checkBlockRef, getBlockRefWarningHTML} from "../util/checkBlockRef";
import {getDocTreeDeleteItems} from "../menus/navigationSelection";
import {getDocTreeItem} from "../layout/dock/docTree/rowData";
import {childDeletePaths} from "../protyle/header/childDocs";
import {removePageLinks} from "../protyle/header/pageMove";
import {showMessage} from "../dialog/message";

export const deleteChildDocs = async (notebook: string, path: string, parent: string, selected?: ReadonlySet<string>,
                                      stillCurrent?: () => boolean): Promise<boolean> => {
    if (window.siyuan.config.readonly || !path?.endsWith(".sy") || selected?.size === 0) return false;
    const lang = window.siyuan.languages;
    const list = () => fetchSyncPost("/api/filetree/listDocsByPath", {
        notebook, path, maxListCount: 0, showHidden: true,
    });
    const response = await list();
    if (response.code !== 0) return false;
    const files = response.data.files || [];
    const paths = childDeletePaths(path, files, selected);
    if (!paths.length) {
        showMessage(lang.confirmActionFailed, 5000, "error");
        return false;
    }
    const hasRef = await checkBlockRef({scope: "documents", paths});
    if (hasRef === undefined || (stillCurrent && !stillCurrent())) return false;
    const labels = files.filter(file => !selected || selected.has(file.id))
        .map(file => escapeHtml(file.titleEmpty ? lang._kernel[16] : file.name));
    return new Promise<boolean>(resolve => confirmDialog({
        title: escapeHtml(selected ? lang.deleteOpConfirm : lang.deleteAllSubDocs),
        text: `<b>${escapeHtml(parent)}</b><div class="fn__hr"></div>
${lang.confirmRemoveAll.replace("${count}", String(paths.length))}
<div class="fn__hr"></div><div class="ft__smaller" style="max-height: 25vh; overflow: auto;">${labels.join("<br>")}</div>
<div class="fn__hr"></div><div class="ft__smaller ft__on-surface">${lang.rollbackTip.replace("${x}", String(window.siyuan.config.editor.historyRetentionDays))}</div>
${hasRef ? getBlockRefWarningHTML() : ""}`,
        isDelete: true,
        cancel: () => resolve(false),
        confirm: async () => {
            if (stillCurrent) {
                const latest = await list();
                const current = latest.code === 0 ? childDeletePaths(path, latest.data.files || [], selected) : [];
                const expected = new Set(paths);
                if (!stillCurrent() || current.length !== paths.length || current.some(item => !expected.has(item))) {
                    showMessage(lang.confirmActionFailed, 5000, "error");
                    resolve(false);
                    return;
                }
            }
            if (window.siyuan.config.readonly) {
                resolve(false);
                return;
            }
            const result = await fetchSyncPost("/api/filetree/removeDocs", {paths});
            if (result.code === 0 && !stillCurrent) void removePageLinks(paths);
            resolve(result.code === 0);
        },
    }));
};

const afterDocRemoval = (paths: string[]) => (response: IWebSocketData) => {
    if (response.code === 0) void removePageLinks(paths);
};

export const deleteFile = async (notebookId: string, pathString: string) => {
    const hasRef = await checkBlockRef({
        scope: "documents",
        paths: [pathString],
    });
    if (hasRef === undefined) {
        return;
    }
    const docInfoParam: BlockQueryRequestInput = {
        id: getDisplayName(pathString, true, true)
    };
    if (isEncryptedBox(notebookId)) {
        docInfoParam.notebook = notebookId;
    }
    const response = await fetchSyncPost("/api/block/getDocInfo", docInfoParam);
    if (response.code !== 0) {
        return;
    }
    if (window.siyuan.config.fileTree.removeDocWithoutConfirm && !hasRef && !(response.data.subFileCount > 0)) {
        fetchPost("/api/filetree/removeDoc", {
            notebook: notebookId,
            path: pathString
        }, afterDocRemoval([pathString]));
        return;
    }
    const fileName = escapeHtml(response.data.name);
    let tip = `${window.siyuan.languages.confirmDeleteTip.replace("${x}", fileName)}
<div class="fn__hr"></div>
<div class="ft__smaller ft__on-surface">${window.siyuan.languages.rollbackTip.replace("${x}", String(window.siyuan.config.editor.historyRetentionDays))}</div>`;
    if (response.data.subFileCount > 0) {
        tip = `${window.siyuan.languages.andSubFile.replace("${x}", fileName).replace("${y}", String(response.data.subFileCount))}
<div class="fn__hr"></div>
<div class="ft__smaller ft__on-surface">${window.siyuan.languages.rollbackTip.replace("${x}", String(window.siyuan.config.editor.historyRetentionDays))}</div>`;
    }
    if (hasRef) {
        tip += getBlockRefWarningHTML();
    }
    confirmDialog({
        title: window.siyuan.languages.deleteOpConfirm,
        text: tip,
        confirm: () => {
            fetchPost("/api/filetree/removeDoc", {
                notebook: notebookId,
                path: pathString
            }, afterDocRemoval([pathString]));
        },
        isDelete: true,
    });
};

export const deleteNotebooks = async (notebookIds: string[]) => {
    const uniqueNotebookIds = Array.from(new Set(notebookIds));
    const refResults = await Promise.all(uniqueNotebookIds.map((notebook) => checkBlockRef({
        scope: "notebook",
        notebook,
    })));
    if (refResults.some((result) => result === undefined)) {
        return;
    }
    const notebookNames = uniqueNotebookIds.map((notebook) => escapeHtml(getNotebookName(notebook)))
        .join(", ");
    let tip = `${window.siyuan.languages.confirmDeleteTip.replace("${x}", notebookNames)}
<div class="fn__hr"></div>
<div class="ft__smaller ft__on-surface">${window.siyuan.languages.rollbackTip.replace("${x}", String(window.siyuan.config.editor.historyRetentionDays))}</div>`;
    if (refResults.some((result) => result)) {
        tip += getBlockRefWarningHTML();
    }
    confirmDialog({
        title: window.siyuan.languages.deleteOpConfirm,
        text: tip,
        confirm: async () => {
            for (const notebook of uniqueNotebookIds) {
                await fetchPost("/api/notebook/removeNotebook", {notebook});
            }
        },
        isDelete: true,
    });
};

export const deleteFiles = (liElements: Element[]) => deleteDocTreeItems(liElements.flatMap(element => {
    const item = getDocTreeItem(element);
    return item ? [item] : [];
}));

const getDatabaseSubFileWarnings = async (items: readonly {
    id: string, notebookId: string, path: string, kind: string, name: string, file?: {isDatabase?: boolean},
}[]) => {
    const databaseDocs = items.filter(item => item.kind === "document" && item.file?.isDatabase);
    if (!databaseDocs.length) {
        return "";
    }
    const warnings: string[] = [];
    await Promise.all(databaseDocs.map(async (item) => {
        const docInfoParam: BlockQueryRequestInput = {
            id: getDisplayName(item.path, true, true),
        };
        if (isEncryptedBox(item.notebookId)) {
            docInfoParam.notebook = item.notebookId;
        }
        const response = await fetchSyncPost("/api/block/getDocInfo", docInfoParam);
        if (response.code === 0 && response.data.subFileCount > 0) {
            warnings.push(window.siyuan.languages.andSubFile
                .replace("${x}", escapeHtml(response.data.name || item.name))
                .replace("${y}", String(response.data.subFileCount)));
        }
    }));
    if (!warnings.length) {
        return "";
    }
    return `<div class="fn__hr"></div><div class="ft__smaller">${warnings.join("<br>")}</div>`;
};

export const deleteDocTreeItems = async (selected: readonly {
    id: string, notebookId: string, path: string, kind: string, name: string, file?: {isDatabase?: boolean},
}[]) => {
    const items = getDocTreeDeleteItems(selected);
    if (items.some(item => item.kind === "document" && item.id === item.notebookId)) {
        return;
    }
    if (items.length === 1) {
        const itemNotebookId = items[0].notebookId;
        if (itemNotebookId) {
            if (items[0].kind === "document") {
                deleteFile(itemNotebookId, items[0].path);
            } else {
                const isHelpNotebook = Object.values(Constants.HELP_PATH).includes(itemNotebookId);
                if (isHelpNotebook) {
                    fetchPost("/api/notebook/removeNotebook", {
                        notebook: itemNotebookId,
                    });
                    return;
                }
                const hasRef = await checkBlockRef({
                    scope: "notebook",
                    notebook: itemNotebookId,
                });
                if (hasRef === undefined) {
                    return;
                }
                let tip = `${window.siyuan.languages.confirmDeleteTip.replace("${x}", escapeHtmlTextAndAttr(getNotebookName(itemNotebookId)))}
<div class="fn__hr"></div>
<div class="ft__smaller ft__on-surface">${window.siyuan.languages.rollbackTip.replace("${x}", String(window.siyuan.config.editor.historyRetentionDays))}</div>`;
                if (hasRef) {
                    tip += getBlockRefWarningHTML();
                }
                confirmDialog({
                    title: window.siyuan.languages.deleteOpConfirm,
                    text: tip,
                    confirm: () => {
                        fetchPost("/api/notebook/removeNotebook", {
                            notebook: itemNotebookId,
                        });
                    },
                    isDelete: true,
                });
            }
        }
    } else {
        const notebookIds = Array.from(new Set(items.filter(item => item.kind === "notebook").map(item => item.notebookId)));
        const paths = Array.from(new Set(items.filter(item => item.kind === "document").map(item => item.path)));
        if (notebookIds.length > 0 && paths.length === 0) {
            deleteNotebooks(notebookIds);
            return;
        }
        if (paths.length === 0) {
            return;
        }
        if (notebookIds.length > 0) {
            const refResults = await Promise.all([
                checkBlockRef({
                    scope: "documents",
                    paths,
                }),
                ...notebookIds.map((notebook) => checkBlockRef({
                    scope: "notebook",
                    notebook,
                })),
            ]);
            if (refResults.some((result) => result === undefined)) {
                return;
            }
            const itemNames = items.map((item) => {
                if (item.name) {
                    return escapeHtml(item.name);
                }
                if (item.kind === "notebook") {
                    return escapeHtml(getNotebookName(item.notebookId));
                }
                return escapeHtml(getDisplayName(item.path, true, true));
            }).filter(Boolean).join(", ");
            let tip = `${window.siyuan.languages.confirmDeleteTip.replace("${x}", itemNames)}
${await getDatabaseSubFileWarnings(items)}
<div class="fn__hr"></div>
<div class="ft__smaller ft__on-surface">${window.siyuan.languages.rollbackTip.replace("${x}", String(window.siyuan.config.editor.historyRetentionDays))}</div>`;
            if (refResults.some((result) => result)) {
                tip += getBlockRefWarningHTML();
            }
            confirmDialog({
                title: window.siyuan.languages.deleteOpConfirm,
                text: tip,
                confirm: async () => {
                    await fetchPost("/api/filetree/removeDocs", {paths}, afterDocRemoval(paths));
                    for (const notebook of notebookIds) {
                        await fetchPost("/api/notebook/removeNotebook", {notebook});
                    }
                },
                isDelete: true,
            });
            return;
        }
        const hasRef = await checkBlockRef({
            scope: "documents",
            paths,
        });
        if (hasRef === undefined) {
            return;
        }
        let tip = `${window.siyuan.languages.confirmRemoveAll.replace("${count}", String(paths.length))}
${await getDatabaseSubFileWarnings(items)}
<div class="fn__hr"></div>
<div class="ft__smaller ft__on-surface">${window.siyuan.languages.rollbackTip.replace("${x}", String(window.siyuan.config.editor.historyRetentionDays))}</div>`;
        if (hasRef) {
            tip += getBlockRefWarningHTML();
        }
        confirmDialog({
            title: window.siyuan.languages.deleteOpConfirm,
            text: tip,
            confirm: () => {
                fetchPost("/api/filetree/removeDocs", {paths}, afterDocRemoval(paths));
            },
            isDelete: true,
        });
    }
};
