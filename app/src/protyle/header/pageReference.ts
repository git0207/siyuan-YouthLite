import {showMessage} from "../../dialog/message";
import {documentParentID} from "../../util/documentCreate";
import {fetchSyncPost} from "../../util/fetch";

export const pageReference = (id: string, title: string) => {
    const link = document.createElement("span");
    link.dataset.type = "block-ref";
    link.dataset.id = id;
    link.dataset.subtype = "d";
    link.textContent = title.trim().substring(0, window.siyuan.config.editor.blockRefDynamicAnchorTextMaxLen) ||
        window.siyuan.languages._kernel[16];
    return link;
};

// 按父文档合并写入，全年创建时每个月的日期只需一次正文事务。
export const appendPageBlocks = async (path: string, children: Map<string, string>) => {
    const parentID = documentParentID(path);
    if (!parentID || !children.size) return;
    try {
        const data = Array.from(children, ([id, name]) =>
            `<div data-node-id="${Lute.NewNodeID()}" data-type="NodeParagraph" class="p"><div contenteditable="true">${pageReference(id, name).outerHTML}</div><div class="protyle-attr" contenteditable="false"></div></div>`).join("");
        const response = await fetchSyncPost("/api/block/appendBlock", {dataType: "dom", parentID, data});
        if (response.code === 0) return;
    } catch (error) {
        console.error(error);
    }
    showMessage(window.siyuan.languages.childPageCreatedWithoutLink, 8000, "error");
};
