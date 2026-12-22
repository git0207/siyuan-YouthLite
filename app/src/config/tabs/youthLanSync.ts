import type {SettingTabBuilder} from "../setting/builder";
import {escapeHtml} from "../../util/escape";

type TLANConflict = {Path: string; Backup: string; Ticket: string; Rows: string[]};
type TLANResult = {
    Upserts: number;
    Removes: number;
    Conflicts?: string[] | null;
    Uploaded: number;
    Downloaded: number;
    Merged?: string[] | null;
    Blocked?: TLANConflict[] | null;
    Error?: string;
};
type TLedgerColumn = {key?: {type?: string; name?: string}; values?: Array<any>};
type TLedgerDoc = {keyValues?: TLedgerColumn[]};
type TLANRecovery = {base?: TLedgerDoc; local?: TLedgerDoc; remote?: TLedgerDoc; Error?: string};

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

const describeConflict = (conflict: TLANConflict): string => {
    let recovery: TLANRecovery = {};
    try {
        recovery = JSON.parse(window.JSAndroid?.lanReadRecovery?.(conflict.Ticket) || "{}");
    } catch (error) {
        return "无法读取冲突备份。";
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

const mountYouthLanSync = (root: HTMLElement) => {
    const block = root.querySelector<HTMLElement>("#youthLanSyncBlock");
    const status = block?.querySelector<HTMLElement>("#youthLanSyncStatus");
    const importButton = block?.querySelector<HTMLButtonElement>("#youthLanImport");
    const syncButton = block?.querySelector<HTMLButtonElement>("#youthLanSync");
    const fileInput = block?.querySelector<HTMLInputElement>("#youthLanPairInput");
    const conflictArea = block?.querySelector<HTMLElement>("#youthLanSyncConflicts");
    if (!block || !status || !importButton || !syncButton || !fileInput || !conflictArea) {
        return;
    }
    const setStatus = (text: string, isError = false) => {
        status.textContent = text;
        status.classList.toggle("ft__error", isError);
    };
    const bridge = window.JSAndroid;
    if (!bridge?.lanSyncWorkspace || !bridge.lanImportPair || !bridge.lanPairStatus || !bridge.lanReadRecovery) {
        setStatus("当前客户端不支持局域网同步。", true);
        importButton.disabled = true;
        syncButton.disabled = true;
        return;
    }
    const refreshPair = () => {
        try {
            const info = JSON.parse(bridge.lanPairStatus!());
            setStatus(info.imported ? `已导入配对文件：${info.address || "未知地址"}` : "尚未导入配对文件。");
        } catch (error) {
            setStatus("读取配对状态失败。", true);
        }
    };
    refreshPair();

    let busy = false;
    let blocked: TLANConflict[] = [];
    const chosen: Record<string, string> = {};

    const renderBlocked = () => {
        conflictArea.innerHTML = blocked.map((conflict, index) => {
            const pick = chosen[conflict.Ticket];
            return `<div class="b3-label__text ft__breakword">
                <div><b>账本冲突 ${index + 1}/${blocked.length}：</b>${escapeHtml(conflict.Path)}</div>
                ${describeConflict(conflict)}
                <div class="fn__hr"></div>
                <button class="b3-button b3-button--outline" data-youth-lan-choice="local" data-youth-lan-index="${index}"${pick ? " disabled" : ""}>采用本机版本</button>
                <div class="fn__space"></div>
                <button class="b3-button b3-button--outline" data-youth-lan-choice="remote" data-youth-lan-index="${index}"${pick ? " disabled" : ""}>采用对端版本</button>
                ${pick ? `<div>已选择：${pick === "local" ? "本机" : "对端"}版本</div>` : ""}
            </div>`;
        }).join("");
    };

    const runSync = async (decisions: string[]) => {
        if (busy) {
            return;
        }
        busy = true;
        syncButton.disabled = true;
        setStatus(decisions.length ? "正在应用冲突选择并同步……" : "正在同步，请稍候……");
        await new Promise((resolve) => window.setTimeout(resolve, 60));
        let result: TLANResult;
        try {
            result = JSON.parse(bridge.lanSyncWorkspace!(JSON.stringify(decisions)));
        } catch (error) {
            busy = false;
            syncButton.disabled = false;
            setStatus("局域网同步调用失败。", true);
            return;
        } finally {
            busy = false;
            syncButton.disabled = false;
        }
        if (result.Error) {
            setStatus(`同步失败：${result.Error}`, true);
            return;
        }
        if (result.Blocked?.length) {
            blocked = result.Blocked;
            for (const key of Object.keys(chosen)) {
                delete chosen[key];
            }
            renderBlocked();
            setStatus(`发现 ${blocked.length} 个账本冲突，请为每个账本选择采用的版本。`);
            return;
        }
        blocked = [];
        conflictArea.innerHTML = "";
        const messages = [`同步完成：上传 ${result.Uploaded} 字节，下载 ${result.Downloaded} 字节，接收更新 ${result.Upserts} 项，删除 ${result.Removes} 项。`];
        if (result.Merged?.length) {
            messages.push(`已按行合并 ${result.Merged.length} 个账本。`);
        }
        if (result.Conflicts?.length) {
            messages.push(`另有 ${result.Conflicts.length} 项文档或附件冲突，请在数据历史中查看。`);
        }
        setStatus(messages.join(""));
    };

    importButton.addEventListener("click", () => fileInput.click());
    fileInput.addEventListener("change", async () => {
        const file = fileInput.files?.[0];
        if (!file) {
            return;
        }
        try {
            const response = JSON.parse(bridge.lanImportPair!(await file.text()));
            if (response.ok) {
                setStatus(`已导入配对文件：${response.address || "未知地址"}`);
            } else {
                setStatus(`导入失败：${response.error || "配对文件无效"}`, true);
            }
        } catch (error) {
            setStatus("导入失败：无法读取配对文件。", true);
        }
        fileInput.value = "";
    });
    syncButton.addEventListener("click", () => {
        blocked = [];
        for (const key of Object.keys(chosen)) {
            delete chosen[key];
        }
        conflictArea.innerHTML = "";
        void runSync([]);
    });
    conflictArea.addEventListener("click", (event) => {
        const target = (event.target as HTMLElement).closest<HTMLElement>("[data-youth-lan-choice]");
        if (!target || busy) {
            return;
        }
        const index = Number(target.dataset.youthLanIndex);
        const conflict = blocked[index];
        if (!conflict) {
            return;
        }
        chosen[conflict.Ticket] = target.dataset.youthLanChoice as string;
        renderBlocked();
        if (blocked.every((item) => chosen[item.Ticket])) {
            void runSync(blocked.map((item) => `${chosen[item.Ticket]}:${item.Ticket}`));
        }
    });
};

export const registerYouthLanSyncGroup = (tab: SettingTabBuilder) => {
    const group = tab.group("youthLan", "局域网同步（电脑）");
    group.slot({
        key: "youthLanSync",
        keywords: ["局域网同步", "电脑", "手机", "配对", "账本合并"],
        html: () => `<div class="b3-label config-item" id="youthLanSyncBlock">
    <div class="fn__flex">
        <div class="fn__flex-1 fn__flex-center">
            <div class="b3-label__text"><b>局域网同步（电脑 ↔ 手机）</b></div>
            <div class="b3-label__text" id="youthLanSyncStatus">正在检查配对状态……</div>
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
