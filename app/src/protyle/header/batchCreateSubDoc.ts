import {Dialog} from "../../dialog";
import {appendPageBlocks} from "./pageReference";
import {showMessage} from "../../dialog/message";
import {normalizeDocumentTitle} from "../../editor/rename";
import {createdDocumentID, documentCreateRequest} from "../../util/documentCreate";
import {escapeAttr, escapeHtml} from "../../util/escape";
import {fetchSyncPost} from "../../util/fetch";
import {getDocDisplayName} from "../../util/pathName";
import {
    BATCH_CREATE_SUB_DOC_LIMIT,
    createSubDocBatch,
    isSubDocBatchWithinLimit,
    planSubDocNames,
} from "./batchCreateSubDocCore";
import {dateGroups, planDates} from "./dateSubDocs";

const normalizeName = (name: string) => normalizeDocumentTitle(name.trim());

const listChildren = async (notebook: string, path: string) => {
    const response = await fetchSyncPost("/api/filetree/listDocsByPath", {
        notebook, path, maxListCount: 0, showHidden: true,
    });
    if (response.code !== 0) {
        throw new Error(response.msg || window.siyuan.languages.confirmActionFailed);
    }
    const names = new Map<string, string>();
    (response.data?.files || []).forEach((file) => {
        if (file?.id) {
            names.set(normalizeName(getDocDisplayName(file.name, file.titleEmpty)), path.slice(0, -3) + "/" + file.id + ".sy");
        }
    });
    return names;
};

export const openBatchCreateSubDocDialog = async (protyle: IProtyle) => {
    if (window.siyuan.config.readonly || window.siyuan.isPublish || !protyle.notebookId || !protyle.block?.rootID ||
        !protyle.path?.endsWith(`/${protyle.block.rootID}.sy`)) {
        return;
    }
    const lang = window.siyuan.languages;
    const {notebookId, path} = protyle;
    const list = (parent: string) => listChildren(notebookId, parent);
    let children: Map<string, string>;
    try {
        children = await list(path);
    } catch (error) {
        showMessage(escapeHtml(error instanceof Error && error.message ? error.message : lang.confirmActionFailed),
            6000, "error");
        return;
    }
    const now = new Date();
    const today = new Date(now.getTime() - now.getTimezoneOffset() * 60000).toISOString().slice(0, 10);
    let creating = false;
    const dialog = new Dialog({
        title: escapeHtml(lang.batchCreateSubDoc),
        content: `<div class="b3-dialog__content">
    <select class="b3-select fn__block" id="batchMode" aria-label="${escapeAttr(lang.batchCreateSubDoc)}">
        <option value="names">${escapeHtml(lang.batchNames)}</option>
        <option value="range">${escapeHtml(lang.batchRange)}</option>
        <option value="month">${escapeHtml(lang.batchMonth)}</option>
        <option value="year">${escapeHtml(lang.batchYear)}</option>
    </select>
    <div class="fn__hr"></div>
    <div id="batchNames">
    <div class="b3-label__text">${escapeHtml(lang.batchCreateSubDocTip)}</div>
    <div class="fn__hr"></div>
    <textarea id="batchCreateSubDocNames" class="b3-text-field fn__block" rows="8" spellcheck="false" placeholder="${escapeAttr(lang.batchCreateSubDocPlaceholder)}" style="height: 168px; resize: vertical;"></textarea>
    </div>
    <div id="batchDates" hidden>
        <div id="batchRange">
            <label>${escapeHtml(lang.startDate)} <input type="date" class="b3-text-field" value="${today}" id="batchStart"></label>
            <label>${escapeHtml(lang.endDate)} <input type="date" class="b3-text-field" value="${today}" id="batchEnd"></label>
        </div>
        <label hidden>${escapeHtml(lang.month)} <input type="month" class="b3-text-field" value="${today.slice(0, 7)}" id="batchMonth"></label>
        <label hidden>${escapeHtml(lang.year)} <input type="number" class="b3-text-field" min="1000" max="9999" value="${today.slice(0, 4)}" id="batchYear"></label>
        <div class="fn__hr"></div>
        <label>${escapeHtml(lang.configGroupFormat)}
            <select class="b3-select" id="batchFormat">
                <option>YYYY.MM.DD</option>
                <option>YYYY-MM-DD</option>
                <option>YYYYMMDD</option>
                <option>YYYY年MM月DD日</option>
            </select>
        </label>
        <div class="fn__hr"></div>
        <textarea readonly rows="8" class="b3-text-field fn__block" id="batchPreview" aria-label="${escapeAttr(lang.avSubItemsPreview)}" style="height: 168px;"></textarea>
    </div>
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
    const field = (id: string) => dialog.element.querySelector<HTMLInputElement | HTMLSelectElement>("#batch" + id);
    const mode = field("Mode");
    const preview = dialog.element.querySelector<HTMLTextAreaElement>("#batchPreview");
    const dates = dialog.element.querySelector<HTMLElement>("#batchDates");
    const getPlan = async () => {
        if (mode.value === "names") {
            const {names, skipped} = planSubDocNames(inputElement.value, new Set(children.keys()), normalizeName);
            return {count: names.length, skipped, groups: [{month: "", path: "", days: names}]};
        }
        const start = field(mode.value === "year" ? "Year" : mode.value === "month" ? "Month" : "Start").value;
        const groups = dateGroups(mode.value, start, field("End").value, field("Format").value);
        return planDates(groups, children, list);
    };
    let revision = 0;
    let plan: Awaited<ReturnType<typeof getPlan>>;
    const update = async () => {
        if (creating) {
            return;
        }
        const current = ++revision;
        const names = mode.value === "names";
        dialog.element.querySelector<HTMLElement>("#batchNames").hidden = !names;
        dates.hidden = names;
        dialog.element.querySelector<HTMLElement>("#batchRange").hidden = mode.value !== "range";
        field("Month").parentElement.hidden = mode.value !== "month";
        field("Year").parentElement.hidden = mode.value !== "year";
        confirmButton.disabled = true;
        preview.value = "";
        statusElement.textContent = lang.loading;
        statusElement.classList.remove("ft__error");
        try {
            const next = await getPlan();
            if (current !== revision) {
                return;
            }
            plan = next;
        } catch (error) {
            if (current === revision) {
                statusElement.textContent = error instanceof Error ? error.message : lang.confirmActionFailed;
                statusElement.classList.add("ft__error");
            }
            return;
        }
        if (names && !inputElement.value.trim()) {
            statusElement.textContent = "";
            return;
        }
        if (!plan.groups.length || (names && !isSubDocBatchWithinLimit(plan.count))) {
            statusElement.classList.add("ft__error");
            statusElement.textContent = names ? lang.batchCreateSubDocLimit
                .replace("${x}", String(BATCH_CREATE_SUB_DOC_LIMIT))
                .replace("${y}", String(plan.count)) : lang.batchInvalidRange;
            return;
        }
        if (!names) {
            preview.value = plan.groups.flatMap(group => group.month ?
                [group.month + "/", ...group.days.map(day => "    " + day)] : group.days).join("\n");
        }
        confirmButton.disabled = !plan.count;
        statusElement.textContent = lang.batchCreateSubDocCount
            .replace("${x}", String(plan.count))
            .replace("${y}", String(plan.skipped));
    };
    mode.addEventListener("change", update);
    dates.addEventListener("input", update);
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
        if (creating || confirmButton.disabled || !plan?.count) {
            return;
        }
        creating = true;
        mode.disabled = inputElement.disabled = cancelButton.disabled = confirmButton.disabled = true;
        dates.inert = true;
        let current = 0;
        const pages = new Map<string, Map<string, string>>();
        const create = async (parent: string, name: string) => {
            statusElement.textContent = lang.batchCreateSubDocProgress
                .replace("${x}", String(++current))
                .replace("${y}", String(plan.count));
            const response = await fetchSyncPost("/api/filetree/createDocByParent", {
                ...documentCreateRequest(notebookId, parent, Lute.NewNodeID(), name),
                listDocTree: true,
            });
            const id = createdDocumentID(response.data);
            if (id) {
                if (!pages.has(parent)) pages.set(parent, new Map());
                pages.get(parent).set(id, name);
            }
            return response;
        };
        const writePages = async () => {
            for (const [parent, children] of pages) {
                await appendPageBlocks(parent, children);
            }
            pages.clear();
        };
        try {
            for (const group of plan.groups) {
                let parent = group.path || path;
                if (group.month && !group.path) {
                    const response = await create(path, group.month);
                    const id = createdDocumentID(response.data);
                    if (response.code !== 0 || !id) {
                        throw new Error(response.msg || lang.confirmActionFailed);
                    }
                    parent = path.slice(0, -3) + "/" + id + ".sy";
                }
                const result = await createSubDocBatch(group.days, name => create(parent, name), lang.confirmActionFailed);
                if (result.failure) {
                    throw new Error(result.failure.name + "： " + result.failure.message);
                }
            }
            await writePages();
            creating = false;
            dialog.destroy();
            showMessage(lang.batchCreateSubDocResult
                .replace("${x}", String(plan.count))
                .replace("${y}", String(plan.skipped)), 6000, "info");
        } catch (error) {
            await writePages();
            showMessage(escapeHtml(error instanceof Error ? error.message : lang.confirmActionFailed), 8000, "error");
            try {
                children = await list(path);
                creating = false;
                await update();
            } catch {
                creating = false;
                dialog.destroy();
            }
        } finally {
            creating = false;
            mode.disabled = inputElement.disabled = cancelButton.disabled = false;
            dates.inert = false;
            protyle.title?.refreshChildren();
        }
    });
    update();
    inputElement.focus();
};
