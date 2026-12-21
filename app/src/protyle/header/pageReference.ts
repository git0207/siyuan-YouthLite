export const pageReference = (id: string, title: string) => {
    const link = document.createElement("span");
    link.dataset.type = "block-ref";
    link.dataset.id = id;
    link.dataset.subtype = "d";
    link.textContent = title.trim().substring(0, window.siyuan.config.editor.blockRefDynamicAnchorTextMaxLen) ||
        window.siyuan.languages._kernel[16];
    return link;
};
