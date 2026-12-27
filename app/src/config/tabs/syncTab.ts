import {openInputDialog} from "../../dialog/inputDialog";
import {confirmDialog} from "../../dialog/confirmDialog";
import type {SettingTabBuilder} from "../setting/builder";
import {registerYouthLanSyncGroup} from "./youthLanSync";
import {registerYouthCloudBackupGroup} from "./youthCloudBackup";
import {Constants} from "../../constants";
import {fetchPost, fetchSyncPost} from "../../util/fetch";
import {showMessage} from "../../dialog/message";
import {processSync} from "../../dialog/processSystem";
import {writeText} from "../../protyle/util/compatibility";
import {setKey} from "../../sync/syncGuide";
import {genConfigItemName} from "../render/fragments";

const registerRepoGroup = (tab: SettingTabBuilder) => {
    const group = tab.group("repo", window.siyuan.languages.dataRepo);

    group.slot({
        key: "repoKey",
        keywords: [
            window.siyuan.languages.dataRepoKey,
            window.siyuan.languages.dataRepoKeyTip1,
            window.siyuan.languages.dataRepoKeyTip2,
            window.siyuan.languages.importKey,
            window.siyuan.languages.genKey,
            window.siyuan.languages.genKeyByPW,
            window.siyuan.languages.copyKey,
            window.siyuan.languages.resetRepo,
        ],
        html: () => `<div class="fn__flex b3-label config-item">
    <div class="fn__flex-1 fn__flex-center">
        ${genConfigItemName(window.siyuan.languages.dataRepoKey)}
        <div class="fn__hr--small"></div>
        <div class="b3-label__text">
            ${window.siyuan.languages.dataRepoKeyTip1}
            <div class="fn__hr--small"></div>
            <span class="ft__error">${window.siyuan.languages.dataRepoKeyTip2}</span>
        </div>
    </div>
    <div class="fn__space"></div>
    <div class="fn__size200 fn__flex-center fn__none" id="repoKeyActionsEmpty">
        <button class="b3-button b3-button--outline fn__block" id="importKey"><svg><use xlink:href="#iconUpload"></use></svg>${window.siyuan.languages.importKey}</button>
        <div class="fn__hr"></div>
        <button class="b3-button b3-button--outline fn__block" id="initKey"><svg><use xlink:href="#iconLock"></use></svg>${window.siyuan.languages.genKey}</button>
        <div class="fn__hr"></div>
        <button class="b3-button b3-button--outline fn__block" id="initKeyByPW"><svg><use xlink:href="#iconHand"></use></svg>${window.siyuan.languages.genKeyByPW}</button>
    </div>
    <div class="fn__size200 fn__flex-center fn__none" id="repoKeyActionsSet">
        <button class="b3-button b3-button--outline fn__block" id="copyKey"><svg><use xlink:href="#iconCopy"></use></svg>${window.siyuan.languages.copyKey}</button>
        <div class="fn__hr"></div>
        <button class="b3-button b3-button--outline fn__block" id="resetRepo"><svg><use xlink:href="#iconUndo"></use></svg>${window.siyuan.languages.resetRepo}</button>
    </div>
</div>`,
        afterMount: mountRepoKey,
    });
    group.stack({
        key: "repoPurge",
        keywords: [
            window.siyuan.languages.dataRepoPurge,
            window.siyuan.languages.dataRepoPurgeTip,
            window.siyuan.languages.dataRepoAutoPurgeIndexRetentionDays,
            window.siyuan.languages.dataRepoAutoPurgeRetentionIndexesDaily,
        ],
        afterMount: (root) => {
            root.querySelector("#purgeRepo")?.addEventListener("click", () => {
                confirmDialog({
                    title: "♻️ " + window.siyuan.languages.dataRepoPurge,
                    text: window.siyuan.languages.dataRepoPurgeConfirm,
                    confirm: () => {
                        fetchPost("/api/repo/purgeRepo");
                    },
                });
            });
        },
    }, (stack) => {
        stack.title(window.siyuan.languages.dataRepoPurge);
        stack.desc(window.siyuan.languages.dataRepoPurgeTip);
        stack.button({
            id: "purgeRepo",
            label: window.siyuan.languages.purge,
            icon: "iconTrashcan",
        });
        stack.number("repo.indexRetentionDays", {
            desc: window.siyuan.languages.dataRepoAutoPurgeIndexRetentionDays,
            min: 1,
        });
        stack.number("repo.retentionIndexesDaily", {
            desc: window.siyuan.languages.dataRepoAutoPurgeRetentionIndexesDaily,
            min: 1,
        });
    });
};

const mountRepoKey = (root: HTMLElement) => {
    const emptyElement = root.querySelector("#repoKeyActionsEmpty");
    const setElement = root.querySelector("#repoKeyActionsSet");
    const toggleRepoKeyActions = () => {
        const hasKey = Boolean(window.siyuan.config.repo.key);
        emptyElement?.classList.toggle("fn__none", hasKey);
        setElement?.classList.toggle("fn__none", !hasKey);
    };
    toggleRepoKeyActions();
    root.querySelector("#importKey")?.addEventListener("click", () => {
        const passwordDialog = openInputDialog({
            awaitConfirm: true,
            title: "🔑 " + window.siyuan.languages.key,
            value: "",
            placeholder: window.siyuan.languages.keyPlaceholder,
            width: "520px",
            onConfirm: async (value) => {
                const response = await fetchSyncPost("/api/repo/importRepoKey", {key: value});
                if (response.code !== 0) return false;
                window.siyuan.config.repo.key = response.data.key;
                toggleRepoKeyActions();
                return true;
            },
        });
        passwordDialog.element.setAttribute("data-key", Constants.DIALOG_PASSWORD);
    });
    root.querySelector("#initKey")?.addEventListener("click", () => {
        confirmDialog({
            title: "🔑 " + window.siyuan.languages.genKey,
            text: window.siyuan.languages.initRepoKeyTip,
            confirm: () => {
                fetchPost("/api/repo/initRepoKey", {}, (response) => {
                    window.siyuan.config.repo.key = response.data.key;
                    toggleRepoKeyActions();
                });
            },
        });
    });
    root.querySelector("#initKeyByPW")?.addEventListener("click", () => {
        setKey(false, () => {
            toggleRepoKeyActions();
        });
    });
    root.querySelector("#copyKey")?.addEventListener("click", () => {
        writeText(window.siyuan.config.repo.key);
        showMessage(window.siyuan.languages.copied);
    });
    root.querySelector("#resetRepo")?.addEventListener("click", () => {
        confirmDialog({
            title: "⚠️ " + window.siyuan.languages.resetRepo,
            text: window.siyuan.languages.resetRepoTip,
            confirm: () => {
                fetchPost("/api/repo/resetRepo", {}, () => {
                    window.siyuan.config.repo.key = "";
                    window.siyuan.config.sync.enabled = false;
                    processSync();
                    toggleRepoKeyActions();
                });
            },
        });
    });
};

export const registerSyncTab = (tab: SettingTabBuilder) => {
    registerYouthLanSyncGroup(tab);
    registerYouthCloudBackupGroup(tab);
    registerRepoGroup(tab);
};
