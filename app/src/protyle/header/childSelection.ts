import {deleteChildDocs} from "../../editor/deleteFile";
import {toggleMenu} from "../../menus/menuToggle";
import {childSelection} from "./childDocs";

export const bindChildSelection = (list: HTMLElement, rows: HTMLButtonElement[], files: Pick<IFile, "id" | "specTooNew">[],
                                   notebook: string, path: string, parent: string, open: (id: string) => void) => {
    const lang = window.siyuan.languages;
    const actions = document.createElement("div");
    actions.className = "protyle-children__actions";
    const all = document.createElement("button");
    all.type = "button";
    all.className = "b3-button b3-button--text";
    all.textContent = lang.selectAll;
    const remove = all.cloneNode(false) as HTMLButtonElement;
    actions.append(all);
    if (!window.siyuan.config.readonly) actions.append(remove);
    list.prepend(actions);

    let selected = new Set<string>();
    let anchor = -1;
    const paint = (next: Set<string>) => {
        selected = next;
        rows.forEach((row, i) => {
            const active = selected.has(files[i].id);
            row.classList.toggle("b3-list-item--focus", active);
            row.setAttribute("aria-pressed", String(active));
        });
        remove.disabled = !selected.size;
        remove.textContent = selected.size ? `${lang.delete} (${selected.size})` : lang.delete;
    };
    const selectAll = () => {
        anchor = 0;
        paint(childSelection(files, selected, 0, rows.length - 1, false));
    };
    const deleteSelected = () => {
        if (selected.size && actions.isConnected) void deleteChildDocs(notebook, path, parent, selected);
    };
    all.onclick = selectAll;
    remove.onclick = deleteSelected;
    paint(selected);

    list.onkeydown = event => {
        if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "a") {
            selectAll();
        } else if (event.key === "Delete") {
            if (!event.repeat) deleteSelected();
        } else if (event.key === "Escape") {
            anchor = -1;
            paint(new Set());
        } else {
            return;
        }
        event.stopPropagation();
        event.preventDefault();
    };

    let dragged = false;
    rows.forEach((row, i) => {
        row.onclick = event => {
            event.stopPropagation();
            if (dragged && event.detail) return;
            const toggle = event.ctrlKey || event.metaKey;
            if (!toggle && !event.shiftKey && (event.target !== row || !event.detail)) {
                open(files[i].id);
                return;
            }
            if (!event.shiftKey || anchor < 0) anchor = i;
            paint(childSelection(files, selected, anchor, i, toggle));
        };
        row.oncontextmenu = event => {
            event.preventDefault();
            event.stopPropagation();
            if (!selected.has(files[i].id)) {
                anchor = i;
                paint(new Set([files[i].id]));
            }
            toggleMenu({
                target: row,
                toggle: false,
                build: menu => {
                    menu.addItem({label: lang.selectAll, accelerator: "Ctrl+A", click: selectAll});
                    if (!window.siyuan.config.readonly) {
                        menu.addItem({label: remove.textContent, icon: "iconTrashcan", accelerator: "Delete", click: deleteSelected});
                        menu.addItem({type: "separator"});
                        menu.addItem({label: lang.deleteAllSubDocs, icon: "iconTrashcan", click: () => {
                            if (actions.isConnected) void deleteChildDocs(notebook, path, parent);
                        }});
                    }
                },
                show: menu => menu.popup({x: event.clientX, y: event.clientY}),
            });
        };

        row.onpointerdown = down => {
            dragged = false;
            if (down.button !== 0 || down.pointerType !== "mouse") return;
            const previous = selected;
            (down.target as Element).setPointerCapture(down.pointerId);
            const box = document.createElement("div");
            box.className = "protyle-children__selection";
            let frame = 0;
            let x = down.clientX;
            let y = down.clientY;
            const startY = down.clientY + list.scrollTop;
            let last = -1;
            const extend = () => {
                const top = actions.getBoundingClientRect().bottom;
                const bottom = list.getBoundingClientRect().bottom;
                const scroll = y < top ? -12 : y >= bottom ? 12 : 0;
                if (scroll) list.scrollTop += scroll;
                const origin = Math.max(top, Math.min(bottom, startY - list.scrollTop));
                const end = Math.max(top, Math.min(bottom - 1, y));
                box.style.left = Math.min(down.clientX, x) + "px";
                box.style.top = Math.min(origin, end) + "px";
                box.style.width = Math.abs(down.clientX - x) + "px";
                box.style.height = Math.abs(origin - end) + "px";
                const first = rows[0].getBoundingClientRect();
                const index = Math.max(0, Math.min(rows.length - 1,
                    Math.floor((end - first.top) / first.height)));
                if (index !== last) {
                    last = index;
                    anchor = i;
                    paint(childSelection(files, previous, i, index, down.ctrlKey || down.metaKey));
                }
                if (scroll && row.isConnected) frame = requestAnimationFrame(extend);
            };
            row.onpointermove = event => {
                if (!dragged && Math.abs(event.clientY - down.clientY) < 5) return;
                if (!dragged) list.append(box);
                dragged = true;
                x = event.clientX;
                y = event.clientY;
                cancelAnimationFrame(frame);
                extend();
            };
            row.onlostpointercapture = () => {
                cancelAnimationFrame(frame);
                box.remove();
                row.onpointermove = null;
            };
        };
    });
};
