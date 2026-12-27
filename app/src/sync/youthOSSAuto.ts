import {fetchSyncPost} from "../util/fetch";
import {setStorageVal} from "../protyle/util/compatibility";
import {showMessage} from "../dialog/message";
import {getYouthLanState, setYouthLanAutoEnabled, type TLANConflict, type TLANRecovery} from "./youthLanAuto";

export type TOSSSyncResult = {
    Upserts: number;
    Removes: number;
    Conflicts?: string[] | null;
    Uploaded: number;
    Downloaded: number;
    UploadChunks?: number;
    DownloadChunks?: number;
    HeadSeq?: number;
    HeadIndexID?: string;
    RetryCount?: number;
    Merged?: string[] | null;
    Blocked?: TLANConflict[] | null;
    Error?: string;
};

export type TOSSSyncStatusInfo = {
    ok?: boolean;
    supported?: boolean;
    configured?: boolean;
    vaultUnlocked?: boolean;
    isolated?: boolean;
    onWifi?: boolean;
    repoID?: string;
    headSeq?: number;
    lastSyncAt?: number;
    error?: string;
};

export type TOSSSyncTrigger = "auto" | "manual";

export type TOSSSyncState = {
    running: boolean;
    autoEnabled: boolean;
    wifiOnly: boolean;
    trigger?: TOSSSyncTrigger;
    status?: TOSSSyncStatusInfo;
    statusChecked: boolean;
    wifiPaused?: boolean;
    lastAttemptAt?: number;
    lastSuccessAt?: number;
    lastError?: string;
    lastSummary?: string;
    headSeq?: number;
    blocked?: TLANConflict[] | null;
    consecutiveFailures: number;
    nextAttemptAt?: number;
};

type TOSSSyncBridge = {
    isAndroid: boolean;
    status(): Promise<TOSSSyncStatusInfo>;
    sync(decisions: string[]): Promise<TOSSSyncResult>;
    readRecovery(ticket: string): Promise<TLANRecovery>;
};

const STORAGE_KEY = "youthOSSSyncAutoState";
const AUTO_INTERVAL_MS = 90_000;
const MAX_RETRY_DELAY_MS = 10 * 60_000;

const listeners = new Set<(state: TOSSSyncState) => void>();
let started = false;
let configuring = false;
let timer: number | undefined;
let lastNotifiedError = "";
let lastNotifiedBlocked = "";

let state: TOSSSyncState = {
    running: false,
    autoEnabled: false,
    wifiOnly: true,
    statusChecked: false,
    consecutiveFailures: 0,
};

type TOSSPendingResolver = {
    resolve: (raw: string) => void;
    reject: (reason?: any) => void;
    timer: number;
};

const androidOSSPending = new Map<string, TOSSPendingResolver>();
let androidOSSReqSeq = 0;

const callAndroidOSSSyncAsync = (decisionsJson: string, timeoutMs = 180_000): Promise<string> => {
    if (!window.__youthOSSSyncResolve) {
        window.__youthOSSSyncResolve = (reqId: string, payload: string) => {
            const pending = androidOSSPending.get(reqId);
            if (!pending) {
                return;
            }
            androidOSSPending.delete(reqId);
            window.clearTimeout(pending.timer);
            pending.resolve(payload);
        };
    }
    return new Promise<string>((resolve, reject) => {
        const reqId = `oss_${Date.now()}_${++androidOSSReqSeq}`;
        const timerId = window.setTimeout(() => {
            if (androidOSSPending.delete(reqId)) {
                reject(new Error("Android 阿里云 OSS 同步请求超时"));
            }
        }, timeoutMs);
        androidOSSPending.set(reqId, {resolve, reject, timer: timerId});
        try {
            window.JSAndroid.ossSyncWorkspaceAsync!(reqId, decisionsJson);
        } catch (err) {
            if (androidOSSPending.delete(reqId)) {
                window.clearTimeout(timerId);
            }
            reject(err);
        }
    });
};

const errorText = (error: unknown): string => {
    if (error instanceof Error) {
        return error.message || "未知错误";
    }
    return String(error || "未知错误");
};

const loadSavedState = () => {
    try {
        const saved = window.siyuan.storage?.[STORAGE_KEY];
        if (saved && typeof saved === "object") {
            state.lastSuccessAt = typeof saved.lastSuccessAt === "number" ? saved.lastSuccessAt : undefined;
            state.lastSummary = typeof saved.lastSummary === "string" ? saved.lastSummary : undefined;
            state.headSeq = typeof saved.headSeq === "number" ? saved.headSeq : undefined;
            state.autoEnabled = typeof saved.autoEnabled === "boolean" ? saved.autoEnabled : false;
            state.wifiOnly = typeof saved.wifiOnly === "boolean" ? saved.wifiOnly : true;
        }
    } catch (error) {
        // 本地状态损坏时不阻断同步功能。
    }
};

const persistState = () => {
    if (!window.siyuan.storage) {
        window.siyuan.storage = {};
    }
    const saved = {
        lastSuccessAt: state.lastSuccessAt,
        lastSummary: state.lastSummary,
        headSeq: state.headSeq,
        autoEnabled: state.autoEnabled,
        wifiOnly: state.wifiOnly,
    };
    window.siyuan.storage[STORAGE_KEY] = saved;
    setStorageVal(STORAGE_KEY, saved);
};

const notify = () => {
    for (const listener of listeners) {
        try {
            listener(state);
        } catch (error) {
            console.error("youth OSS sync listener failed", error);
        }
    }
};

const publish = (patch: Partial<TOSSSyncState>) => {
    state = {...state, ...patch};
    notify();
};

export const getYouthOSSSyncState = () => state;

export const subscribeYouthOSSSync = (listener: (state: TOSSSyncState) => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
};

const parseBridgeResult = <T>(raw: string): T => {
    try {
        return JSON.parse(raw) as T;
    } catch (error) {
        throw new Error("阿里云 OSS 同步返回数据无法解析", {cause: error});
    }
};

const postDesktopOSS = async (url: string, data: Record<string, any>): Promise<string> => {
    const response = await fetchSyncPost(url, data);
    if (!response || response.code !== 0) {
        throw new Error(response?.msg || "阿里云 OSS 同步接口调用失败");
    }
    return typeof response.data === "string" ? response.data : JSON.stringify(response.data);
};

const mobileBridge = (): TOSSSyncBridge | null => {
    const bridge = window.JSAndroid;
    if (!bridge?.ossSyncStatus || !bridge.ossSyncWorkspaceAsync || !bridge.ossSyncReadRecovery) {
        return null;
    }
    return {
        isAndroid: true,
        status: async () => parseBridgeResult<TOSSSyncStatusInfo>(bridge.ossSyncStatus!()),
        sync: async (decisions) => parseBridgeResult<TOSSSyncResult>(await callAndroidOSSSyncAsync(JSON.stringify(decisions))),
        readRecovery: async (ticket) => parseBridgeResult<TLANRecovery>(bridge.ossSyncReadRecovery!(ticket)),
    };
};

const desktopBridge: TOSSSyncBridge = {
    isAndroid: false,
    status: async () => parseBridgeResult<TOSSSyncStatusInfo>(await postDesktopOSS("/api/sync/youthOSSSyncStatus", {})),
    sync: async (decisions) => parseBridgeResult<TOSSSyncResult>(await postDesktopOSS("/api/sync/youthOSSSyncRun", {decisionsJson: JSON.stringify(decisions)})),
    readRecovery: async (ticket) => parseBridgeResult<TLANRecovery>(await postDesktopOSS("/api/sync/youthOSSSyncReadRecovery", {ticket})),
};

export const getYouthOSSSyncBridge = (): TOSSSyncBridge => mobileBridge() || desktopBridge;

export const beginYouthOSSConfigure = () => {
    if (state.running || configuring) {
        return false;
    }
    configuring = true;
    return true;
};

export const endYouthOSSConfigure = (switched: boolean) => {
    configuring = false;
    if (switched) {
        lastNotifiedBlocked = "";
        lastNotifiedError = "";
        publish({
            status: undefined, statusChecked: false, blocked: undefined,
            headSeq: undefined, lastSuccessAt: undefined, lastSummary: undefined,
            lastError: undefined, consecutiveFailures: 0, nextAttemptAt: undefined,
        });
        persistState();
        scheduleNext();
    }
};

export const refreshYouthOSSSyncStatus = async () => {
    try {
        const info = await getYouthOSSSyncBridge().status();
        publish({
            status: info,
            statusChecked: true,
            headSeq: info.headSeq || state.headSeq,
            lastSuccessAt: state.lastSuccessAt || info.lastSyncAt,
        });
        return info;
    } catch (error) {
        const info = {ok: false, error: errorText(error)};
        publish({status: info, statusChecked: true});
        return info;
    }
};

export const readYouthOSSSyncRecovery = (ticket: string) => getYouthOSSSyncBridge().readRecovery(ticket);

export const setYouthOSSAutoEnabled = (enabled: boolean) => {
    const next = Boolean(enabled);
    if (state.autoEnabled === next) {
        return;
    }
    if (!next) {
        if (timer !== undefined) {
            window.clearTimeout(timer);
            timer = undefined;
        }
        lastNotifiedError = "";
        state = {
            ...state,
            autoEnabled: false,
            wifiPaused: false,
            lastError: undefined,
            consecutiveFailures: 0,
            nextAttemptAt: undefined,
        };
        persistState();
        notify();
        return;
    }
    // 开启 OSS 自动双向同步时，自动暂停旧的局域网自动同步，避免双通道同时争抢工作空间锁。
    if (getYouthLanState().autoEnabled) {
        setYouthLanAutoEnabled(false);
        showMessage("已开启 OSS 自动双向同步，并自动暂停局域网自动同步以避免冲突。", 5000);
    }
    state = {
        ...state,
        autoEnabled: true,
        wifiPaused: false,
        lastError: undefined,
        consecutiveFailures: 0,
    };
    persistState();
    notify();
    if (started) {
        scheduleNext(1000);
    }
};

export const setYouthOSSWifiOnly = (wifiOnly: boolean) => {
    const next = Boolean(wifiOnly);
    if (state.wifiOnly === next) {
        return;
    }
    state = {...state, wifiOnly: next, wifiPaused: false};
    persistState();
    notify();
    if (started && state.autoEnabled) {
        scheduleNext(1000);
    }
};

const describeSuccess = (result: TOSSSyncResult): string => {
    const seqPart = result.HeadSeq ? `（云端版本 #${result.HeadSeq}）` : "";
    const parts: string[] = [];
    if (result.Uploaded === 0 && result.Downloaded === 0 && result.Upserts === 0 && result.Removes === 0 && !result.Merged?.length) {
        parts.push(`云端与本机一致，无需传输${seqPart}。`);
    } else {
        parts.push(`上传 ${result.Uploaded} 字节，下载 ${result.Downloaded} 字节，更新 ${result.Upserts} 项，删除 ${result.Removes} 项${seqPart}。`);
    }
    if (result.Merged?.length) {
        parts.push(`已自动按行合并 ${result.Merged.length} 个账本。`);
    }
    if (result.Conflicts?.length) {
        parts.push(`另有 ${result.Conflicts.length} 项文档或附件冲突，可在数据历史中查看。`);
    }
    return parts.join("");
};

const applyFailure = (trigger: TOSSSyncTrigger, error: string) => {
    state = {
        ...state,
        running: false,
        trigger: undefined,
        lastError: error,
        consecutiveFailures: state.consecutiveFailures + 1,
    };
    persistState();
    notify();
    if (trigger === "auto" && error !== lastNotifiedError) {
        lastNotifiedError = error;
        showMessage(`阿里云 OSS 自动同步失败：${error}`, 6000, "error");
    }
    if (trigger === "manual") {
        lastNotifiedError = "";
    }
};

export const runYouthOSSSync = async (trigger: TOSSSyncTrigger, decisions: string[] = []): Promise<TOSSSyncResult | null> => {
    if (state.running || configuring) {
        return null;
    }
    state = {
        ...state,
        running: true,
        trigger,
        wifiPaused: false,
        lastAttemptAt: Date.now(),
        lastError: undefined,
        nextAttemptAt: undefined,
    };
    if (timer !== undefined) {
        window.clearTimeout(timer);
        timer = undefined;
    }
    notify();
    let result: TOSSSyncResult;
    try {
        result = await getYouthOSSSyncBridge().sync(decisions);
    } catch (error) {
        applyFailure(trigger, errorText(error));
        scheduleNext();
        return null;
    }
    if (result.Error) {
        applyFailure(trigger, result.Error);
        scheduleNext();
        return result;
    }
    if (result.Blocked?.length) {
        const blocked = result.Blocked;
        state = {
            ...state,
            running: false,
            trigger: undefined,
            blocked,
            headSeq: result.HeadSeq || state.headSeq,
            lastError: undefined,
            consecutiveFailures: 1,
        };
        persistState();
        notify();
        const blockedKey = blocked.map((item) => item.Ticket).join(",");
        if (trigger === "auto" && blockedKey !== lastNotifiedBlocked) {
            lastNotifiedBlocked = blockedKey;
            const tab = mobileBridge() ? "账号同步" : "数据仓库";
            showMessage(`阿里云 OSS 同步发现 ${blocked.length} 个账本冲突，请在「设置 → ${tab} → 云端加密备份（阿里云 OSS）」选择采用版本。`, 8000, "error");
        }
        return result;
    }
    state = {
        ...state,
        running: false,
        trigger: undefined,
        blocked: undefined,
        lastError: undefined,
        lastSuccessAt: Date.now(),
        lastSummary: describeSuccess(result),
        headSeq: result.HeadSeq || state.headSeq,
        consecutiveFailures: 0,
    };
    lastNotifiedError = "";
    lastNotifiedBlocked = "";
    persistState();
    notify();
    scheduleNext();
    return result;
};

const scheduleNext = (overrideDelay?: number) => {
    if (!started || !state.autoEnabled) {
        if (timer !== undefined) {
            window.clearTimeout(timer);
            timer = undefined;
        }
        state.nextAttemptAt = undefined;
        return;
    }
    if (timer !== undefined) {
        window.clearTimeout(timer);
        timer = undefined;
    }
    if (document.visibilityState === "hidden") {
        state.nextAttemptAt = undefined;
        return;
    }
    let delay = overrideDelay;
    if (delay === undefined) {
        if (state.lastError) {
            delay = Math.min(AUTO_INTERVAL_MS * Math.pow(2, Math.min(state.consecutiveFailures - 1, 3)), MAX_RETRY_DELAY_MS);
        } else {
            delay = AUTO_INTERVAL_MS;
        }
    }
    state.nextAttemptAt = Date.now() + delay;
    timer = window.setTimeout(() => {
        timer = undefined;
        void autoCycle();
    }, delay);
};

const autoCycle = async () => {
    if (!state.autoEnabled) {
        return;
    }
    if (document.visibilityState === "hidden") {
        return;
    }
    if (state.running || configuring) {
        scheduleNext(5000);
        return;
    }
    if (state.blocked?.length) {
        return;
    }
    if (window.siyuan.config.readonly || window.siyuan.isPublish || window.siyuan.config.sync?.enabled) {
        scheduleNext(AUTO_INTERVAL_MS);
        return;
    }
    const bridge = getYouthOSSSyncBridge();
    let info: TOSSSyncStatusInfo;
    try {
        info = await bridge.status();
    } catch (error) {
        applyFailure("auto", errorText(error));
        scheduleNext();
        return;
    }
    if (!info.ok) {
        applyFailure("auto", info.error || "读取 OSS 同步状态失败");
        scheduleNext();
        return;
    }
    publish({status: info, statusChecked: true, headSeq: info.headSeq || state.headSeq});
    if (!info.vaultUnlocked || info.isolated) {
        scheduleNext(AUTO_INTERVAL_MS);
        return;
    }
    if (bridge.isAndroid && state.wifiOnly && info.onWifi === false) {
        publish({wifiPaused: true});
        scheduleNext(AUTO_INTERVAL_MS);
        return;
    }
    publish({wifiPaused: false});
    await runYouthOSSSync("auto");
    scheduleNext();
};

/** 应用就绪后启动：仅当用户开启 OSS 自动同步且已解锁仓库时，按低开销策略自动同步。 */
export const startYouthOSSAutoSync = () => {
    if (started || window.siyuan.config.readonly || window.siyuan.isPublish) {
        return;
    }
    started = true;
    loadSavedState();
    const wakeIfReady = (respectBackoff: boolean) => {
        if (!state.autoEnabled) {
            return;
        }
        if (respectBackoff && state.consecutiveFailures > 0 && state.nextAttemptAt && Date.now() < state.nextAttemptAt) {
            return;
        }
        scheduleNext(1200);
    };
    document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "visible") {
            wakeIfReady(true);
        }
    });
    window.addEventListener("online", () => wakeIfReady(false));
    if (state.autoEnabled) {
        scheduleNext(2000);
    }
};
