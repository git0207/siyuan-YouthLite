import {Constants} from "../../../constants";
import {getAVData, setAVData} from "./virtualScroll";
import {finishAVLocate} from "./locate";
import {setReadonlyAVView} from "./readonlyState";
import {
    extractMobileAVSummary,
    renderMobileAVSummaryHTML,
    type MobileAVRenderState,
} from "./mobileSummaryCore";
/// #if MOBILE
import {openMobileFileById} from "../../../mobile/editor";
import {activeBlur} from "../../../mobile/util/keyboardToolbar";
/// #endif

const summaryStates = new WeakMap<HTMLElement, MobileAVRenderState>();

const getSummaryState = (blockElement: HTMLElement): MobileAVRenderState => {
    let state = summaryStates.get(blockElement);
    if (!state) {
        state = {
            expanded: false,
            collapsedGroups: new Set<string>(),
            expandedGroups: new Set<string>(),
        };
        summaryStates.set(blockElement, state);
    }
    return state;
};

const paintSummaryDOM = (blockElement: HTMLElement, data: IAV) => {
    const summary = extractMobileAVSummary(data);
    const state = getSummaryState(blockElement);
    blockElement.dataset.mobileSummary = "true";
    blockElement.classList.add("av--mobile-summary");
    blockElement.setAttribute("data-av-type", data.viewType);
    blockElement.firstElementChild.outerHTML = `<div class="av__container">${renderMobileAVSummaryHTML(summary, state)}<div class="av__cursor" contenteditable="true">${Constants.ZWSP}</div></div>`;
};

export const renderMobileAVSummary = (options: {
    blockElement: HTMLElement;
    protyle: IProtyle;
    data: IAV;
    cb?: (data: IAV) => void;
}) => {
    const {blockElement, protyle, data, cb} = options;
    paintSummaryDOM(blockElement, data);
    setAVData(blockElement, data);
    blockElement.setAttribute("data-render", "true");
    blockElement.style.margin = "";
    finishAVLocate(blockElement, protyle, data);
    cb?.(data);
};

export const handleMobileAVSummaryClick = (
    protyle: IProtyle,
    blockElement: HTMLElement,
    event: MouseEvent & {target: HTMLElement},
    rerender: (element: Element, protyle: IProtyle) => void,
) => {
    const state = getSummaryState(blockElement);
    const cachedData = getAVData(blockElement);

    const viewBtn = event.target.closest<HTMLElement>("[data-mobile-av-view-id]");
    if (viewBtn && blockElement.contains(viewBtn)) {
        const viewID = viewBtn.dataset.mobileAvViewId;
        if (viewID) {
            event.preventDefault();
            event.stopPropagation();
            state.expanded = false;
            state.selectedMonth = undefined;
            state.collapsedGroups = new Set<string>();
            state.expandedGroups = new Set<string>();
            setReadonlyAVView(blockElement, viewID);
            blockElement.removeAttribute("data-render");
            rerender(blockElement, protyle);
        }
        return true;
    }

    const monthBtn = event.target.closest<HTMLElement>("[data-mobile-av-month]");
    if (monthBtn && blockElement.contains(monthBtn)) {
        const monthKey = monthBtn.dataset.mobileAvMonth;
        if (monthKey) {
            event.preventDefault();
            event.stopPropagation();
            state.selectedMonth = monthKey;
            if (cachedData) {
                paintSummaryDOM(blockElement, cachedData);
            } else {
                blockElement.removeAttribute("data-render");
                rerender(blockElement, protyle);
            }
        }
        return true;
    }

    const laneToggleBtn = event.target.closest<HTMLElement>("[data-mobile-av-lane-toggle]");
    if (laneToggleBtn && blockElement.contains(laneToggleBtn)) {
        const groupID = laneToggleBtn.dataset.mobileAvLaneToggle;
        if (groupID) {
            event.preventDefault();
            event.stopPropagation();
            if (!state.collapsedGroups) {
                state.collapsedGroups = new Set<string>();
            }
            if (state.collapsedGroups.has(groupID)) {
                state.collapsedGroups.delete(groupID);
            } else {
                state.collapsedGroups.add(groupID);
            }
            if (cachedData) {
                paintSummaryDOM(blockElement, cachedData);
            }
        }
        return true;
    }

    const laneExpandBtn = event.target.closest<HTMLElement>("[data-mobile-av-lane-expand]");
    if (laneExpandBtn && blockElement.contains(laneExpandBtn)) {
        const groupID = laneExpandBtn.dataset.mobileAvLaneExpand;
        if (groupID) {
            event.preventDefault();
            event.stopPropagation();
            if (!state.expandedGroups) {
                state.expandedGroups = new Set<string>();
            }
            state.expandedGroups.add(groupID);
            if (cachedData) {
                paintSummaryDOM(blockElement, cachedData);
            }
        }
        return true;
    }

    const laneCollapseBtn = event.target.closest<HTMLElement>("[data-mobile-av-lane-collapse]");
    if (laneCollapseBtn && blockElement.contains(laneCollapseBtn)) {
        const groupID = laneCollapseBtn.dataset.mobileAvLaneCollapse;
        if (groupID) {
            event.preventDefault();
            event.stopPropagation();
            state.expandedGroups?.delete(groupID);
            if (cachedData) {
                paintSummaryDOM(blockElement, cachedData);
            }
        }
        return true;
    }

    const toggleBtn = event.target.closest<HTMLElement>("[data-mobile-av-toggle]");
    if (toggleBtn && blockElement.contains(toggleBtn)) {
        event.preventDefault();
        event.stopPropagation();
        state.expanded = toggleBtn.dataset.mobileAvToggle === "expand";
        if (cachedData) {
            paintSummaryDOM(blockElement, cachedData);
        } else {
            blockElement.removeAttribute("data-render");
            rerender(blockElement, protyle);
        }
        return true;
    }

    const docBtn = event.target.closest<HTMLElement>("[data-mobile-av-doc-id]");
    if (docBtn && blockElement.contains(docBtn)) {
        const docID = docBtn.dataset.mobileAvDocId;
        if (docID) {
            event.preventDefault();
            event.stopPropagation();
            /// #if MOBILE
            activeBlur();
            void openMobileFileById(protyle.app, docID, [Constants.CB_GET_HL], undefined, protyle.notebookId);
            /// #endif
        }
        return true;
    }
    event.preventDefault();
    event.stopPropagation();
    return true;
};
