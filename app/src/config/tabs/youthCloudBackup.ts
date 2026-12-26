import type {SettingTabBuilder} from "../setting/builder";
/// #if !BROWSER
import {ipcRenderer} from "electron";
import {Constants} from "../../constants";
/// #endif
import {fetchSyncPost} from "../../util/fetch";
import {showMessage} from "../../dialog/message";

type CloudBackupPublicConfig = {
    region: string;
    endpoint: string;
    bucket: string;
    keyPrefix?: string;
    repoID?: string;
    accessKeyIdHint?: string;
    hasCredentials: boolean;
    vaultUnlocked: boolean;
    updatedAt?: number;
};

type CloudBackupProgress = {
    phase: string;
    done: number;
    total: number;
    uploadedFiles: number;
    uploadedChunks: number;
    deduplicatedFiles: number;
    deduplicatedChunks: number;
    uploadedBytes: number;
    message?: string;
};

type CloudBackupRunSummary = {
    skipped: boolean;
    resumedPending: boolean;
    snapshotID?: string;
    indexID?: string;
    fileCount: number;
    totalSize: number;
    uniqueChunkCount: number;
    uploadedFiles: number;
    uploadedChunks: number;
    deduplicatedFiles: number;
    deduplicatedChunks: number;
    uploadedBytes: number;
    finishedAt: number;
    requestStats?: {
        ExistsCount: number;
        StatCount: number;
        PutCount: number;
        PutBytes: number;
        GetCount: number;
        ListCount: number;
    };
};

type CloudBackupStatus = {
    ok: boolean;
    supported: boolean;
    configured: boolean;
    vaultUnlocked: boolean;
    config: CloudBackupPublicConfig;
    running: boolean;
    progress: CloudBackupProgress;
    hasPending: boolean;
    pendingSnapshotID?: string;
    lastPublishedAt?: number;
    lastPublishedSnapshotID?: string;
    lastAttemptAt?: number;
    lastError?: string;
    lastResult?: CloudBackupRunSummary;
    lanIsolated?: boolean;
    createdNewVault?: boolean;
    message?: string;
    error?: string;
};

const formatBytes = (bytes: number): string => {
    if (!bytes || bytes <= 0) {
        return "0 B";
    }
    if (bytes < 1024) {
        return `${bytes} B`;
    }
    if (bytes < 1024 * 1024) {
        return `${(bytes / 1024).toFixed(1)} KiB`;
    }
    return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
};

const formatWhen = (when?: number): string => {
    if (!when) {
        return "尚未备份";
    }
    const d = new Date(when);
    if (Number.isNaN(d.getTime())) {
        return "未知时间";
    }
    const pad = (v: number) => String(v).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
};

const postBackupAPI = async (url: string, data: Record<string, any>): Promise<CloudBackupStatus> => {
    const response = await fetchSyncPost(url, data);
    if (!response || response.code !== 0) {
        throw new Error(response?.msg || "云端备份接口调用失败");
    }
    return JSON.parse(typeof response.data === "string" ? response.data : JSON.stringify(response.data)) as CloudBackupStatus;
};

const describeStatus = (st: CloudBackupStatus): {text: string; isError: boolean} => {
    if (!st.supported) {
        return {text: "当前平台暂不支持桌面端 DPAPI 凭据保护。", isError: true};
    }
    if (st.running) {
        const p: CloudBackupProgress = st.progress || {
            phase: "preparing",
            done: 0,
            total: 0,
            uploadedFiles: 0,
            uploadedChunks: 0,
            deduplicatedFiles: 0,
            deduplicatedChunks: 0,
            uploadedBytes: 0,
        };
        const step = p.total > 0 ? `（${p.done}/${p.total}）` : "";
        const traffic = p.uploadedBytes > 0 ? ` · 已上传 ${formatBytes(p.uploadedBytes)}` : "";
        return {text: `${p.message || "正在执行云端加密增量备份……"}${step}${traffic}`, isError: false};
    }
    if (st.lastError) {
        const pendingHint = st.hasPending ? "（存在待续传快照，点击下方按钮可从断点继续上传）" : "";
        return {text: `上次备份失败（${formatWhen(st.lastAttemptAt)}）：${st.lastError}${pendingHint}`, isError: true};
    }
    if (st.hasPending) {
        return {text: `检测到上次未完成发布的快照（${st.pendingSnapshotID || ""}），点击「继续续传备份」即可补传发布。`, isError: false};
    }
    if (st.lastResult) {
        const r = st.lastResult;
        if (r.skipped) {
            return {text: `最近检查（${formatWhen(r.finishedAt)}）：自上次备份以来无变更，已跳过上传（0 B）。`, isError: false};
        }
        const prefix = r.resumedPending ? "续传备份成功" : "备份成功";
        const puts = r.requestStats ? ` · 请求 PUT ${r.requestStats.PutCount} / HEAD ${r.requestStats.ExistsCount}` : "";
        return {
            text: `${prefix}（${formatWhen(r.finishedAt)}）：共 ${r.fileCount} 文件，新增上传 ${formatBytes(r.uploadedBytes)}（上传分块 ${r.uploadedChunks}，去重跳过 ${r.deduplicatedChunks}）${puts}。`,
            isError: false,
        };
    }
    if (st.lastPublishedAt) {
        return {text: `上次成功备份：${formatWhen(st.lastPublishedAt)}（快照 ${st.lastPublishedSnapshotID || ""}）。`, isError: false};
    }
    if (st.vaultUnlocked) {
        return {text: `已连接并解锁加密仓库（${st.config.repoID || ""}），点击「立即备份」开始首次加密备份。`, isError: false};
    }
    if (st.configured) {
        return {text: "已保存 OSS 连接，请输入备份恢复密码以初始化或解锁加密仓库。", isError: false};
    }
    return {text: "尚未配置阿里云 OSS 云端加密备份。", isError: false};
};

const mountYouthCloudBackup = (root: HTMLElement) => {
    const block = root.querySelector<HTMLElement>("#youthCloudBackupBlock");
    if (!block) {
        return;
    }
    const statusEl = block.querySelector<HTMLElement>("#youthCloudBackupStatus");
    const detailEl = block.querySelector<HTMLElement>("#youthCloudBackupDetail");
    const regionInput = block.querySelector<HTMLInputElement>("#youthCloudRegion");
    const endpointInput = block.querySelector<HTMLInputElement>("#youthCloudEndpoint");
    const bucketInput = block.querySelector<HTMLInputElement>("#youthCloudBucket");
    const akInput = block.querySelector<HTMLInputElement>("#youthCloudAK");
    const skInput = block.querySelector<HTMLInputElement>("#youthCloudSK");
    const prefixInput = block.querySelector<HTMLInputElement>("#youthCloudPrefix");
    const repoIDInput = block.querySelector<HTMLInputElement>("#youthCloudRepoID");
    const passInput = block.querySelector<HTMLInputElement>("#youthCloudPassphrase");
    const testBtn = block.querySelector<HTMLButtonElement>("#youthCloudTestBtn");
    const saveBtn = block.querySelector<HTMLButtonElement>("#youthCloudSaveBtn");
    const backupBtn = block.querySelector<HTMLButtonElement>("#youthCloudBackupBtn");
    const exportBtn = block.querySelector<HTMLButtonElement>("#youthCloudExportRecoveryBtn");
    if (!statusEl || !detailEl || !regionInput || !endpointInput || !bucketInput || !akInput || !skInput ||
        !prefixInput || !repoIDInput || !passInput || !testBtn || !saveBtn || !backupBtn || !exportBtn) {
        return;
    }

    let formHydrated = false;
    let actionBusy = false;
    let latestState: CloudBackupStatus | null = null;

    const collectConfigPayload = () => ({
        region: regionInput.value.trim(),
        endpoint: endpointInput.value.trim(),
        bucket: bucketInput.value.trim(),
        accessKeyId: akInput.value.trim(),
        accessKeySecret: skInput.value.trim(),
        keyPrefix: prefixInput.value.trim(),
        repoID: repoIDInput.value.trim(),
        passphrase: passInput.value,
        recoveryKey: "",
    });

    const render = (st: CloudBackupStatus) => {
        latestState = st;
        if (!formHydrated && st.config) {
            regionInput.value = st.config.region || "";
            endpointInput.value = st.config.endpoint || "";
            bucketInput.value = st.config.bucket || "";
            prefixInput.value = st.config.keyPrefix || "";
            repoIDInput.value = st.config.repoID || "";
            formHydrated = true;
        }
        akInput.placeholder = st.config?.accessKeyIdHint ? `已加密保存（${st.config.accessKeyIdHint}），留空保留原值` : "专用 RAM 子账号 AccessKey ID";
        skInput.placeholder = st.config?.hasCredentials ? "已通过 Windows DPAPI 加密保存，留空保留原值" : "专用 RAM 子账号 AccessKey Secret";
        passInput.placeholder = st.vaultUnlocked ? "仓库已解锁；留空保留当前加密主密钥" : "首次创建请设置高强度恢复密码（切勿遗忘）";

        const desc = describeStatus(st);
        statusEl.textContent = desc.text;
        statusEl.classList.toggle("ft__error", desc.isError);

        const metaParts: string[] = [];
        if (st.config?.bucket) {
            metaParts.push(`Bucket：${st.config.bucket}`);
        }
        if (st.config?.repoID) {
            metaParts.push(`仓库 ID：${st.config.repoID}`);
        }
        if (st.config?.keyPrefix) {
            metaParts.push(`自定义前缀：${st.config.keyPrefix}`);
        }
        detailEl.textContent = metaParts.join(" · ") || "凭据采用本机 Windows DPAPI 加密保存，笔记与索引上传前经 AES-256-GCM 客户端加密。";

        const disableActions = actionBusy || st.running || !st.supported;
        testBtn.disabled = disableActions;
        saveBtn.disabled = disableActions;
        backupBtn.disabled = disableActions || !st.vaultUnlocked;
        exportBtn.disabled = actionBusy || !st.vaultUnlocked;
        backupBtn.textContent = st.running ? "正在备份……" : (st.hasPending ? "继续续传备份" : "立即备份");
    };

    const refreshStatus = async () => {
        try {
            const st = await postBackupAPI("/api/sync/youthCloudBackupStatus", {});
            render(st);
        } catch (error) {
            statusEl.textContent = `读取云端备份状态失败：${error instanceof Error ? error.message : String(error)}`;
            statusEl.classList.add("ft__error");
        }
    };

    testBtn.addEventListener("click", async () => {
        if (actionBusy) {
            return;
        }
        actionBusy = true;
        if (latestState) {
            render(latestState);
        }
        try {
            const res = await postBackupAPI("/api/sync/youthCloudBackupTest", collectConfigPayload());
            if (!res.ok) {
                showMessage(res.error || "连接测试失败", 6000, "error");
            } else {
                showMessage(res.message || "连接成功");
            }
        } catch (error) {
            showMessage(`连接测试失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
        } finally {
            actionBusy = false;
            await refreshStatus();
        }
    });

    saveBtn.addEventListener("click", async () => {
        if (actionBusy) {
            return;
        }
        actionBusy = true;
        if (latestState) {
            render(latestState);
        }
        try {
            const res = await postBackupAPI("/api/sync/youthCloudBackupConfigure", collectConfigPayload());
            if (!res.ok) {
                showMessage(res.error || "保存配置失败", 6000, "error");
            } else {
                akInput.value = "";
                skInput.value = "";
                passInput.value = "";
                formHydrated = false;
                showMessage(res.message || "云端备份配置已保存", res.createdNewVault ? 9000 : 4000);
            }
        } catch (error) {
            showMessage(`保存配置失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
        } finally {
            actionBusy = false;
            await refreshStatus();
        }
    });

    backupBtn.addEventListener("click", async () => {
        if (actionBusy) {
            return;
        }
        actionBusy = true;
        try {
            const res = await postBackupAPI("/api/sync/youthCloudBackupStart", {
                memo: "Windows 手动增量备份",
                fullCheck: false,
                force: false,
            });
            if (!res.ok) {
                showMessage(res.error || "启动备份失败", 6000, "error");
            } else {
                render(res);
            }
        } catch (error) {
            showMessage(`启动备份失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
        } finally {
            actionBusy = false;
            await refreshStatus();
        }
    });

    exportBtn.addEventListener("click", async () => {
        if (actionBusy) {
            return;
        }
        /// #if !BROWSER
        const dialog = await ipcRenderer.invoke(Constants.SIYUAN_GET, {
            cmd: "showSaveDialog",
            defaultPath: `siyuan-backup-recovery-${latestState?.config?.repoID || "key"}.json`,
            filters: [{name: "思源云端备份离线恢复密钥", extensions: ["json"]}],
        });
        if (dialog.canceled || !dialog.filePath) {
            return;
        }
        actionBusy = true;
        try {
            const res = await postBackupAPI("/api/sync/youthCloudBackupExportRecovery", {targetPath: dialog.filePath});
            if (!res.ok) {
                showMessage(res.error || "导出离线恢复密钥失败", 6000, "error");
            } else {
                showMessage(res.message || "离线恢复密钥已导出，请妥善离线保存。", 7000);
            }
        } catch (error) {
            showMessage(`导出失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
        } finally {
            actionBusy = false;
            await refreshStatus();
        }
        /// #else
        showMessage("请在 Windows 桌面端导出离线恢复密钥。", 5000, "error");
        /// #endif
    });

    void refreshStatus();
    const timer = window.setInterval(() => {
        if (!block.isConnected) {
            window.clearInterval(timer);
            return;
        }
        if (latestState?.running) {
            void refreshStatus();
        }
    }, 1000);
};

export const registerYouthCloudBackupGroup = (tab: SettingTabBuilder) => {
    const group = tab.group("youthCloudBackup", "云端加密备份（阿里云 OSS）");
    group.slot({
        key: "youthCloudBackup",
        keywords: ["云端备份", "阿里云", "OSS", "增量备份", "加密备份", "恢复密钥", "续传"],
        html: () => `<div class="b3-label config-item" id="youthCloudBackupBlock">
    <div class="fn__flex">
        <div class="fn__flex-1">
            <b>云端加密增量备份（阿里云 OSS）</b>
            <div class="b3-label__text ft__breakword" id="youthCloudBackupStatus" role="status">正在读取云端备份状态……</div>
            <div class="b3-label__text ft__breakword" id="youthCloudBackupDetail"></div>
        </div>
        <div class="fn__space"></div>
        <button class="b3-button fn__flex-center" id="youthCloudBackupBtn" disabled>立即备份</button>
    </div>
    <div class="fn__hr"></div>
    <div class="fn__flex">
        <input class="b3-text-field fn__flex-1" id="youthCloudRegion" placeholder="Region，如 cn-chengdu">
        <div class="fn__space"></div>
        <input class="b3-text-field fn__flex-1" id="youthCloudEndpoint" placeholder="Endpoint，如 oss-cn-chengdu.aliyuncs.com">
        <div class="fn__space"></div>
        <input class="b3-text-field fn__flex-1" id="youthCloudBucket" placeholder="私有 Bucket 名称">
    </div>
    <div class="fn__hr"></div>
    <div class="fn__flex">
        <input class="b3-text-field fn__flex-1" id="youthCloudAK" type="password" autocomplete="off" placeholder="专用 RAM 子账号 AccessKey ID">
        <div class="fn__space"></div>
        <input class="b3-text-field fn__flex-1" id="youthCloudSK" type="password" autocomplete="off" placeholder="专用 RAM 子账号 AccessKey Secret">
    </div>
    <div class="fn__hr"></div>
    <div class="fn__flex">
        <input class="b3-text-field fn__flex-1" id="youthCloudPassphrase" type="password" autocomplete="off" placeholder="备份恢复密码（用于封装/解锁主密钥）">
        <div class="fn__space"></div>
        <input class="b3-text-field fn__flex-1" id="youthCloudRepoID" placeholder="仓库 ID（首次留空自动生成，接入旧仓库时填写）">
        <div class="fn__space"></div>
        <input class="b3-text-field fn__flex-1" id="youthCloudPrefix" placeholder="可选前缀（正式留空，测试填 youthlite-backup-test）">
    </div>
    <div class="fn__hr"></div>
    <div class="fn__flex">
        <button class="b3-button b3-button--outline" id="youthCloudTestBtn" disabled>测试连接</button>
        <div class="fn__space"></div>
        <button class="b3-button b3-button--outline" id="youthCloudSaveBtn" disabled>保存并初始化 / 解锁</button>
        <div class="fn__space"></div>
        <button class="b3-button b3-button--outline" id="youthCloudExportRecoveryBtn" disabled>导出离线恢复密钥</button>
    </div>
    <div class="b3-label__text">独立于局域网同步与原生快照运行。请使用最小权限 RAM 子账号；恢复密码与离线恢复密钥同时遗失将无法解密云端备份。</div>
</div>`,
        afterMount: mountYouthCloudBackup,
    });
};
