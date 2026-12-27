import {renderMobileHome} from "./mobileHome";
import type {App} from "../../index";
import {setTitle} from "../../util/processTitle";
import {clearMobileBarsScroll} from "./mobileBars";
import {updateMobileTopBarLayout} from "./mobileTopBar";
import {invalidateTrackedRanges} from "../../protyle/util/trackedRange";
import {closeAVCellEditor} from "../../protyle/render/av/cellEditor";
import {closeMobileBottomBacklinkPanel} from "./bottomBacklink";
import {finishMobileStartup} from "./startup";

export const setEmpty = (app: App) => {
    void closeMobileBottomBacklinkPanel()?.catch(error => console.error(error));
    closeAVCellEditor();
    if (window.siyuan.mobile.editor?.protyle) {
        invalidateTrackedRanges(window.siyuan.mobile.editor.protyle);
    }
    if (window.siyuan.mobile.popEditor?.protyle) {
        invalidateTrackedRanges(window.siyuan.mobile.popEditor.protyle);
    }
    setTitle("", true);
    clearMobileBarsScroll();
    document.getElementById("mobileTopBar").classList.remove("fn__none");
    document.getElementById("toolbarName").classList.add("fn__hidden");
    document.getElementById("toolbarNameReadonly").classList.add("fn__hidden");
    document.getElementById("toolbarNameReadonly").replaceChildren();
    document.getElementById("editor").classList.add("fn__none");
    window.siyuan.mobile.docks.outline?.reload();
    updateMobileTopBarLayout();
    const emptyElement = document.getElementById("empty");
    emptyElement.classList.remove("fn__none");
    document.getElementById("toolbarHome")?.classList.add("fn__none");
    renderMobileHome(app, emptyElement);
    finishMobileStartup();
};

export const setEditor = (showTitle = true) => {
    document.getElementById("mobileTopBar").classList.remove("fn__none");
    const toolbarNameElement = document.getElementById("toolbarName") as HTMLInputElement;
    setTitle(toolbarNameElement.value);
    toolbarNameElement.classList.toggle("fn__hidden", !showTitle);
    document.getElementById("toolbarNameReadonly").classList.toggle("fn__hidden", !showTitle);
    document.getElementById("editor").classList.remove("fn__none");
    document.getElementById("empty").classList.add("fn__none");
    document.getElementById("toolbarHome")?.classList.remove("fn__none");
    updateMobileTopBarLayout();
    if (showTitle) {
        finishMobileStartup();
    }
};
