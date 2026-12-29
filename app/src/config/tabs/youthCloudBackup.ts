import type {SettingTabBuilder} from "../setting/builder";
/// #if !BROWSER
import {ipcRenderer} from "electron";
import {Constants} from "../../constants";
/// #endif
import {fetchSyncPost} from "../../util/fetch";
import {
    AUTO_BACKUP_INTERVAL_OPTIONS,
    formatBackupInterval,
    getDailyBackup,
    pauseDailyBackupForConfig,
    setDailyBackup,
} from "../../sync/youthDailyBackup";
import {showMessage} from "../../dialog/message";
import {confirmDialog} from "../../dialog/confirmDialog";
import {escapeHtml} from "../../util/escape";
import {
    beginYouthOSSConfigure,
    endYouthOSSConfigure,
    getYouthOSSSyncState,
    readYouthOSSSyncRecovery,
    refreshYouthOSSSyncStatus,
    runYouthOSSSync,
    setYouthOSSAutoEnabled,
    setYouthOSSWifiOnly,
    subscribeYouthOSSSync,
    type TOSSConflict,
    type TOSSRecovery,
    type TOSSSyncState,
    type TLedgerColumn,
} from "../../sync/youthOSSAuto";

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

type CloudBackupRestoreProgress = {
    phase: string;
    done: number;
    total: number;
    downloadedBytes: number;
    message?: string;
};

type CloudBackupSnapshotManifest = {
    version: number;
    repoID: string;
    snapshotID: string;
    indexID: string;
    deviceID: string;
    deviceName: string;
    deviceOS: string;
    createdAt: number;
    memo: string;
    fileCount: number;
    totalSize: number;
    uniqueChunkCount: number;
    uploadedFiles: number;
    uploadedChunks: number;
    deduplicatedFiles: number;
    deduplicatedChunks: number;
    uploadedBytes: number;
};

type CloudBackupRestoreResult = {
    targetWorkspaceDir: string;
    manifest?: CloudBackupSnapshotManifest;
    restoredFiles: number;
    restoredBytes: number;
    downloadedObjects: number;
    downloadedBytes: number;
    lanIsolated: boolean;
};

type CloudBackupLANIsolation = {
    version: number;
    isolated: boolean;
    sourceRepoID: string;
    sourceDeviceID: string;
    sourceSnapshotID: string;
    sourceIndexID: string;
    restoredAt: number;
    reason: string;
};

type CloudBackupRunSummary = {
    retentionMessage?: string;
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
    repoIDs?: string[];
    ok: boolean;
    supported: boolean;
    configured: boolean;
    vaultUnlocked: boolean;
    currentDeviceID?: string;
    config: CloudBackupPublicConfig;
    running: boolean;
    progress: CloudBackupProgress;
    hasPending: boolean;
    pendingSnapshotID?: string;
    lastPublishedAt?: number;
    lastCheckedAt?: number;
    lastPublishedSnapshotID?: string;
    lastAttemptAt?: number;
    lastError?: string;
    lastResult?: CloudBackupRunSummary;
    restoreRunning?: boolean;
    restoreProgress?: CloudBackupRestoreProgress;
    lastRestoreAt?: number;
    lastRestoreError?: string;
    lastRestoreResult?: CloudBackupRestoreResult;
    lanIsolated?: boolean;
    lanIsolation?: CloudBackupLANIsolation;
    createdNewVault?: boolean;
    message?: string;
    error?: string;
};

type RetentionResponse = {
    ok: boolean;
    error?: string;
    report?: {days: number, count: number, snapshots: number, bytes: number, historyBytes: number};
};

type CloudBackupSnapshotsResponse = {
    ok: boolean;
    currentDeviceID?: string;
    snapshots?: CloudBackupSnapshotManifest[];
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

const formatWhen = (when?: number, emptyText = "尚未备份"): string => {
    if (!when) {
        return emptyText;
    }
    const d = new Date(when);
    if (Number.isNaN(d.getTime())) {
        return "未知时间";
    }
    const pad = (v: number) => String(v).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
};

const formatOSSCell = (cell: any): string => {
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

const describeOSSConflict = (conflict: TOSSConflict, recovery?: TOSSRecovery): string => {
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
            const getValue = (columns: TLedgerColumn[]) => formatOSSCell((columns[i]?.values || []).find((value) => value.blockID === row));
            const localText = getValue(local);
            const remoteText = getValue(remote);
            const baseText = getValue(base);
            const primary = local[i]?.key?.type === "block";
            if (!primary && localText === remoteText) {
                continue;
            }
            lines.push(`<div class="ft__breakword">${escapeHtml(name)}：本机 <b>${escapeHtml(localText)}</b> ／ 云端 <b>${escapeHtml(remoteText)}</b>（上次同步：${escapeHtml(baseText)}）</div>`);
        }
    }
    return lines.join("");
};

const postJSON = async <T>(url: string, data: Record<string, any>): Promise<T> => {
    const response = await fetchSyncPost(url, data);
    if (!response || response.code !== 0) {
        throw new Error(response?.msg || "云端备份接口调用失败");
    }
    return JSON.parse(typeof response.data === "string" ? response.data : JSON.stringify(response.data)) as T;
};

type CloudBackupPendingResolver = {
    resolve: (value: string) => void;
    reject: (reason?: any) => void;
    timer: number;
};

const androidCloudPending = new Map<string, CloudBackupPendingResolver>();
let androidCloudReqSeq = 0;

const ensureAndroidCallbackHook = () => {
    if (!window.__youthCloudBackupResolve) {
        window.__youthCloudBackupResolve = (reqId: string, payload: string) => {
            const pending = androidCloudPending.get(reqId);
            if (!pending) {
                return;
            }
            androidCloudPending.delete(reqId);
            window.clearTimeout(pending.timer);
            pending.resolve(payload);
        };
    }
};

const callAndroidAsync = <T>(invoke: (reqId: string) => void, timeoutMs = 45000): Promise<T> => {
    ensureAndroidCallbackHook();
    return new Promise<T>((resolve, reject) => {
        const reqId = `cb_${Date.now()}_${++androidCloudReqSeq}`;
        const timer = window.setTimeout(() => {
            if (androidCloudPending.delete(reqId)) {
                reject(new Error("Android 云端备份请求超时"));
            }
        }, timeoutMs);
        androidCloudPending.set(reqId, {
            resolve: (raw: string) => {
                try {
                    resolve(JSON.parse(raw) as T);
                } catch (err) {
                    reject(err);
                }
            },
            reject,
            timer,
        });
        try {
            invoke(reqId);
        } catch (err) {
            if (androidCloudPending.delete(reqId)) {
                window.clearTimeout(timer);
            }
            reject(err);
        }
    });
};

const isAndroidCloudBridge = (): boolean => Boolean(window.JSAndroid?.cloudBackupStatus);

export type CloudBackupBridge = {
    isAndroid: boolean;
    status: () => Promise<CloudBackupStatus>;
    test: (payload: Record<string, any>) => Promise<CloudBackupStatus>;
    configure: (payload: Record<string, any>) => Promise<CloudBackupStatus>;
    start: (memo: string) => Promise<CloudBackupStatus>;
    retention: (payload: string) => Promise<RetentionResponse>;
    snapshots: (deviceFilter: string) => Promise<CloudBackupSnapshotsResponse>;
    restoreStart: (deviceID: string, snapshotID: string, targetDir: string, passphrase: string, recoveryKey: string) => Promise<CloudBackupStatus>;
    clearIsolation: () => Promise<CloudBackupStatus>;
    exportRecovery: (targetPath?: string) => Promise<CloudBackupStatus>;
};

export const createCloudBackupBridge = (): CloudBackupBridge => {
    if (isAndroidCloudBridge()) {
        return {
            isAndroid: true,
            status: async () => JSON.parse(window.JSAndroid.cloudBackupStatus()) as CloudBackupStatus,
            test: (payload) => callAndroidAsync<CloudBackupStatus>((reqId) => {
                window.JSAndroid.cloudBackupTestAsync(reqId, JSON.stringify(payload));
            }),
            configure: (payload) => callAndroidAsync<CloudBackupStatus>((reqId) => {
                window.JSAndroid.cloudBackupConfigureAsync(reqId, JSON.stringify(payload));
            }, 60000),
            start: async (memo) => JSON.parse(window.JSAndroid.cloudBackupStart(memo, false, false)) as CloudBackupStatus,
            retention: (payload) => callAndroidAsync<RetentionResponse>((reqId) => {
                window.JSAndroid.cloudRetentionAsync(reqId, payload);
            }, 920000),
            snapshots: (deviceFilter) => callAndroidAsync<CloudBackupSnapshotsResponse>((reqId) => {
                window.JSAndroid.cloudBackupSnapshotsAsync(reqId, deviceFilter);
            }),
            restoreStart: async (deviceID, snapshotID, _targetDir, passphrase, recoveryKey) =>
                JSON.parse(window.JSAndroid.cloudBackupRestoreStart(deviceID, snapshotID, passphrase, recoveryKey)) as CloudBackupStatus,
            clearIsolation: async () => JSON.parse(window.JSAndroid.cloudBackupClearIsolation(true)) as CloudBackupStatus,
            exportRecovery: async () => JSON.parse(window.JSAndroid.cloudBackupExportRecovery()) as CloudBackupStatus,
        };
    }
    return {
        isAndroid: false,
        status: () => postJSON<CloudBackupStatus>("/api/sync/youthCloudBackupStatus", {}),
        test: (payload) => postJSON<CloudBackupStatus>("/api/sync/youthCloudBackupTest", payload),
        configure: (payload) => postJSON<CloudBackupStatus>("/api/sync/youthCloudBackupConfigure", payload),
        start: (memo) => postJSON<CloudBackupStatus>("/api/sync/youthCloudBackupStart", {
            memo,
            fullCheck: false,
            force: false,
        }),
        retention: (payload) => postJSON<RetentionResponse>("/api/sync/youthCloudRetention", {payload}),
        snapshots: (deviceFilter) => postJSON<CloudBackupSnapshotsResponse>("/api/sync/youthCloudBackupSnapshots", {
            deviceFilter,
        }),
        restoreStart: (deviceID, snapshotID, targetDir, passphrase, recoveryKey) =>
            postJSON<CloudBackupStatus>("/api/sync/youthCloudBackupRestoreStart", {
                deviceID,
                snapshotID,
                targetDir,
                passphrase,
                recoveryKey,
            }),
        clearIsolation: () => postJSON<CloudBackupStatus>("/api/sync/youthCloudBackupClearIsolation", {confirm: true}),
        exportRecovery: (targetPath) => postJSON<CloudBackupStatus>("/api/sync/youthCloudBackupExportRecovery", {targetPath: targetPath || ""}),
    };
};

const describeStatus = (st: CloudBackupStatus, isAndroid: boolean): {text: string; isError: boolean} => {
    if (!st.supported) {
        return {
            text: isAndroid ? "当前设备暂不支持 Android Keystore 凭据保护。" : "当前平台暂不支持桌面端 DPAPI 凭据保护。",
            isError: true,
        };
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
        const cleanup = r.retentionMessage ? " · " + r.retentionMessage : "";
        if (r.skipped) {
            return {text: `最近检查（${formatWhen(r.finishedAt)}）：自上次备份以来无变更，已跳过上传（0 B）。${cleanup}`, isError: false};
        }
        const prefix = r.resumedPending ? "续传备份成功" : "备份成功";
        const puts = r.requestStats ? ` · 请求 PUT ${r.requestStats.PutCount} / HEAD ${r.requestStats.ExistsCount}` : "";
        return {
            text: `${prefix}（${formatWhen(r.finishedAt)}）：共 ${r.fileCount} 文件，新增上传 ${formatBytes(r.uploadedBytes)}（上传分块 ${r.uploadedChunks}，去重跳过 ${r.deduplicatedChunks}）${puts}。${cleanup}`,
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

const describeRestoreStatus = (st: CloudBackupStatus): {text: string; isError: boolean} => {
    if (st.restoreRunning) {
        const p: CloudBackupRestoreProgress = st.restoreProgress || {
            phase: "preflight",
            done: 0,
            total: 0,
            downloadedBytes: 0,
        };
        const step = p.total > 0 ? `（${p.done}/${p.total}）` : "";
        const traffic = p.downloadedBytes > 0 ? ` · 已下载 ${formatBytes(p.downloadedBytes)}` : "";
        return {text: `正在隔离恢复：${p.message || "处理中……"}${step}${traffic}`, isError: false};
    }
    if (st.lastRestoreError) {
        return {text: `上次恢复失败（${formatWhen(st.lastRestoreAt, "未知时间")}）：${st.lastRestoreError}`, isError: true};
    }
    if (st.lastRestoreResult) {
        const r = st.lastRestoreResult;
        return {
            text: `隔离恢复完成（${formatWhen(st.lastRestoreAt, "刚刚")}）：已还原 ${r.restoredFiles} 文件（${formatBytes(r.restoredBytes)}）至 ${r.targetWorkspaceDir}。新工作空间已自动禁止自动同步，可在「工作空间」中切换打开核对。`,
            isError: false,
        };
    }
    return {text: "", isError: false};
};

const mountYouthCloudBackup = (root: HTMLElement) => {
    const block = root.querySelector<HTMLElement>("#youthCloudBackupBlock");
    if (!block) {
        return;
    }
    const isolationBanner = block.querySelector<HTMLElement>("#youthCloudIsolationBanner");
    const isolationText = block.querySelector<HTMLElement>("#youthCloudIsolationText");
    const clearIsolationBtn = block.querySelector<HTMLButtonElement>("#youthCloudClearIsolationBtn");
    const ossSyncStatusEl = block.querySelector<HTMLElement>("#youthOSSSyncStatus");
    const ossAutoToggle = block.querySelector<HTMLInputElement>("#youthOSSAutoEnabled");
    const ossWifiRow = block.querySelector<HTMLElement>("#youthOSSWifiOnlyRow");
    const ossWifiToggle = block.querySelector<HTMLInputElement>("#youthOSSWifiOnly");
    const ossSyncNowBtn = block.querySelector<HTMLButtonElement>("#youthOSSSyncNowBtn");
    const ossConflictArea = block.querySelector<HTMLElement>("#youthOSSSyncConflicts");
    const statusEl = block.querySelector<HTMLElement>("#youthCloudBackupStatus");
    const detailEl = block.querySelector<HTMLElement>("#youthCloudBackupDetail");
    const restoreStatusEl = block.querySelector<HTMLElement>("#youthCloudRestoreStatus");
    const regionInput = block.querySelector<HTMLInputElement>("#youthCloudRegion");
    const endpointInput = block.querySelector<HTMLInputElement>("#youthCloudEndpoint");
    const bucketInput = block.querySelector<HTMLInputElement>("#youthCloudBucket");
    const akInput = block.querySelector<HTMLInputElement>("#youthCloudAK");
    const skInput = block.querySelector<HTMLInputElement>("#youthCloudSK");
    const prefixInput = block.querySelector<HTMLInputElement>("#youthCloudPrefix");
    const repoSelect = block.querySelector<HTMLSelectElement>("#youthCloudRepoSelect");
    const repoIDInput = block.querySelector<HTMLInputElement>("#youthCloudRepoID");
    const passInput = block.querySelector<HTMLInputElement>("#youthCloudPassphrase");
    const testBtn = block.querySelector<HTMLButtonElement>("#youthCloudTestBtn");
    const saveBtn = block.querySelector<HTMLButtonElement>("#youthCloudSaveBtn");
    const backupBtn = block.querySelector<HTMLButtonElement>("#youthCloudBackupBtn");
    const exportBtn = block.querySelector<HTMLButtonElement>("#youthCloudExportRecoveryBtn");
    const filterSelect = block.querySelector<HTMLSelectElement>("#youthCloudHistoryFilter");
    const refreshHistoryBtn = block.querySelector<HTMLButtonElement>("#youthCloudRefreshHistoryBtn");
    const historyListEl = block.querySelector<HTMLElement>("#youthCloudHistoryList");

    if (!isolationBanner || !isolationText || !clearIsolationBtn || !ossSyncStatusEl || !ossAutoToggle || !ossWifiRow ||
        !ossWifiToggle || !ossSyncNowBtn || !ossConflictArea || !statusEl || !detailEl || !restoreStatusEl ||
        !regionInput || !endpointInput || !bucketInput || !akInput || !skInput || !prefixInput || !repoIDInput || !repoSelect ||
        !passInput || !testBtn || !saveBtn || !backupBtn || !exportBtn || !filterSelect || !refreshHistoryBtn || !historyListEl) {
        return;
    }

    let formHydrated = false;
    let actionBusy = false;
    let historyBusy = false;
    let latestState: CloudBackupStatus | null = null;
    let snapshots: CloudBackupSnapshotManifest[] = [];
    let historyLoadedOnce = false;
    const days = block.querySelector<HTMLInputElement>("#youthDays");
    const count = block.querySelector<HTMLInputElement>("#youthCount");
    const inspect = block.querySelector<HTMLButtonElement>("#youthInspect");
    const saveLimits = block.querySelector<HTMLButtonElement>("#youthSaveLimits");
    const space = block.querySelector<HTMLElement>("#youthSpace");
    const limitsStatus = block.querySelector<HTMLElement>("#youthLimitsStatus");
    let policyReady = false;
    let policyRepo = "";

    const bridge = createCloudBackupBridge();

    const dailyToggle = block.querySelector<HTMLInputElement>("#youthDailyEnabled");
    const dailyInterval = block.querySelector<HTMLSelectElement>("#youthDailyInterval");
    const dailyTime = block.querySelector<HTMLInputElement>("#youthDailyTime");
    const dailyWifi = block.querySelector<HTMLInputElement>("#youthDailyWifi");
    const dailyStatus = block.querySelector<HTMLElement>("#youthDailyStatus");
    if (!dailyToggle || !dailyInterval || !dailyTime || !dailyWifi || !dailyStatus) {
        return;
    }
    dailyWifi.parentElement.classList.toggle("fn__none", !bridge.isAndroid);
    dailyInterval.value = String(getDailyBackup().intervalDays);
    dailyTime.value = getDailyBackup().time;
    const renderDaily = () => {
        const daily = getDailyBackup();
        dailyToggle.checked = daily.enabled;
        dailyToggle.disabled = !daily.enabled && (!latestState?.vaultUnlocked || latestState.lanIsolated);
        dailyInterval.value = String(daily.intervalDays);
        dailyWifi.checked = daily.wifiOnly;
        dailyWifi.disabled = !daily.enabled;
        const hint = bridge.isAndroid ? "在手机前台执行，错过后下次打开补做。" : "在应用运行时执行，错过后下次启动补做。";
        const text = daily.enabled ? `${formatBackupInterval(daily.intervalDays)} ${daily.time}（本机时间）。${hint}${daily.message}` : "已关闭。手动备份和双向同步不受影响。";
        if (dailyStatus.textContent !== text) {
            dailyStatus.textContent = text;
        }
        return daily.revision;
    };
    let dailyRevision = renderDaily();
    dailyToggle.addEventListener("change", () => {
        setDailyBackup({enabled: dailyToggle.checked});
        renderDaily();
    });
    dailyInterval.addEventListener("change", () => {
        setDailyBackup({intervalDays: Number(dailyInterval.value)});
        dailyInterval.value = String(getDailyBackup().intervalDays);
        renderDaily();
    });
    dailyTime.addEventListener("change", () => {
        setDailyBackup({time: dailyTime.value});
        dailyTime.value = getDailyBackup().time;
        renderDaily();
    });
    dailyWifi.addEventListener("change", () => {
        setDailyBackup({wifiOnly: dailyWifi.checked});
        renderDaily();
    });

    // OSS 自动双向同步面板状态与三版本账本冲突处理
    ossWifiRow.classList.toggle("fn__none", !bridge.isAndroid);
    let ossChosen: Record<string, string> = {};
    const ossRecoveries: Record<string, TOSSRecovery> = {};
    const ossLoadingTickets = new Set<string>();
    let ossLastBlockedKey = "";

    const renderOSSConflicts = (st: TOSSSyncState) => {
        const blocked = st.blocked || [];
        if (!blocked.length) {
            ossConflictArea.innerHTML = "";
            ossLastBlockedKey = "";
            return;
        }
        ossConflictArea.innerHTML = blocked.map((conflict, index) => {
            const pick = ossChosen[conflict.Ticket];
            const busy = st.running;
            return `<div class="b3-label__text ft__breakword">
                <div><b>OSS 同步账本冲突 ${index + 1}/${blocked.length}：</b>${escapeHtml(conflict.Path)}</div>
                ${describeOSSConflict(conflict, ossRecoveries[conflict.Ticket])}
                <div class="fn__hr"></div>
                <button class="b3-button b3-button--outline" data-youth-oss-choice="local" data-youth-oss-index="${index}"${pick || busy ? " disabled" : ""}>采用本机版本</button>
                <div class="fn__space"></div>
                <button class="b3-button b3-button--outline" data-youth-oss-choice="remote" data-youth-oss-index="${index}"${pick || busy ? " disabled" : ""}>采用云端版本</button>
                ${pick ? `<div>已选择：${pick === "local" ? "本机" : "云端"}版本</div>` : ""}
            </div>`;
        }).join("");
    };

    const loadOSSRecoveries = async (blocked?: TOSSConflict[] | null) => {
        const tickets = (blocked || []).map((item) => item.Ticket).join(",");
        if (!tickets || tickets === ossLastBlockedKey) {
            return;
        }
        ossLastBlockedKey = tickets;
        let changed = false;
        for (const conflict of blocked || []) {
            if (ossLoadingTickets.has(conflict.Ticket) || ossRecoveries[conflict.Ticket]) {
                continue;
            }
            ossLoadingTickets.add(conflict.Ticket);
            try {
                ossRecoveries[conflict.Ticket] = await readYouthOSSSyncRecovery(conflict.Ticket);
            } catch (error) {
                ossRecoveries[conflict.Ticket] = {Error: "无法读取 OSS 同步冲突备份。"};
            }
            ossLoadingTickets.delete(conflict.Ticket);
            changed = true;
        }
        if (changed) {
            renderOSSSync(getYouthOSSSyncState());
        }
    };

    const describeOSSSyncStatus = (st: TOSSSyncState): {text: string; isError: boolean} => {
        if (!st.statusChecked) {
            return {text: "正在检查阿里云 OSS 双向同步状态……", isError: false};
        }
        if (st.status && !st.status.ok) {
            return {text: `读取 OSS 同步状态失败：${st.status.error || "未知错误"}`, isError: true};
        }
        if (!st.status?.vaultUnlocked) {
            return {text: "请先在下方填写阿里云 OSS 配置并解锁仓库，即可开启自动双向同步。", isError: false};
        }
        if (st.status.isolated) {
            return {text: "当前工作空间为恢复副本，已自动阻断 OSS 双向同步。", isError: false};
        }
        if (st.blocked?.length) {
            return {text: `发现 ${st.blocked.length} 个账本同行冲突，已暂停自动同步，请在下方选择采用版本。`, isError: false};
        }
        if (st.running) {
            return {text: st.trigger === "auto" ? "正在自动双向同步阿里云 OSS……" : "正在执行阿里云 OSS 双向同步，请稍候……", isError: false};
        }
        if (st.lastError) {
            return {text: `上次 OSS 同步失败（${formatWhen(st.lastAttemptAt, "未知时间")}）：${st.lastError}`, isError: true};
        }
        if (!st.autoEnabled) {
            const last = st.lastSuccessAt ? `；上次同步 ${formatWhen(st.lastSuccessAt, "未知时间")}` : "";
            return {text: `OSS 自动双向同步已关闭${last}（可随时勾选开启或点击「立即云端同步」）。`, isError: false};
        }
        if (st.wifiPaused) {
            return {text: "当前非 Wi-Fi 网络，已按设置暂停自动同步（可手动点击「立即云端同步」）。", isError: false};
        }
        if (st.lastSuccessAt) {
            return {text: `上次同步 ${formatWhen(st.lastSuccessAt, "刚刚")}：${st.lastSummary || "已完成。"}`, isError: false};
        }
        return {text: "OSS 自动双向同步已开启，将在应用启动、切回、网络恢复及前台每 90 秒低开销检测更新。", isError: false};
    };

    let unsubOSSSync = () => {};
    const renderOSSSync = (st: TOSSSyncState) => {
        if (!block.isConnected) {
            unsubOSSSync();
            return;
        }
        const info = describeOSSSyncStatus(st);
        ossSyncStatusEl.textContent = info.text;
        ossSyncStatusEl.classList.toggle("ft__error", info.isError);
        ossAutoToggle.checked = st.autoEnabled;
        ossWifiToggle.checked = st.wifiOnly;
        const unlocked = Boolean(st.status?.vaultUnlocked) && !st.status?.isolated;
        ossAutoToggle.disabled = !unlocked && !st.autoEnabled;
        ossSyncNowBtn.disabled = st.running || !unlocked;
        ossSyncNowBtn.textContent = st.running ? "正在同步……" : "立即云端同步";
        renderOSSConflicts(st);
        void loadOSSRecoveries(st.blocked);
    };

    unsubOSSSync = subscribeYouthOSSSync(renderOSSSync);
    renderOSSSync(getYouthOSSSyncState());
    void refreshYouthOSSSyncStatus();

    ossAutoToggle.addEventListener("change", () => {
        setYouthOSSAutoEnabled(ossAutoToggle.checked);
    });
    ossWifiToggle.addEventListener("change", () => {
        setYouthOSSWifiOnly(ossWifiToggle.checked);
    });
    ossSyncNowBtn.addEventListener("click", () => {
        ossChosen = {};
        ossConflictArea.innerHTML = "";
        void runYouthOSSSync("manual");
    });
    ossConflictArea.addEventListener("click", (event) => {
        const target = (event.target as HTMLElement).closest<HTMLElement>("[data-youth-oss-choice]");
        const st = getYouthOSSSyncState();
        if (!target || st.running) {
            return;
        }
        const index = Number(target.dataset.youthOssIndex);
        const conflict = st.blocked?.[index];
        if (!conflict) {
            return;
        }
        ossChosen[conflict.Ticket] = target.dataset.youthOssChoice as string;
        renderOSSSync(st);
        if (st.blocked!.every((item) => ossChosen[item.Ticket])) {
            const decisions = st.blocked!.map((item) => `${ossChosen[item.Ticket]}:${item.Ticket}`);
            ossChosen = {};
            void runYouthOSSSync("manual", decisions);
        }
    });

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

    const renderHistory = () => {
        const st = latestState;
        if (!st?.vaultUnlocked) {
            historyListEl.innerHTML = "<div class=\"b3-label__text\">解锁云端加密仓库后，可查看各设备的历史快照并选择任意时间点恢复到独立空目录。</div>";
            return;
        }
        if (historyBusy) {
            historyListEl.innerHTML = "<div class=\"b3-label__text\">正在从云端读取并解密历史快照列表……</div>";
            return;
        }
        if (!snapshots.length) {
            historyListEl.innerHTML = "<div class=\"b3-label__text\">当前筛选条件下暂无云端历史快照。</div>";
            return;
        }
        const taskBusy = actionBusy || Boolean(st.running) || Boolean(st.restoreRunning);
        const curDev = st.currentDeviceID || "";
        const seen = new Set<string>();
        historyListEl.innerHTML = snapshots.map((snap, idx) => {
            const canDelete = seen.has(snap.deviceID);
            seen.add(snap.deviceID);
            const devTag = snap.deviceID === curDev ? " · 当前设备" : "";
            const osLabel = snap.deviceOS ? snap.deviceOS.toUpperCase() : "UNKNOWN";
            const memoLine = snap.memo ? ` · 备注：${escapeHtml(snap.memo)}` : "";
            return `<div class="b3-label__text ft__breakword">
                <div class="fn__flex">
                    <div class="fn__flex-1">
                        <b>${escapeHtml(formatWhen(snap.createdAt, "未知时间"))}</b>
                        <span> · ${escapeHtml(snap.deviceName || snap.deviceID)}（${escapeHtml(osLabel)}${escapeHtml(devTag)}）</span>
                        <div>文件 ${snap.fileCount} 项 · 总量 ${escapeHtml(formatBytes(snap.totalSize))} · 本次上传 ${escapeHtml(formatBytes(snap.uploadedBytes))}${memoLine}</div>
                    </div>
                    <div class="fn__space"></div>
                    <div style="display:flex;flex-direction:column;gap:6px">
                    <button class="b3-button b3-button--outline fn__flex-center" data-cloud-restore-idx="${idx}"${taskBusy ? " disabled" : ""}>${bridge.isAndroid ? "隔离恢复" : "恢复到空目录"}</button>
                    ${canDelete ? `<button class="b3-button b3-button--outline ft__error" data-delete-idx="${idx}"${taskBusy ? " disabled" : ""}>删除</button>` : '<span class="b3-label__text">最新 · 已保护</span>'}
                    </div>
                </div>
            </div>`;
        }).join("<div class=\"fn__hr\"></div>");
    };

    const loadHistory = async () => {
        if (historyBusy || !latestState?.vaultUnlocked) {
            return;
        }
        historyBusy = true;
        refreshHistoryBtn.disabled = true;
        renderHistory();
        try {
            const resp = await bridge.snapshots(filterSelect.value);
            if (!resp.ok) {
                snapshots = [];
                historyListEl.innerHTML = `<div class="b3-label__text ft__error">${escapeHtml(resp.error || "读取云端历史列表失败")}</div>`;
                return;
            }
            snapshots = resp.snapshots || [];
            historyLoadedOnce = true;
        } catch (error) {
            snapshots = [];
            historyListEl.innerHTML = `<div class="b3-label__text ft__error">读取云端历史失败：${escapeHtml(error instanceof Error ? error.message : String(error))}</div>`;
            return;
        } finally {
            historyBusy = false;
            refreshHistoryBtn.disabled = !latestState?.vaultUnlocked;
        }
        renderHistory();
    };

    const manage = async (action: "inspect" | "save" | "delete" | "policy", repoID: string, snap?: CloudBackupSnapshotManifest) => {
        if (!repoID || repoID !== policyRepo || actionBusy || latestState?.running || latestState?.restoreRunning) {
            return;
        }
        actionBusy = true;
        limitsStatus.textContent = action === "delete" ? "正在校验保留的备份并清理……" : "正在读取或更新仓库……";
        render(latestState);
        try {
            const res = await bridge.retention(JSON.stringify({
                repoID, action, days: days.valueAsNumber || 0, count: count.valueAsNumber || 0,
                deviceID: snap?.deviceID, snapshotID: snap?.snapshotID,
            }));
            if (repoID !== policyRepo) {
                return;
            }
            if (!res.ok || !res.report) {
                throw new Error(res.error || "操作失败");
            }
            const r = res.report;
            if (action === "inspect") {
                space.textContent = `当前仓库共 ${formatBytes(r.bytes)} · ${r.snapshots} 份备份 · 历史独占 ${formatBytes(r.historyBytes)}（不含最新备份共用数据）`;
            }
            if (action !== "delete") {
                days.value = String(r.days);
                count.value = String(r.count);
                policyReady = true;
            } else {
                space.textContent = "";
            }
            limitsStatus.textContent = action === "save" ? "规则已保存，下一次备份检查后生效。" : action === "delete" ? "历史备份已删除。" : "";
        } catch (error) {
            limitsStatus.textContent = error instanceof Error ? error.message : String(error);
        } finally {
            actionBusy = false;
            if (action === "delete") {
                await loadHistory();
            }
            render(latestState);
        }
    };

    inspect.addEventListener("click", () => void manage("inspect", policyRepo));
    saveLimits.addEventListener("click", () => {
        if (!days.reportValidity() || !count.reportValidity()) {
            return;
        }
        const repo = policyRepo;
        const d = days.valueAsNumber;
        const n = count.valueAsNumber;
        if (!d && !n) {
            void manage("save", repo);
            return;
        }
        confirmDialog({
            title: "启用仓库自动清理",
            text: `仓库 ${repo} 每台设备保留 ${d || "不限"} 天、${n || "不限"} 份。任一超限即永久删除旧备份。请确认所有设备已升级，且已授予 OSS 删除权限。`,
            confirmLabel: "保存规则",
            confirm: async () => {
                if (d === days.valueAsNumber && n === count.valueAsNumber) {
                    await manage("save", repo);
                }
            },
        });
    });

    const render = (st: CloudBackupStatus) => {
        const wasRunning = Boolean(latestState?.running);
        latestState = st;
        const repo = st.vaultUnlocked ? st.config?.repoID || "" : "";
        if (repo !== policyRepo) {
            policyRepo = repo;
            policyReady = false;
            days.value = count.value = space.textContent = limitsStatus.textContent = "";
            snapshots = [];
            historyLoadedOnce = false;
        }
        if (wasRunning && !st.running) {
            space.textContent = "";
        }
        renderDaily();
        if (!formHydrated && st.config) {
            regionInput.value = st.config.region || "";
            endpointInput.value = st.config.endpoint || "";
            bucketInput.value = st.config.bucket || "";
            prefixInput.value = st.config.keyPrefix || "";
            repoIDInput.value = st.config.repoID || "";
            formHydrated = true;
        }
        const credStoreName = bridge.isAndroid ? "Android Keystore" : "Windows DPAPI";
        akInput.placeholder = st.config?.accessKeyIdHint ? `已加密保存（${st.config.accessKeyIdHint}），留空保留原值` : "专用 RAM 子账号 AccessKey ID";
        skInput.placeholder = st.config?.hasCredentials ? `已通过 ${credStoreName} 加密保存，留空保留原值` : "专用 RAM 子账号 AccessKey Secret";
        passInput.placeholder = st.vaultUnlocked ? "仓库已解锁；留空保留当前加密主密钥" : "首次创建请设置高强度恢复密码（切勿遗忘）";

        // 恢复副本隔离提醒横幅
        const isolated = Boolean(st.lanIsolated);
        isolationBanner.classList.toggle("fn__none", !isolated);
        if (isolated) {
            const iso = st.lanIsolation;
            const src = iso ? `来源设备 ${iso.sourceDeviceID} · 快照 ${iso.sourceSnapshotID} · 恢复时间 ${formatWhen(iso.restoredAt, "未知")}` : "恢复副本隔离标记已生效";
            isolationText.textContent = `当前工作空间来自云端恢复副本（${src}），内核已自动禁止 OSS 自动与手动同步，防止旧版本数据覆盖其他设备。确认笔记与账本核对无误后，可手动解除隔离。`;
        }

        const desc = describeStatus(st, bridge.isAndroid);
        statusEl.textContent = desc.text;
        statusEl.classList.toggle("ft__error", desc.isError);

        const restoreDesc = describeRestoreStatus(st);
        restoreStatusEl.textContent = restoreDesc.text;
        restoreStatusEl.classList.toggle("ft__error", restoreDesc.isError);
        restoreStatusEl.classList.toggle("fn__none", !restoreDesc.text);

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
        detailEl.textContent = metaParts.join(" · ") || `凭据采用本机 ${credStoreName} 加密保存，笔记与索引上传前经 AES-256-GCM 客户端加密。`;

        const anyTaskRunning = Boolean(st.running) || Boolean(st.restoreRunning);
        const disableActions = actionBusy || anyTaskRunning || !st.supported;
        inspect.disabled = disableActions || !policyRepo;
        days.disabled = count.disabled = saveLimits.disabled = inspect.disabled || !policyReady;
        if (!inspect.disabled && !policyReady && !limitsStatus.textContent) {
            void manage("policy", policyRepo);
            return;
        }
        testBtn.disabled = disableActions;
        saveBtn.disabled = disableActions;
        backupBtn.disabled = disableActions || !st.vaultUnlocked;
        exportBtn.disabled = actionBusy || !st.vaultUnlocked;
        clearIsolationBtn.disabled = actionBusy || !isolated;
        refreshHistoryBtn.disabled = historyBusy || !st.vaultUnlocked;
        filterSelect.disabled = historyBusy || !st.vaultUnlocked;
        backupBtn.textContent = st.running ? "正在备份……" : (st.hasPending ? "继续续传备份" : "立即备份");

        renderHistory();
        if (st.vaultUnlocked && (!historyLoadedOnce || (wasRunning && !st.running && !st.lastError))) {
            void loadHistory();
        }
    };

    const refreshStatus = async () => {
        try {
            const st = await bridge.status();
            render(st);
        } catch (error) {
            statusEl.textContent = `读取云端备份状态失败：${error instanceof Error ? error.message : String(error)}`;
            statusEl.classList.add("ft__error");
        }
    };

    const showRepositories = (ids: string[]) => {
        repoSelect.replaceChildren(new Option("选择已有仓库（" + ids.length + " 个）", ""));
        for (const id of ids) {
            repoSelect.add(new Option(id === latestState?.config?.repoID ? id + "（当前）" : id, id));
        }
        repoSelect.classList.toggle("fn__none", !ids.length);
        if (ids.length === 1 && !repoIDInput.value.trim()) {
            repoIDInput.value = ids[0];
        }
        repoSelect.value = repoIDInput.value.trim();
    };
    repoSelect.addEventListener("change", () => {
        repoIDInput.value = repoSelect.value;
    });
    repoIDInput.addEventListener("input", () => {
        repoSelect.value = repoIDInput.value.trim();
    });
    for (const field of [regionInput, endpointInput, bucketInput, prefixInput, akInput, skInput]) {
        field.addEventListener("input", () => showRepositories([]));
    }

    testBtn.addEventListener("click", async () => {
        if (actionBusy) {
            return;
        }
        actionBusy = true;
        if (latestState) {
            render(latestState);
        }
        try {
            showRepositories([]);
            const res = await bridge.test(collectConfigPayload());
            if (!res.ok) {
                showMessage(res.error || "连接测试失败", 6000, "error");
            } else {
                const ids = res.repoIDs || [];
                showRepositories(ids);
                showMessage(ids.length ? `连接成功，找到 ${ids.length} 个仓库。` : "连接成功，当前前缀下未找到仓库。");
            }
        } catch (error) {
            showMessage(`连接测试失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
        } finally {
            actionBusy = false;
            await refreshStatus();
        }
    });

    const saveConfig = async (payload: ReturnType<typeof collectConfigPayload>) => {
        if (actionBusy || historyBusy || !beginYouthOSSConfigure()) {
            showMessage("正在读取历史或执行同步，请稍后再保存。");
            return;
        }
        actionBusy = true;
        pauseDailyBackupForConfig(true);
        let switched = false;
        if (latestState) {
            render(latestState);
        }
        try {
            const res = await bridge.configure(payload);
            if (!res.ok) {
                if (res.repoIDs?.length) {
                    showRepositories(res.repoIDs);
                }
                showMessage(res.error || "保存配置失败", 6000, "error");
            } else {
                switched = latestState?.config?.repoID !== res.config?.repoID;
                snapshots = [];
                ossChosen = {};
                showRepositories([]);
                akInput.value = "";
                skInput.value = "";
                passInput.value = "";
                formHydrated = false;
                historyLoadedOnce = false;
                showMessage(res.message || "云端备份配置已保存", res.createdNewVault ? 9000 : 4000);
            }
        } catch (error) {
            showMessage(`保存配置失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
        } finally {
            endYouthOSSConfigure(switched);
            pauseDailyBackupForConfig(false);
            actionBusy = false;
            await refreshStatus();
            await refreshYouthOSSSyncStatus();
        }
    };

    saveBtn.addEventListener("click", () => {
        const payload = collectConfigPayload();
        const current = latestState?.config?.repoID;
        if (current && payload.repoID && current !== payload.repoID) {
            if (!payload.passphrase) {
                showMessage("请输入目标仓库的恢复密码。", 6000, "error");
                return;
            }
            confirmDialog({
                title: "切换云端仓库",
                text: `将从 ${escapeHtml(current)} 切换到 ${escapeHtml(payload.repoID)}。本机笔记会保留，后续同步会将本机数据与目标仓库合并。若已开启自动同步，切换后会继续自动同步。`,
                confirmLabel: "解锁并切换",
                confirm: async () => {
                    await saveConfig(payload);
                },
            });
            return;
        }
        void saveConfig(payload);
    });

    backupBtn.addEventListener("click", async () => {
        if (actionBusy) {
            return;
        }
        actionBusy = true;
        try {
            const res = await bridge.start(bridge.isAndroid ? "Android 手动增量备份" : "Windows 手动增量备份");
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
        if (bridge.isAndroid) {
            actionBusy = true;
            try {
                const res = await bridge.exportRecovery();
                if (!res.ok) {
                    showMessage(res.error || "导出离线恢复密钥失败", 6000, "error");
                } else {
                    showMessage(res.message || "离线恢复密钥已导出。", 8000);
                }
            } catch (error) {
                showMessage(`导出失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
            } finally {
                actionBusy = false;
                await refreshStatus();
            }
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
            const res = await bridge.exportRecovery(dialog.filePath);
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
        showMessage("请在桌面端或 Android 客户端导出离线恢复密钥。", 5000, "error");
        /// #endif
    });

    clearIsolationBtn.addEventListener("click", () => {
        if (actionBusy) {
            return;
        }
        confirmDialog({
            title: "解除同步隔离",
            text: "确认你已核对完当前恢复工作空间中的笔记、图片与账本数据吗？解除隔离后，应用将允许当前工作空间重新执行 OSS 同步。",
            confirmLabel: "确认解除隔离",
            confirm: async () => {
                actionBusy = true;
                try {
                    const res = await bridge.clearIsolation();
                    if (!res.ok) {
                        showMessage(res.error || "解除隔离失败", 6000, "error");
                        return false;
                    }
                    showMessage(res.message || "已解除同步隔离。", 6000);
                    return true;
                } catch (error) {
                    showMessage(`解除隔离失败：${error instanceof Error ? error.message : String(error)}`, 6000, "error");
                    return false;
                } finally {
                    actionBusy = false;
                    await refreshStatus();
                    await refreshYouthOSSSyncStatus();
                }
            },
        });
    });

    refreshHistoryBtn.addEventListener("click", () => {
        void loadHistory();
    });

    filterSelect.addEventListener("change", () => {
        void loadHistory();
    });

    historyListEl.addEventListener("click", async (event) => {
        const del = (event.target as HTMLElement).closest<HTMLButtonElement>("[data-delete-idx]");
        if (del) {
            const item = snapshots[Number(del.dataset.deleteIdx)];
            const repo = policyRepo;
            if (item && !actionBusy) {
                confirmDialog({
                    title: "永久删除这份云端备份？",
                    text: `${item.deviceName || item.deviceID} · ${formatWhen(item.createdAt, "未知时间")}。此操作不可撤销。共用数据和本地笔记会保留，请确认所有设备均已升级。`,
                    confirmLabel: "永久删除",
                    confirm: () => manage("delete", repo, item),
                });
            }
            return;
        }
        const btn = (event.target as HTMLElement).closest<HTMLButtonElement>("[data-cloud-restore-idx]");
        if (!btn || actionBusy || latestState?.running || latestState?.restoreRunning) {
            return;
        }
        const snap = snapshots[Number(btn.dataset.cloudRestoreIdx)];
        if (!snap) {
            return;
        }
        if (bridge.isAndroid) {
            confirmDialog({
                title: "确认隔离恢复历史快照",
                text: `将把 ${formatWhen(snap.createdAt, "未知时间")}（${snap.deviceName || snap.deviceID}，${snap.fileCount} 文件 / ${formatBytes(snap.totalSize)}）恢复到手机应用存储下的独立新目录（restored-${snap.snapshotID}）。\n\n恢复不会修改当前正在使用的工作空间，且恢复副本默认禁止自动同步。`,
                confirmLabel: "开始恢复",
                confirm: async () => {
                    actionBusy = true;
                    try {
                        const res = await bridge.restoreStart(snap.deviceID, snap.snapshotID, "", passInput.value, "");
                        if (!res.ok) {
                            showMessage(res.error || "启动隔离恢复失败", 7000, "error");
                            return false;
                        }
                        render(res);
                        return true;
                    } catch (error) {
                        showMessage(`启动恢复失败：${error instanceof Error ? error.message : String(error)}`, 7000, "error");
                        return false;
                    } finally {
                        actionBusy = false;
                        await refreshStatus();
                    }
                },
            });
            return;
        }
        /// #if !BROWSER
        const result = await ipcRenderer.invoke(Constants.SIYUAN_GET, {
            cmd: "showOpenDialog",
            title: "选择用于隔离恢复的空目录（可先新建文件夹）",
            properties: ["openDirectory", "createDirectory"],
        });
        if (result.canceled || !result.filePaths || result.filePaths.length === 0) {
            return;
        }
        const targetDir = result.filePaths[0];
        confirmDialog({
            title: "确认隔离恢复历史快照",
            text: `将把 ${formatWhen(snap.createdAt, "未知时间")}（${snap.deviceName || snap.deviceID}，${snap.fileCount} 文件 / ${formatBytes(snap.totalSize)}）恢复到独立空目录：\n${targetDir}\n\n恢复不会修改当前正在使用的工作空间，且恢复副本默认禁止自动同步。`,
            confirmLabel: "开始恢复",
            confirm: async () => {
                actionBusy = true;
                try {
                    const res = await bridge.restoreStart(snap.deviceID, snap.snapshotID, targetDir, passInput.value, "");
                    if (!res.ok) {
                        showMessage(res.error || "启动隔离恢复失败", 7000, "error");
                        return false;
                    }
                    render(res);
                    return true;
                } catch (error) {
                    showMessage(`启动恢复失败：${error instanceof Error ? error.message : String(error)}`, 7000, "error");
                    return false;
                } finally {
                    actionBusy = false;
                    await refreshStatus();
                }
            },
        });
        /// #else
        showMessage("请在桌面端或 Android 客户端执行隔离恢复。", 5000, "error");
        /// #endif
    });

    void refreshStatus();
    const timer = window.setInterval(() => {
        if (!block.isConnected) {
            window.clearInterval(timer);
            return;
        }
        const revision = renderDaily();
        if (dailyRevision !== revision || latestState?.running || latestState?.restoreRunning) {
            if (dailyRevision !== revision) {
                historyLoadedOnce = false;
                dailyRevision = revision;
            }
            void refreshStatus();
        }
    }, 1000);
};

export const registerYouthCloudBackupGroup = (tab: SettingTabBuilder) => {
    const group = tab.group("youthCloudBackup", "云端加密备份（阿里云 OSS）");
    group.slot({
        key: "youthCloudBackup",
        keywords: ["自动加密备份", "自动备份", "定时备份", "每周备份", "云端备份", "阿里云", "OSS", "增量备份", "加密备份", "恢复密钥", "续传", "历史快照", "恢复", "隔离"],
        html: () => `<div class="b3-label config-item" id="youthCloudBackupBlock">
    <div class="fn__none" id="youthCloudIsolationBanner">
        <div class="fn__flex">
            <div class="fn__flex-1">
                <b class="ft__error">恢复副本同步隔离中</b>
                <div class="b3-label__text ft__breakword" id="youthCloudIsolationText"></div>
            </div>
            <div class="fn__space"></div>
            <button class="b3-button b3-button--outline fn__flex-center" id="youthCloudClearIsolationBtn">解除同步隔离</button>
        </div>
        <div class="fn__hr"></div>
    </div>
    <div id="youthOSSSyncSection">
        <div class="fn__flex">
            <div class="fn__flex-1">
                <b>阿里云 OSS 自动双向同步（电脑 ↔ 手机）</b>
                <div class="b3-label__text ft__breakword" id="youthOSSSyncStatus" role="status">正在检查阿里云 OSS 双向同步状态……</div>
                <div class="fn__hr--small"></div>
                <label class="fn__flex fn__flex-center">
                    <input class="b3-switch" id="youthOSSAutoEnabled" type="checkbox">
                    <div class="fn__space"></div>
                    <span class="b3-label__text">启用 OSS 自动双向同步（支持笔记、图片与账本按行自动合并，无删除权限即可安全并发）</span>
                </label>
                <div class="fn__hr--small"></div>
                <label class="fn__flex fn__flex-center fn__none" id="youthOSSWifiOnlyRow">
                    <input class="b3-switch" id="youthOSSWifiOnly" type="checkbox" checked>
                    <div class="fn__space"></div>
                    <span class="b3-label__text">仅在 Wi-Fi 下自动同步（手动点击「立即云端同步」不受限）</span>
                </label>
            </div>
            <div class="fn__space"></div>
            <button class="b3-button fn__flex-center" id="youthOSSSyncNowBtn" disabled>立即云端同步</button>
        </div>
        <div id="youthOSSSyncConflicts"></div>
        <div class="fn__hr"></div>
    </div>
    <div class="fn__flex">
        <div class="fn__flex-1">
            <b>云端加密增量备份（阿里云 OSS）</b>
            <div class="b3-label__text ft__breakword" id="youthCloudBackupStatus" role="status">正在读取云端备份状态……</div>
            <div class="b3-label__text ft__breakword" id="youthCloudBackupDetail"></div>
            <div class="b3-label__text ft__breakword fn__none" id="youthCloudRestoreStatus" role="status"></div>
        </div>
        <div class="fn__space"></div>
        <button class="b3-button fn__flex-center" id="youthCloudBackupBtn" disabled>立即备份</button>
    </div>
    <div class="fn__hr--small"></div>
    <div class="fn__flex fn__flex-center" style="flex-wrap:wrap;gap:8px">
        <label class="fn__flex fn__flex-center">
            <input class="b3-switch" type="checkbox" id="youthDailyEnabled" disabled>
            <div class="fn__space"></div>
            <span>自动加密备份</span>
        </label>
        <select class="b3-select" id="youthDailyInterval" aria-label="自动备份频率">
            ${AUTO_BACKUP_INTERVAL_OPTIONS.map(opt => `<option value="${opt.days}">${opt.label}</option>`).join("")}
        </select>
        <input class="b3-text-field" type="time" id="youthDailyTime" aria-label="自动备份时间">
    </div>
    <label class="fn__flex fn__flex-center fn__none">
        <input class="b3-switch" type="checkbox" id="youthDailyWifi" checked>
        <div class="fn__space"></div>
        <span class="b3-label__text">仅在 Wi-Fi 下自动备份</span>
    </label>
    <div class="b3-label__text ft__breakword" id="youthDailyStatus" role="status"></div>
    <div class="fn__hr"></div>
    <div class="fn__flex" style="flex-wrap:wrap;gap:10px">
        <label class="fn__flex-1" style="display:flex;flex-direction:column;gap:4px;min-width:160px">
            <span class="ft__smaller ft__on-surface">区域（Region）</span>
            <input class="b3-text-field fn__block" id="youthCloudRegion" placeholder="如 cn-chengdu">
        </label>
        <label class="fn__flex-1" style="display:flex;flex-direction:column;gap:4px;min-width:200px">
            <span class="ft__smaller ft__on-surface">Endpoint（访问域名）</span>
            <input class="b3-text-field fn__block" id="youthCloudEndpoint" placeholder="如 oss-cn-chengdu.aliyuncs.com">
        </label>
        <label class="fn__flex-1" style="display:flex;flex-direction:column;gap:4px;min-width:160px">
            <span class="ft__smaller ft__on-surface">Bucket 名称</span>
            <input class="b3-text-field fn__block" id="youthCloudBucket" placeholder="私有 Bucket 名称">
        </label>
    </div>
    <div class="fn__hr"></div>
    <div class="fn__flex" style="flex-wrap:wrap;gap:10px">
        <label class="fn__flex-1" style="display:flex;flex-direction:column;gap:4px;min-width:220px">
            <span class="ft__smaller ft__on-surface">AccessKey ID</span>
            <input class="b3-text-field fn__block" id="youthCloudAK" type="password" autocomplete="off" placeholder="专用 RAM 子账号 AccessKey ID">
        </label>
        <label class="fn__flex-1" style="display:flex;flex-direction:column;gap:4px;min-width:220px">
            <span class="ft__smaller ft__on-surface">AccessKey Secret</span>
            <input class="b3-text-field fn__block" id="youthCloudSK" type="password" autocomplete="off" placeholder="专用 RAM 子账号 AccessKey Secret">
        </label>
    </div>
    <div class="fn__hr"></div>
    <div class="fn__flex" style="flex-wrap:wrap;gap:10px">
        <label class="fn__flex-1" style="display:flex;flex-direction:column;gap:4px;min-width:220px">
            <span class="ft__smaller ft__on-surface">恢复密码</span>
            <input class="b3-text-field fn__block" id="youthCloudPassphrase" type="password" autocomplete="off" placeholder="用于封装 / 解锁云端主密钥">
        </label>
        <label class="fn__flex-1" style="display:flex;flex-direction:column;gap:4px;min-width:220px">
            <span class="ft__smaller ft__on-surface">对象前缀（可选）</span>
            <input class="b3-text-field fn__block" id="youthCloudPrefix" placeholder="正式留空（默认 youthlite-backup）">
        </label>
    </div>
    <div class="fn__hr"></div>
    <label style="display:flex;flex-direction:column;gap:4px">
        <span class="ft__smaller ft__on-surface">仓库 ID</span>
        <input class="b3-text-field fn__block" id="youthCloudRepoID" placeholder="留空自动查找">
    </label>
    <select class="b3-select fn__block fn__none" id="youthCloudRepoSelect" aria-label="选择已有云端仓库"></select>
    <div class="b3-label__text">双端请使用同一仓库 ID。留空时自动查找，发现多个仓库时请先选择。首次使用且没有仓库时才会自动创建。</div>
    <div class="fn__hr"></div>
    <div class="fn__flex">
        <button class="b3-button b3-button--outline" id="youthCloudTestBtn" disabled>查找仓库</button>
        <div class="fn__space"></div>
        <button class="b3-button b3-button--outline" id="youthCloudSaveBtn" disabled>保存并初始化 / 解锁</button>
        <div class="fn__space"></div>
        <button class="b3-button b3-button--outline" id="youthCloudExportRecoveryBtn" disabled>导出离线恢复密钥</button>
    </div>
    <div class="b3-label__text">独立于原生快照运行。请使用最小权限 RAM 子账号；恢复密码与离线恢复密钥同时遗失将无法解密云端备份。</div>
    <div class="fn__hr"></div>
    <div class="fn__flex">
        <b class="fn__flex-1 fn__flex-center">备份保留与空间管理</b>
        <button class="b3-button b3-button--outline" id="youthInspect" disabled>统计空间</button>
    </div>
    <div class="b3-label__text" id="youthSpace" role="status"></div>
    <div class="fn__hr"></div>
    <div style="display:flex;align-items:center;flex-wrap:wrap;gap:8px">
        <label>保留天数 <input id="youthDays" class="b3-text-field" style="width:84px" type="number" min="0" max="36500" required disabled></label>
        <label>每设备份数 <input id="youthCount" class="b3-text-field" style="width:84px" type="number" min="0" max="10000" required disabled></label>
        <button class="b3-button b3-button--outline" id="youthSaveLimits" disabled>保存规则</button>
    </div>
    <div class="b3-label__text">0 表示不限，两项均为 0 时关闭自动清理。备份或无变更检查成功后，任一超限即清理，每台设备至少保留最新一份。规则由本仓库所有设备共用。</div>
    <div class="b3-label__text">清理前会下载校验各设备最新备份，产生 OSS 读取流量。请先将所有设备升级至第 38 版或更新版本。</div>
    <div class="b3-label__text" role="status" id="youthLimitsStatus"></div>
    <div class="fn__hr"></div>
    <div class="fn__flex">
        <b class="fn__flex-1 fn__flex-center">云端备份历史与隔离恢复</b>
        <select class="b3-select" id="youthCloudHistoryFilter" aria-label="按设备筛选云端备份历史">
            <option value="all">全部设备</option>
            <option value="current">当前设备</option>
            <option value="windows">Windows</option>
            <option value="android">Android</option>
        </select>
        <div class="fn__space"></div>
        <button class="b3-button b3-button--outline" id="youthCloudRefreshHistoryBtn" disabled>刷新历史</button>
    </div>
    <div class="fn__hr"></div>
    <div id="youthCloudHistoryList">
        <div class="b3-label__text">解锁云端加密仓库后可查看各设备历史快照。</div>
    </div>
</div>`,
        afterMount: mountYouthCloudBackup,
    });
};
