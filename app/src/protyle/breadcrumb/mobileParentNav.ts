import {getParentDocumentID} from "../util/parentDocument";

type MobileBreadcrumbProtyle = Partial<Pick<IProtyle, "lite" | "notebookId" | "path" | "block" | "options">>;

export const resolveMobileParentDocID = (protyle?: MobileBreadcrumbProtyle) => {
    if (!protyle || protyle.lite || protyle.options?.history?.snapshot || protyle.options?.backlinkData) {
        return undefined;
    }
    if (!protyle.path || !protyle.notebookId || !protyle.block?.rootID) {
        return undefined;
    }
    return getParentDocumentID({
        path: protyle.path,
        notebookID: protyle.notebookId,
        rootID: protyle.block.rootID,
        boxDocEnabled: false,
    });
};

export const canCreateMobileSubDoc = (
    protyle?: MobileBreadcrumbProtyle,
    readonly = false,
    isPublish = false,
) => {
    if (!protyle || protyle.lite || readonly || isPublish) {
        return false;
    }
    if (!protyle.options?.render?.title || protyle.options?.history?.snapshot || protyle.options?.backlinkData) {
        return false;
    }
    const rootID = protyle.block?.rootID;
    return Boolean(protyle.notebookId && rootID && protyle.path?.endsWith(`/${rootID}.sy`));
};

export const formatParentButtonLabel = (title?: string) => {
    const trimmed = (title || "").trim();
    return trimmed || "上级";
};
