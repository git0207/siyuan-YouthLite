import {Constants} from "../../constants";
import {showMessage} from "../../dialog/message";
import {createdDocumentID, documentCreateRequest} from "../../util/documentCreate";
import {fetchSyncPost} from "../../util/fetch";
import {childPageAttribute, pageReference} from "../header/pageReference";
import {waitForPendingTransactions} from "../util/transactionQueue";
import {updateTransaction} from "../wysiwyg/transaction";

const pending = new WeakSet<Element>();

export const paragraphPageItem = (protyle: IProtyle, block: Element): IMenu | undefined => {
    const {notebookId, path} = protyle;
    const root = protyle.block.rootID;
    const id = block.getAttribute("data-node-id");
    const editable = block.querySelector<HTMLElement>(':scope > [contenteditable="true"]');
    const available = () => !window.siyuan.config.readonly && !protyle.disabled && !protyle.lite &&
        !protyle.options.history?.snapshot && !protyle.options.backlinkData && notebookId && root &&
        path?.endsWith(`/${root}.sy`) && path === protyle.path && notebookId === protyle.notebookId &&
        root === protyle.block.rootID && id && block.getAttribute("data-node-id") === id &&
        block.getAttribute("data-type") === "NodeParagraph" && block.isConnected &&
        protyle.wysiwyg.element.contains(block) && editable && block.contains(editable) &&
        !editable.querySelector(":not(wbr)");
    if (!available()) return;
    const text = editable.textContent;
    const title = text.replaceAll(Constants.ZWSP, "").replace(/[\r\n\t\u2028\u2029]+/g, " ").trim();
    if (!title) return;

    const lang = window.siyuan.languages;
    const unchanged = () => available() && editable.textContent === text;
    return {
        id: "childPage",
        label: lang.childPage,
        icon: "iconFileText",
        click: async () => {
            if (pending.has(block) || !unchanged()) return;
            if (Array.from(title).length > Constants.SIZE_TITLE) {
                showMessage(lang._kernel[106], 5000, "error");
                return;
            }
            pending.add(block);
            try {
                await waitForPendingTransactions(protyle);
                if (!unchanged()) return;
                const result = await fetchSyncPost("/api/filetree/createDocByParent", {
                    ...documentCreateRequest(notebookId, path, Lute.NewNodeID(), title),
                    listDocTree: true,
                });
                const child = createdDocumentID(result.data);
                if (!child) {
                    if (!result.msg) showMessage(lang.confirmActionFailed, 5000, "error");
                    return;
                }
                // 创建期间可能已切换文档或编辑原段落，不能用旧内容覆盖新输入。
                if (!unchanged() || result.code !== 0) {
                    showMessage(lang.childPageCreatedWithoutLink, 8000, "info");
                    return;
                }
                const oldHTML = block.outerHTML;
                block.setAttribute(childPageAttribute, id + ":" + child);
                editable.replaceChildren(pageReference(child, title));
                updateTransaction(protyle, block, oldHTML);
                protyle.title?.refreshChildren();
            } catch {
                showMessage(lang.confirmActionFailed, 5000, "error");
            } finally {
                pending.delete(block);
            }
        },
    };
};
