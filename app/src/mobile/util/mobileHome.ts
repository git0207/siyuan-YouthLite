import type {App} from "../../index";
import {Constants} from "../../constants";
import {escapeHtml} from "../../util/escape";
import {fetchSyncPost} from "../../util/fetch";
import {getNotebookName} from "../../util/pathName";
import {mountHelp, newNotebook} from "../../util/mount";
import {newFile} from "../../util/newFile";
import {openHistory} from "../../history/history";
import {openMobileFileById} from "../editor";
import {popSearch} from "../menu/search";
import {getRecentDocs} from "../menu/getRecentDocs";
import {closePanel} from "./closePanel";
import {homeQuery, splitHomeDocs, type HomeDoc} from "./homeDocs";

const action = (name: string, icon: string, label: string) =>
    `<button type="button" data-action="${name}"><svg><use xlink:href="#${icon}"></use></svg>${escapeHtml(label)}</button>`;

const page = (id: string, title: string, path = "", icon = "") =>
    `<button type="button" data-page="${escapeHtml(id)}">${icon ? `<svg><use xlink:href="#${icon}"></use></svg>` : ""}<span>${escapeHtml(title || "未命名文档")}</span>${path ? `<small>${escapeHtml(path)}</small>` : ""}</button>`;

const section = (label: string, docs: HomeDoc[], icon: string) => docs.length ?
    `<h3>${label}</h3><div class="mobile-home__grid">${docs.map(doc =>
        page(doc.id, doc.title, getNotebookName(doc.box) + doc.hpath.slice(0, doc.hpath.lastIndexOf("/")), icon)).join("")}</div>` : "";

const loadDirectories = async (target: HTMLElement) => {
    try {
        const response = await fetchSyncPost("/api/query/sql", {stmt: homeQuery}, undefined, false);
        if (response?.code !== 0) {
            throw new Error();
        }
        const {common, years} = splitHomeDocs((response.data || []).map(row => ({
            id: String(row.id), box: String(row.box), title: String(row.title), hpath: String(row.hpath),
        })));
        target.innerHTML = section("常用页面", common, "iconFile") + section("年度目录", years, "iconCalendar");
        if (!common.length && !years.length) {
            target.textContent = "已有的「备忘录」「随写」和「2026年 record」等页面会显示在这里。";
        }
    } catch {
        target.textContent = "目录暂时无法读取，可用搜索打开页面。";
    }
};

const loadRecent = async (target: HTMLElement) => {
    try {
        const response = await fetchSyncPost("/api/storage/getRecentDocs", {sortBy: "viewedAt"}, undefined, false);
        if (response?.code !== 0) {
            throw new Error();
        }
        target.innerHTML = (response.data || []).slice(0, 5).map((doc: {rootID: string, title?: string}) =>
            page(doc.rootID, doc.title)).join("");
        if (!target.childElementCount) {
            target.textContent = "还没有最近打开的页面";
        }
    } catch {
        target.textContent = "最近打开的页面暂时无法读取";
    }
};

export const renderMobileHome = (app: App, container: HTMLElement, overlay = false) => {
    const lang = window.siyuan.languages;
    const readonly = window.siyuan.config.readonly || window.siyuan.isPublish;
    const home = document.createElement("div");
    home.className = "mobile-home";
    home.innerHTML = `<div class="mobile-home__content">
        ${overlay ? "" : "<h2>首页</h2>"}
        <div class="mobile-home__grid mobile-home__actions">
            ${action("search", "iconSearch", lang.search)}
            ${readonly ? "" : action("new", "iconAddDoc", lang.newFile)}
            ${action("recent", "iconRecentDocs", lang.recentDocs)}
        </div>
        <div class="mobile-home__directories"></div>
        <h3>最近打开</h3>
        <div class="mobile-home__recent">正在读取…</div>
        ${readonly ? "" : `<div class="mobile-home__grid mobile-home__actions mobile-home__tools">
            ${action("notebook", "iconNewNoteBook", lang.newNotebook)}
            ${action("history", "iconHistory", lang.dataHistory)}
            ${action("help", "iconHelp", lang.userGuide)}
        </div>`}
    </div>`;
    container.replaceChildren(home);
    home.addEventListener("click", (event) => {
        const button = (event.target as Element).closest("button");
        if (!button) {
            return;
        }
        event.stopPropagation();
        if (overlay) {
            closePanel();
        }
        if (button.dataset.page) {
            void openMobileFileById(app, button.dataset.page, [Constants.CB_GET_SCROLL]);
            return;
        }
        switch (button.dataset.action) {
            case "search": popSearch(app); break;
            case "recent": getRecentDocs(app); break;
            case "new": newFile(app); break;
            case "history": openHistory(app); break;
            case "notebook": newNotebook(); break;
            case "help": mountHelp(); break;
        }
    });
    if (!readonly) {
        void loadDirectories(home.querySelector(".mobile-home__directories"));
    }
    void loadRecent(home.querySelector(".mobile-home__recent"));
};
