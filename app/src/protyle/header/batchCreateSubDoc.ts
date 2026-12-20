import {Dialog} from "../../dialog";
import {showMessage} from "../../dialog/message";
import {normalizeDocumentTitle} from "../../editor/rename";
import {documentCreateRequest} from "../../util/documentCreate";
import {escapeAttr, escapeHtml} from "../../util/escape";
import {fetchSyncPost} from "../../util/fetch";
import {getDocDisplayName} from "../../util/pathName";
import {
    BATCH_CREATE_SUB_DOC_LIMIT,
    createSubDocBatch,
    isSubDocBatchWithinLimit,
    planSubDocNames,
} from "./batchCreateSubDocCore";

const normalizeName = (name: string) => normalizeDocumentTitle(name.trim());

const getExistingChildNames = async (protyle: IProtyle) => {
    const response = await fetchSyncPost("/api/filetree/listDocsByPath", {
        notebook: protyle.notebookId,
        path: protyle.path,
    });
    if (response.code !== 0) {
        throw new Error(response.msg || window.siyuan.languages.confirmActionFailed);
    }
    const names = new Set<string>();
    (response.data?.files || []).forEach((file) => {
        if (file) {
            names.add(normalizeName(getDocDisplayName(file.name, file.titleEmpty)));
        }
    });
    return names;
};

export const openBatchCreateSubDocDialog = async (protyle: IProtyle) => {
    if (window.siyuan.config.readonly || !protyle.notebookId || !protyle.block?.rootID ||
        !protyle.path?.endsWith(`/${protyle.block.rootID}.sy`)) {
        return;
    }
    const lang = window.siyuan.languages;
    let existingNames: Set<string>;
    try {
        existingNames = await getExistingChildNames(protyle);
    } catch (error) {
        showMessage(escapeHtml(error instanceof Error && error.message ? error.message : lang.confirmActionFailed),
            6000, "error");
        return;
    }
    let creating = false;
    const dialog = new Dialog({
        title: escapeHtml(lang.batchCreateSubDoc),
        content: `<div class="b3-dialog__content">
    <div class="b3-label__text">${escapeHtml(lang.batchCreateSubDocTip)}</div>
    <div class="fn__hr"></div>
    <textarea id="batchCreateSubDocNames" class="b3-text-field fn__block" rows="8" spellcheck="false" placeholder="${escapeAttr(lang.batchCreateSubDocPlaceholder)}" style="height: 168px; resize: vertical;"></textarea>
    <div id="batchCreateSubDocStatus" class="b3-label__text" aria-live="polite"></div>
</div>
<div class="b3-dialog__action">
    <button type="button" class="b3-button b3-button--cancel" data-action="cancel">${escapeHtml(lang.cancel)}</button>
    <div class="fn__space"></div>
    <button type="button" class="b3-button b3-button--text" data-action="confirm" disabled>${escapeHtml(lang.confirm)}</button>
</div>`,
        width: "min(560px, 92vw)",
        beforeClose: () => !creating,
    });
    const inputElement = dialog.element.querySelector<HTMLTextAreaElement>("#batchCreateSubDocNames");
    const statusElement = dialog.element.querySelector<HTMLElement>("#batchCreateSubDocStatus");
    const cancelButton = dialog.element.querySelector<HTMLButtonElement>('[data-action="cancel"]');
    const confirmButton = dialog.element.querySelector<HTMLButtonElement>('[data-action="confirm"]');
    const update = () => {
        if (creating) {
            return;
        }
        const plan = planSubDocNames(inputElement.value, existingNames, normalizeName);
        if (!inputElement.value.trim()) {
            confirmButton.disabled = true;
            statusElement.textContent = "";
            statusElement.classList.remove("ft__error");
            return;
        }
        const withinLimit = isSubDocBatchWithinLimit(plan.names.length);
        confirmButton.disabled = plan.names.length === 0 || !withinLimit;
        statusElement.classList.toggle("ft__error", !withinLimit);
        statusElement.textContent = withinLimit ?
            lang.batchCreateSubDocCount
                .replace("${x}", String(plan.names.length))
                .replace("${y}", String(plan.skipped)) :
            lang.batchCreateSubDocLimit
                .replace("${x}", String(BATCH_CREATE_SUB_DOC_LIMIT))
                .replace("${y}", String(plan.names.length));
    };
    inputElement.addEventListener("input", update);
    inputElement.addEventListener("keydown", (event) => {
        if (event.key === "Enter" && (event.ctrlKey || event.metaKey) && !event.isComposing) {
            event.preventDefault();
            confirmButton.click();
        }
    });
    cancelButton.addEventListener("click", () => {
        if (!creating) {
            dialog.destroy();
        }
    });
    confirmButton.addEventListener("click", async () => {
        if (creating) {
            return;
        }
        const plan = planSubDocNames(inputElement.value, existingNames, normalizeName);
        if (!plan.names.length || !isSubDocBatchWithinLimit(plan.names.length)) {
            return;
        }
        creating = true;
        inputElement.disabled = true;
        cancelButton.disabled = true;
        confirmButton.disabled = true;
        let current = 0;
        const result = await createSubDocBatch(plan.names, (name) => {
            current++;
            statusElement.textContent = lang.batchCreateSubDocProgress
                .replace("${x}", String(current))
                .replace("${y}", String(plan.names.length));
            return fetchSyncPost("/api/filetree/createDocByParent", {
                ...documentCreateRequest(protyle.notebookId, protyle.path, Lute.NewNodeID(), name),
                listDocTree: true,
            });
        }, lang.confirmActionFailed);
        result.created.forEach(name => existingNames.add(name));
        creating = false;
        inputElement.disabled = false;
        cancelButton.disabled = false;
        protyle.title?.refreshChildren();
        if (result.failure) {
            update();
            showMessage(`${escapeHtml(result.failure.name)}：${escapeHtml(result.failure.message)}`, 8000, "error");
            return;
        }
        dialog.destroy();
        showMessage(lang.batchCreateSubDocResult
            .replace("${x}", String(result.created.length))
            .replace("${y}", String(plan.skipped)), 6000, "info");
    });
    update();
    inputElement.focus();
};
