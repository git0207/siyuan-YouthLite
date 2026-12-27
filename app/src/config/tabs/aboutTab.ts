import {AdaptiveDialog} from "../../dialog/adaptiveDialog";
import type {SettingTabBuilder} from "../setting/builder";
import {Constants} from "../../constants";
import {fetchPost} from "../../util/fetch";
import {openChangelog} from "../../boot/openChangelog";
import {writeClipboardData} from "../../protyle/util/compatibility";
import {showMessage} from "../../dialog/message";
/// #if !BROWSER
import {ipcRenderer} from "electron";
/// #endif

const registerAboutVersionGroup = (tab: SettingTabBuilder) => {
    const group = tab.group("version", "");

    group.slot({
        key: "version",
        keywords: [
            window.siyuan.languages.currentVer,
            window.siyuan.languages.changelog,
            window.siyuan.languages.runtimeInfo,
        ],
        html: genAboutVersionHtml,
        afterMount: mountAboutVersionSlot,
    });
};

const genAboutVersionHtml = (): string => `<div class="fn__flex b3-label config-item">
    <div class="fn__flex-1">
        ${genAboutVersionName()}
    </div>
    <div class="fn__space"></div>
    ${genAboutVersionActions()}
</div>`;

const genAboutVersionName = () => `<div class="config-name">${window.siyuan.languages.currentVer} v${Constants.SIYUAN_VERSION}</div>`;

const genAboutVersionActions = () => `<div class="fn__flex-center fn__flex-column fn__size200">
    <button id="viewChangelogBtn" class="b3-button b3-button--outline fn__block">
        <svg><use xlink:href="#iconFileText"></use></svg>${window.siyuan.languages.changelog}
    </button>
    <div class="fn__hr--small"></div>
    <button type="button" id="viewRuntimeInfoBtn" class="b3-button b3-button--outline fn__block">
        <svg><use xlink:href="#iconInfo"></use></svg>${window.siyuan.languages.runtimeInfo}
    </button>
</div>`;

const mountAboutVersionSlot = (root: HTMLElement) => {
    let runtimeInfoClicks = 0;
    root.querySelector("#viewRuntimeInfoBtn")?.addEventListener("click", () => {
        const started = performance.now();
        const click = ++runtimeInfoClicks;
        const request = Date.now();
        const logStage = (stage: string) => {
            const msg = `runtime info frontend [request=${request}, click=${click}, stage=${stage}, ` +
                `total=${Math.round(performance.now() - started)}ms, visibility=${document.visibilityState}]`;
            /// #if !BROWSER
            ipcRenderer.send(Constants.SIYUAN_CMD, {cmd: "writeLog", msg});
            /// #else
            console.info(msg);
            /// #endif
        };
        logStage("start");
        let received = false;
        fetchPost("/api/system/getRuntimeInfo", {}, (response) => {
            received = true;
            logStage("response");
            const lines = [response.data.text, `Frontend: ${Constants.SIYUAN_VERSION}`, `User agent: ${navigator.userAgent}`];
            /// #if !BROWSER
            if (typeof process !== "undefined" && process.versions?.electron) {
                lines.push(`Electron: ${process.versions.electron}`, `Chromium: ${process.versions.chrome}`, `Node.js: ${process.versions.node}`);
            }
            /// #endif
            const text = lines.join("\n");
            const dialog = new AdaptiveDialog({
                title: window.siyuan.languages.runtimeInfo,
                width: "min(720px, 92vw)",
                content: `<div class="b3-dialog__content">
    <pre tabindex="0" style="margin: 0; max-height: 55vh; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; user-select: text;"></pre>
</div>
<div class="b3-dialog__action">
    <button type="button" data-action="copy" class="b3-button b3-button--text">${window.siyuan.languages.copy}</button>
</div>`,
            });
            dialog.element.querySelector("pre").textContent = text;
            dialog.element.querySelector('[data-action="copy"]').addEventListener("click", async () => {
                const result = await writeClipboardData({textPlain: text});
                if (result.status === "failed") {
                    showMessage(window.siyuan.languages.clipboardPermissionDenied, 7000, "error");
                    return;
                }
                showMessage(window.siyuan.languages.copied);
                dialog.destroy();
            });
            logStage("dialog_created");
            // 等待弹窗开启延时后的绘制帧，区分接口等待与渲染线程的调度延迟。
            setTimeout(() => {
                requestAnimationFrame(() => logStage("animation_frame"));
            }, Constants.TIMEOUT_OPENDIALOG);
        }).finally(() => {
            if (!received) logStage("request_failed");
        });
    });
    root.querySelector("#viewChangelogBtn")?.addEventListener("click", (event) => {
        void openChangelog(true, event.currentTarget as HTMLButtonElement);
    });
};

const registerAboutInfoGroup = (tab: SettingTabBuilder) => {
    const group = tab.group("info", "");
    const motto = "会泽百家 至公天下";

    group.slot({
        key: "aboutLogo",
        keywords: [
            window.siyuan.languages.siyuanNote,
            window.siyuan.languages.slogan,
            window.siyuan.languages.about1,
            window.siyuan.languages.feedback,
            motto,
        ],
        html: () => `<div class="fn__flex b3-label config-item">
    <div class="fn__flex-1">
        <div class="config-about__logo">
            <img src="/stage/icon.png">
            <span class="fn__space"></span>
            <span>${window.siyuan.languages.siyuanNote}</span>
            <span class="fn__space"></span>
            <span class="ft__on-surface">${window.siyuan.languages.slogan}</span>
            <span class="fn__space"></span>
            <span class="config-about__motto">${motto}</span>
        </div>
        <div class='fn__hr'></div>
        ${window.siyuan.languages.about1}${window.siyuan.config.system.container === "harmony" ? ` • ${window.siyuan.languages.feedback} 845765@qq.com` : ""}
    </div>
</div>`,
    });
};

export const registerAboutTab = (tab: SettingTabBuilder) => {
    registerAboutVersionGroup(tab);
    registerAboutInfoGroup(tab);
};
