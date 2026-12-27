import {deleteChildDocs} from "../../editor/deleteFile";
import {toggleMenu} from "../../menus/menuToggle";
import {isMobile} from "../../util/functions";
import {childSelection} from "./childDocs";
import {appendPageBlocks} from "./pageReference";

export const bindChildSelection = (list: HTMLElement, rows: HTMLButtonElement[], files: Pick<IFile, "id" | "specTooNew">[],
                                   notebook: string, path: string, parent: string, open: (id: string) => void) => {
    const lang = window.siyuan.languages;
    const mobile = isMobile();
    const scroller = list.closest<HTMLElement>(".protyle-content");
    const current = () => rows[0].isConnected && list.contains(rows[0]);

    let selected = new Set<string>();
    let anchor = -1;
    const paint = (next: Set<string>) => {
        selected = next;
        if (selected.size && !window.getSelection()?.isCollapsed) {
            window.getSelection()?.removeAllRanges();
        }
        rows.forEach((row, i) => {
            const active = selected.has(files[i].id);
            row.classList.toggle("b3-list-item--focus", active);
            row.setAttribute("aria-pressed", String(active));
        });
    };
    const selectAll = () => {
        anchor = 0;
        paint(childSelection(files, selected, 0, rows.length - 1, false));
    };
    const deleteSelected = () => {
        if (selected.size && current()) void deleteChildDocs(notebook, path, parent, selected);
    };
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
        const line = document.createElement("div");
        line.className = "protyle-children__line";
        const handle = document.createElement("button");
        handle.type = "button";
        handle.className = "block__icon protyle-children__handle";
        handle.disabled = row.disabled;
        handle.setAttribute("aria-label", lang.more);
        handle.innerHTML = `<svg aria-hidden="true"><use xlink:href="#${mobile ? "iconMore" : "iconDrag"}"></use></svg>`;
        row.replaceWith(line);
        line.append(handle, row);
        row.onclick = event => {
            event.stopPropagation();
            if (dragged && event.detail) return;
            const toggle = event.ctrlKey || event.metaKey;
            if (mobile || (!toggle && !event.shiftKey && (event.target !== row || !event.detail))) {
                open(files[i].id);
                return;
            }
            if (!event.shiftKey || anchor < 0) anchor = i;
            paint(childSelection(files, selected, anchor, i, toggle));
        };
        const showMenu = (event: MouseEvent) => {
            event.preventDefault();
            event.stopPropagation();
            row.focus({preventScroll: true});
            if (!selected.has(files[i].id)) {
                anchor = i;
                paint(new Set([files[i].id]));
            }
            const rect = handle.getBoundingClientRect();
            const left = rect.left > 240;
            toggleMenu({
                target: handle,
                toggle: false,
                build: menu => {
                    if (!window.siyuan.config.readonly) {
                        menu.addItem({label: lang.insertToCurrentDoc, icon: "iconFileText", click: async () => {
                            if (!current() || window.siyuan.config.readonly) return;
                            const pages = new Map<string, string>();
                            files.forEach((file, index) => {
                                if (selected.has(file.id)) pages.set(file.id, rows[index].title);
                            });
                            await appendPageBlocks(path, pages);
                        }});
                    }
                    if (!mobile) {
                        menu.addItem({label: lang.selectAll, icon: "iconSelectAll", accelerator: "Ctrl+A", click: selectAll});
                    }
                    if (!window.siyuan.config.readonly) {
                        menu.addItem({label: lang.delete, icon: "iconTrashcan", accelerator: mobile ? undefined : "Del", click: deleteSelected});
                        menu.addItem({type: "separator"});
                        menu.addItem({label: lang.deleteAllSubDocs, icon: "iconTrashcan", click: () => {
                            if (current()) void deleteChildDocs(notebook, path, parent);
                        }});
                    }
                },
                show: menu => mobile ? menu.fullscreen("bottom") : menu.popup({x: left ? rect.left - 6 : rect.right + 6, y: rect.top, isLeft: left}),
            });
        };

        handle.onclick = showMenu;
        line.oncontextmenu = showMenu;
        row.onpointerdown = down => {
            dragged = false;
            if (down.button !== 0 || down.pointerType !== "mouse") return;
            const previous = selected;
            (down.target as Element).setPointerCapture(down.pointerId);
            let frame = 0;
            let y = down.clientY;
            let last = -1;
            const extend = () => {
                const {top, bottom} = scroller.getBoundingClientRect();
                const scroll = y < top + 12 ? -12 : y > bottom - 12 ? 12 : 0;
                const before = scroller.scrollTop;
                if (scroll) scroller.scrollTop += scroll;
                const first = rows[0].getBoundingClientRect();
                const step = rows.length > 1 ? rows[1].getBoundingClientRect().top - first.top : first.height;
                const index = Math.max(0, Math.min(rows.length - 1, Math.round((y - first.top - first.height / 2) / step)));
                if (index !== last) {
                    last = index;
                    anchor = i;
                    paint(childSelection(files, previous, i, index, down.ctrlKey || down.metaKey));
                }
                if (before !== scroller.scrollTop && row.isConnected) frame = requestAnimationFrame(extend);
            };
            row.onpointermove = event => {
                if (!dragged && Math.abs(event.clientY - down.clientY) < 5) return;
                dragged = true;
                y = event.clientY;
                cancelAnimationFrame(frame);
                extend();
            };
            row.onlostpointercapture = () => {
                cancelAnimationFrame(frame);
                row.onpointermove = null;
            };
        };
    });
};
