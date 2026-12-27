import type {SettingTabBuilder} from "../setting/builder";
/// #if !BROWSER
import {mountYouthLanService} from "./youthLanService";
/// #endif
import {escapeHtml} from "../../util/escape";
import {
    getYouthLanState,
    importYouthLanPair,
    readYouthLanRecovery,
    refreshYouthLanPair,
    runYouthLanSync,
    setYouthLanAutoEnabled,
    subscribeYouthLan,
    type TLedgerColumn,
    type TLANConflict,
    type TLANRecovery,
    type TLANState,
} from "../../sync/youthLanAuto";

const formatCell = (cell: any): string => {
    if (!cell) {
        return "（空）";
    }
    switch (cell.type) {
        case "block":
            return String(cell.block?.content ?? "");
        case "number":
            return String(cell.number?.content ?? "");
        case "select":
            return (cell.mSelect || []).map((item: any) => item.content).join("、") || "（空）";
        case "text":
            return String(cell.text?.content ?? "");
        case "date":
            return cell.date?.isNotEmpty ? new Date(Number(cell.date.content)).toISOString().slice(0, 10) : "（空）";
        case "checkbox":
            return cell.checkbox?.checked ? "是" : "否";
        default:
            return JSON.stringify(cell).slice(0, 160);
    }
};

const describeConflict = (conflict: TLANConflict, recovery?: TLANRecovery): string => {
    if (!recovery) {
        return "正在读取冲突备份……";
    }
    if (recovery.Error) {
        return escapeHtml(recovery.Error);
    }
    const lines: string[] = [];
    for (const row of conflict.Rows || []) {
        lines.push(`<div class="ft__breakword"><b>记录 ${escapeHtml(row)}</b></div>`);
        const local = recovery.local?.keyValues || [];
        const remote = recovery.remote?.keyValues || [];
        const base = recovery.base?.keyValues || [];
        for (let i = 0; i < local.length; i++) {
            const name = local[i]?.key?.name || remote[i]?.key?.name || "字段";
            const getValue = (columns: TLedgerColumn[]) => formatCell((columns[i]?.values || []).find((value) => value.blockID === row));
            const localText = getValue(local);
            const remoteText = getValue(remote);
            const baseText = getValue(base);
            const primary = local[i]?.key?.type === "block";
            if (!primary && localText === remoteText) {
                continue;
            }
            lines.push(`<div class="ft__breakword">${escapeHtml(name)}：本机 <b>${escapeHtml(localText)}</b> ／ 对端 <b>${escapeHtml(remoteText)}</b>（上次同步：${escapeHtml(baseText)}）</div>`);
        }
    }
    return lines.join("");
};

const formatWhen = (when?: number): string => {
    if (!when) {
        return "未知时间";
    }
    const date = new Date(when);
    if (Number.isNaN(date.getTime())) {
        return "未知时间";
    }
    const pad = (value: number) => String(value).padStart(2, "0");
    return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
};

const mountYouthLanSync = (root: HTMLElement) => {
    const block = root.querySelector<HTMLElement>("#youthLanSyncBlock");
    const status = block?.querySelector<HTMLElement>("#youthLanSyncStatus");
    const autoToggle = block?.querySelector<HTMLInputElement>("#youthLanAutoEnabled");
    const importButton = block?.querySelector<HTMLButtonElement>("#youthLanImport");
    const syncButton = block?.querySelector<HTMLButtonElement>("#youthLanSync");
    const fileInput = block?.querySelector<HTMLInputElement>("#youthLanPairInput");
    const conflictArea = block?.querySelector<HTMLElement>("#youthLanSyncConflicts");
    if (!block || !status || !autoToggle || !importButton || !syncButton || !fileInput || !conflictArea) {
        return;
    }

    let chosen: Record<string, string> = {};
    /// #if !BROWSER
    mountYouthLanService(block, importButton);
    /// #endif
    const recoveries: Record<string, TLANRecovery> = {};
    const loadingTickets = new Set<string>();
    let lastBlockedKey = "";
    // 手机走 JSAndroid 桥，桌面走本机内核的 HTTP API；旧内核没有对应 API 时由状态文字报告错误。
    void refreshYouthLanPair();

    const renderConflicts = (state: TLANState) => {
        const blocked = state.blocked || [];
        if (!blocked.length) {
            conflictArea.innerHTML = "";
            lastBlockedKey = "";
            return;
        }
        conflictArea.innerHTML = blocked.map((conflict, index) => {
            const pick = chosen[conflict.Ticket];
            const busy = state.running;
            return `<div class="b3-label__text ft__breakword">
                <div><b>账本冲突 ${index + 1}/${blocked.length}：</b>${escapeHtml(conflict.Path)}</div>
                ${describeConflict(conflict, recoveries[conflict.Ticket])}
                <div class="fn__hr"></div>
                <button class="b3-button b3-button--outline" data-youth-lan-choice="local" data-youth-lan-index="${index}"${pick || busy ? " disabled" : ""}>采用本机版本</button>
                <div class="fn__space"></div>
                <button class="b3-button b3-button--outline" data-youth-lan-choice="remote" data-youth-lan-index="${index}"${pick || busy ? " disabled" : ""}>采用对端版本</button>
                ${pick ? `<div>已选择：${pick === "local" ? "本机" : "对端"}版本</div>` : ""}
            </div>`;
        }).join("");
    };

    const loadRecoveries = async (blocked?: TLANConflict[] | null) => {
        const tickets = (blocked || []).map((item) => item.Ticket).join(",");
        if (!tickets || tickets === lastBlockedKey) {
            return;
        }
        lastBlockedKey = tickets;
        let changed = false;
        for (const conflict of blocked || []) {
            if (loadingTickets.has(conflict.Ticket) || recoveries[conflict.Ticket]) {
                continue;
            }
            loadingTickets.add(conflict.Ticket);
            try {
                recoveries[conflict.Ticket] = await readYouthLanRecovery(conflict.Ticket);
            } catch (error) {
                recoveries[conflict.Ticket] = {Error: "无法读取冲突备份。"};
            }
            loadingTickets.delete(conflict.Ticket);
            changed = true;
        }
        if (changed) {
            render(getYouthLanState());
        }
    };

    const statusText = (state: TLANState): {text: string; isError: boolean} => {
        if (!state.pairChecked) {
            return {text: "正在检查配对状态……", isError: false};
        }
        if (!state.pair?.ok) {
            return {text: `读取配对状态失败：${state.pair?.error || "未知错误"}`, isError: true};
        }
        if (!state.pair.imported) {
            return {text: "尚未导入配对文件。", isError: false};
        }
        if (state.pair.paused && !state.running) {
            return {text: "当前工作空间已暂停局域网自动同步。", isError: false};
        }
        if (state.blocked?.length) {
            return {text: `发现 ${state.blocked.length} 个账本冲突，请为每个账本选择采用的版本。`, isError: false};
        }
        if (state.running) {
            return {text: state.trigger === "auto" ? "正在自动同步……" : "正在同步，请稍候……", isError: false};
        }
        if (!state.autoEnabled) {
            return {text: `已关闭局域网自动同步（保留配对 ${state.pair.address || "未知地址"}，可随时重新开启或手动点击「立即同步」）。`, isError: false};
        }
        if (state.lastError) {
            return {text: `上次同步失败（${formatWhen(state.lastAttemptAt)}）：${state.lastError}`, isError: true};
        }
        if (state.lastSuccessAt) {
            return {text: `上次同步 ${formatWhen(state.lastSuccessAt)}：${state.lastSummary || "已完成。"}`, isError: false};
        }
        return {text: `已导入配对文件：${state.pair.address || "未知地址"}。自动同步已开启。`, isError: false};
    };

    let unsubscribe = () => {};
    const render = (state: TLANState) => {
        if (!block.isConnected) {
            unsubscribe();
            return;
        }
        const info = statusText(state);
        status.textContent = info.text;
        status.classList.toggle("ft__error", info.isError);
        autoToggle.checked = state.autoEnabled;
        importButton.disabled = state.running;
        syncButton.disabled = state.running;
        renderConflicts(state);
        void loadRecoveries(state.blocked);
    };

    unsubscribe = subscribeYouthLan(render);
    render(getYouthLanState());

    autoToggle.addEventListener("change", () => {
        setYouthLanAutoEnabled(autoToggle.checked);
    });

    importButton.addEventListener("click", () => fileInput.click());
    fileInput.addEventListener("change", async () => {
        const file = fileInput.files?.[0];
        if (!file) {
            return;
        }
        try {
            const response = await importYouthLanPair(await file.text());
            if (response.ok) {
                const state = getYouthLanState();
                status.textContent = `已导入配对文件：${state.pair?.address || response.address || "未知地址"}。自动同步已开启。`;
                status.classList.remove("ft__error");
            } else {
                status.textContent = `导入失败：${response.error || "配对文件无效"}`;
                status.classList.add("ft__error");
            }
        } catch (error) {
            status.textContent = "导入失败：无法读取配对文件。";
            status.classList.add("ft__error");
        }
        fileInput.value = "";
    });
    syncButton.addEventListener("click", () => {
        chosen = {};
        conflictArea.innerHTML = "";
        void runYouthLanSync("manual");
    });
    conflictArea.addEventListener("click", (event) => {
        const target = (event.target as HTMLElement).closest<HTMLElement>("[data-youth-lan-choice]");
        const state = getYouthLanState();
        if (!target || state.running) {
            return;
        }
        const index = Number(target.dataset.youthLanIndex);
        const conflict = state.blocked?.[index];
        if (!conflict) {
            return;
        }
        chosen[conflict.Ticket] = target.dataset.youthLanChoice as string;
        render(getYouthLanState());
        if (state.blocked!.every((item) => chosen[item.Ticket])) {
            const decisions = state.blocked!.map((item) => `${chosen[item.Ticket]}:${item.Ticket}`);
            chosen = {};
            void runYouthLanSync("manual", decisions);
        }
    });
};

export const registerYouthLanSyncGroup = (tab: SettingTabBuilder) => {
    const group = tab.group("youthLan", "局域网同步（电脑）");
    group.slot({
        key: "youthLanSync",
        keywords: ["局域网同步", "电脑", "手机", "配对", "账本合并", "自动同步"],
        html: () => `<div class="b3-label config-item" id="youthLanSyncBlock">
    <div class="fn__flex">
        <div class="fn__flex-1 fn__flex-center">
            <div class="b3-label__text"><b>局域网同步（电脑 ↔ 手机）</b></div>
            <div class="b3-label__text" id="youthLanSyncStatus">正在检查配对状态……</div>
            <div class="b3-label__text">自动同步：打开、切回应用、网络恢复时触发；前台每 60 秒检查一次。</div>
            <div class="fn__hr--small"></div>
            <label class="fn__flex fn__flex-center">
                <input class="b3-switch" id="youthLanAutoEnabled" type="checkbox" checked>
                <div class="fn__space"></div>
                <span class="b3-label__text">启用局域网自动同步（关闭后保留配对文件，不再后台轮询连接）</span>
            </label>
            <input class="fn__none" id="youthLanPairInput" type="file" accept=".json,application/json">
        </div>
        <div class="fn__space"></div>
        <div class="fn__size200 fn__flex-center">
            <button class="b3-button b3-button--outline fn__block" id="youthLanImport">导入配对文件</button>
            <div class="fn__hr"></div>
            <button class="b3-button fn__block" id="youthLanSync">立即同步</button>
        </div>
    </div>
    <div id="youthLanSyncConflicts"></div>
</div>`,
        afterMount: mountYouthLanSync,
    });
};
