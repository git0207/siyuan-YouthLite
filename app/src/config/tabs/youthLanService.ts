import {ipcRenderer} from "electron";
import {constants, promises as fs} from "fs";
import * as path from "path";
import {Constants} from "../../constants";
import {fetchSyncPost} from "../../util/fetch";
import {showMessage} from "../../dialog/message";
import {refreshYouthLanPair} from "../../sync/youthLanAuto";

type ServiceStatus = {
    enabled: boolean;
    auto: boolean;
    running: boolean;
    address: string;
    adapter: string;
    networks: Array<{name: string, ip: string}> | null;
    error: string;
};

const exportPair = async () => {
    const result = await ipcRenderer.invoke(Constants.SIYUAN_GET, {
        cmd: "showSaveDialog",
        defaultPath: "pair.json",
        filters: [{name: "局域网配对文件", extensions: ["json"]}],
    });
    if (result.canceled || !result.filePath) {
        return;
    }
    const source = path.join(process.env.LOCALAPPDATA, "YouthLite", "LAN21", "pair.json");
    try {
        await fs.copyFile(source, result.filePath, constants.COPYFILE_EXCL);
        showMessage("配对文件已导出。请仅传给自己的设备，导入后删除副本。");
    } catch (error) {
        showMessage((error as NodeJS.ErrnoException).code === "EEXIST" ? "目标文件已存在，请换一个文件名。" : "导出失败，请检查服务和保存位置。", 6000, "error");
    }
};

export const mountYouthLanService = (block: HTMLElement, importButton: HTMLButtonElement) => {
    if (process.platform !== "win32") {
        return;
    }
    const panel = document.createElement("div");
    panel.innerHTML = `<div class="fn__flex">
    <div class="fn__flex-1"><b>本机同步服务</b>
        <div class="b3-label__text">仅在可信的 Windows 专用网络启用。完全退出思源后停止服务。</div>
    </div>
    <button class="b3-button fn__flex-center" data-action="toggle" disabled>启用服务</button>
</div>
<div class="fn__hr"></div>
<div class="fn__flex">
    <select class="b3-select fn__flex-1" aria-label="监听网卡"></select>
    <div class="fn__space"></div>
    <label class="fn__flex-center"><input type="checkbox" class="b3-switch" checked> <span>启用后随思源启动</span></label>
</div>
<div class="b3-label__text ft__breakword" role="status">正在检测专用网络……</div>
<div class="fn__hr"></div>
<div class="fn__flex">
    <button class="b3-button b3-button--outline" data-action="restart" disabled>重启服务</button>
    <div class="fn__space"></div>
    <button class="b3-button b3-button--outline" data-action="export" disabled>导出配对文件</button>
</div>
<div class="b3-label__text">手机首次配对或电脑地址变化时重新导出。文件含密钥，请勿放入笔记。</div>
<div class="fn__hr"></div>`;
    block.prepend(panel);
    const status = panel.querySelector<HTMLElement>("[role=status]");
    const select = panel.querySelector("select");
    const auto = panel.querySelector("input");
    const toggle = panel.querySelector<HTMLButtonElement>("[data-action=toggle]");
    const restart = panel.querySelector<HTMLButtonElement>("[data-action=restart]");
    const save = panel.querySelector<HTMLButtonElement>("[data-action=export]");
    let enabled = false;
    let busy = false;
    let lastList = "";
    let lastAddress = "";
    const update = async (action: "start" | "stop" | "restart" | "status") => {
        if (busy) {
            return;
        }
        busy = true;
        if (action !== "status") {
            toggle.disabled = restart.disabled = select.disabled = auto.disabled = save.disabled = true;
        }
        try {
            const response = await fetchSyncPost("/api/sync/youthLanService", {action, adapter: select.value, auto: auto.checked});
            if (response.code !== 0) {
                throw new Error(response.msg);
            }
            const state: ServiceStatus = JSON.parse(response.data);
            enabled = state.enabled;
            const list = JSON.stringify([state.networks, state.adapter]);
            if (list !== lastList) {
                const choice = enabled ? state.adapter : select.value || state.adapter;
                const items = (state.networks || []).map((item) => new Option(item.name + " · " + item.ip, item.name));
                if (choice && !items.some((item) => item.value === choice)) {
                    items.push(new Option(choice + "（未连接）", choice));
                }
                select.replaceChildren(new Option("自动识别专用网卡", ""), ...items);
                select.value = choice;
                lastList = list;
            }
            if (enabled) {
                auto.checked = state.auto;
            }
            toggle.textContent = enabled ? "停止服务" : "启用服务";
            toggle.disabled = false;
            restart.disabled = !enabled;
            save.disabled = !state.running;
            importButton.classList.toggle("fn__none", enabled);
            importButton.classList.toggle("fn__block", !enabled);
            auto.nextElementSibling.textContent = enabled ? "随思源启动" : "启用后随思源启动";
            status.classList.toggle("ft__error", Boolean(state.error));
            status.textContent = state.error || (state.running ? "运行中 · " + state.address : "未启动 · 端口 19420");
            if (lastAddress !== state.address || action !== "status") {
                lastAddress = state.address;
                await refreshYouthLanPair();
            }
        } catch {
            status.textContent = "无法读取本机服务状态，请检查桌面内核版本。";
            status.classList.add("ft__error");
            toggle.disabled = restart.disabled = save.disabled = true;
        } finally {
            busy = false;
            select.disabled = auto.disabled = false;
        }
    };
    toggle.onclick = () => update(enabled ? "stop" : "start");
    restart.onclick = () => update("restart");
    select.onchange = auto.onchange = () => {
        if (enabled) {
            void update("start");
        }
    };
    save.onclick = exportPair;
    void update("status");
    const timer = window.setInterval(() => {
        if (!panel.isConnected) {
            window.clearInterval(timer);
        } else if (panel.offsetWidth && document.activeElement !== select) {
            void update("status");
        }
    }, 5000);
};
