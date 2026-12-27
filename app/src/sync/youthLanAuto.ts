import {fetchSyncPost} from "../util/fetch";
import {setStorageVal} from "../protyle/util/compatibility";
import {showMessage} from "../dialog/message";

export type TLANConflict = {Path: string; Backup: string; Ticket: string; Rows: string[]};
export type TLANResult = {
    Upserts: number;
    Removes: number;
    Conflicts?: string[] | null;
    Uploaded: number;
    Downloaded: number;
    Merged?: string[] | null;
    Blocked?: TLANConflict[] | null;
    Error?: string;
};
export type TLANPairInfo = {ok?: boolean; imported?: boolean; paused?: boolean; address?: string; error?: string};
export type TLANRecovery = {base?: TLedgerDoc; local?: TLedgerDoc; remote?: TLedgerDoc; Error?: string};
export type TLedgerColumn = {key?: {type?: string; name?: string}; values?: Array<any>};
export type TLedgerDoc = {keyValues?: TLedgerColumn[]};
export type TLANTrigger = "auto" | "manual";

export type TLANState = {
    running: boolean;
    autoEnabled: boolean;
    trigger?: TLANTrigger;
    pair?: TLANPairInfo;
    pairChecked: boolean;
    lastAttemptAt?: number;
    lastSuccessAt?: number;
    lastError?: string;
    lastSummary?: string;
    blocked?: TLANConflict[] | null;
    consecutiveFailures: number;
    nextAttemptAt?: number;
};

type TLANBridge = {
    pairStatus(): Promise<TLANPairInfo>;
    importPair(content: string): Promise<TLANPairInfo>;
    sync(decisions: string[]): Promise<TLANResult>;
    readRecovery(ticket: string): Promise<TLANRecovery>;
};

const STORAGE_KEY = "youthLanSyncAutoState";
const AUTO_INTERVAL_MS = 60_000;
const MAX_RETRY_DELAY_MS = 5 * 60_000;

const listeners = new Set<(state: TLANState) => void>();
let started = false;
let timer: number | undefined;
let lastNotifiedError = "";
let lastNotifiedBlocked = "";
let state: TLANState = {
    running: false,
    autoEnabled: true,
    pairChecked: false,
    consecutiveFailures: 0,
};

type TLANPendingResolver = {
    resolve: (raw: string) => void;
    reject: (reason?: any) => void;
    timer: number;
};

const androidLanPending = new Map<string, TLANPendingResolver>();
let androidLanReqSeq = 0;

const callAndroidLanSyncAsync = (decisionsJson: string, timeoutMs = 120_000): Promise<string> => {
    if (!window.__youthLanSyncResolve) {
        window.__youthLanSyncResolve = (reqId: string, payload: string) => {
            const pending = androidLanPending.get(reqId);
            if (!pending) {
                return;
            }
            androidLanPending.delete(reqId);
            window.clearTimeout(pending.timer);
            pending.resolve(payload);
        };
    }
    return new Promise<string>((resolve, reject) => {
        const reqId = `lan_${Date.now()}_${++androidLanReqSeq}`;
        const timerId = window.setTimeout(() => {
            if (androidLanPending.delete(reqId)) {
                reject(new Error("Android 局域网同步请求超时"));
            }
        }, timeoutMs);
        androidLanPending.set(reqId, {resolve, reject, timer: timerId});
        try {
            window.JSAndroid.lanSyncWorkspaceAsync!(reqId, decisionsJson);
        } catch (err) {
            if (androidLanPending.delete(reqId)) {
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
            state.autoEnabled = typeof saved.autoEnabled === "boolean" ? saved.autoEnabled : true;
        }
    } catch (error) {
        // 本地显示状态损坏时不影响同步。
    }
};

const persistState = () => {
    if (!window.siyuan.storage) {
        window.siyuan.storage = {};
    }
    const saved = {
        lastSuccessAt: state.lastSuccessAt,
        lastSummary: state.lastSummary,
        autoEnabled: state.autoEnabled,
    };
    window.siyuan.storage[STORAGE_KEY] = saved;
    setStorageVal(STORAGE_KEY, saved);
};

const notify = () => {
    for (const listener of listeners) {
        try {
            listener(state);
        } catch (error) {
            console.error("youth LAN sync listener failed", error);
        }
    }
};

const publish = (patch: Partial<TLANState>) => {
    state = {...state, ...patch};
    notify();
};

export const getYouthLanState = () => state;

export const subscribeYouthLan = (listener: (state: TLANState) => void) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
};

const parseBridgeResult = <T>(raw: string): T => {
    try {
        return JSON.parse(raw) as T;
    } catch (error) {
        throw new Error("局域网同步返回数据无法解析", {cause: error});
    }
};

const postDesktopLAN = async (url: string, data: Record<string, any>): Promise<string> => {
    const response = await fetchSyncPost(url, data);
    if (!response || response.code !== 0) {
        throw new Error(response?.msg || "局域网同步请求失败");
    }
    return typeof response.data === "string" ? response.data : JSON.stringify(response.data);
};

export const setYouthLanAutoEnabled = (enabled: boolean) => {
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
            lastError: undefined,
            consecutiveFailures: 0,
            nextAttemptAt: undefined,
        };
        persistState();
        notify();
        return;
    }
    state = {
        ...state,
        autoEnabled: true,
        lastError: undefined,
        consecutiveFailures: 0,
    };
    persistState();
    notify();
    if (started) {
        scheduleNext(1000);
    }
};

const mobileBridge = (): TLANBridge | null => {
    const bridge = window.JSAndroid;
    if (!bridge?.lanPairStatus || !bridge.lanImportPair || (!bridge.lanSyncWorkspaceAsync && !bridge.lanSyncWorkspace) || !bridge.lanReadRecovery) {
        return null;
    }
    return {
        pairStatus: async () => parseBridgeResult<TLANPairInfo>(bridge.lanPairStatus!()),
        importPair: async (content) => parseBridgeResult<TLANPairInfo>(bridge.lanImportPair!(content)),
        sync: async (decisions) => {
            const payload = JSON.stringify(decisions);
            if (bridge.lanSyncWorkspaceAsync) {
                return parseBridgeResult<TLANResult>(await callAndroidLanSyncAsync(payload));
            }
            return parseBridgeResult<TLANResult>(bridge.lanSyncWorkspace!(payload));
        },
        readRecovery: async (ticket) => parseBridgeResult<TLANRecovery>(bridge.lanReadRecovery!(ticket)),
    };
};

const desktopBridge: TLANBridge = {
    pairStatus: async () => parseBridgeResult<TLANPairInfo>(await postDesktopLAN("/api/sync/youthLanPairStatus", {})),
    importPair: async (content) => parseBridgeResult<TLANPairInfo>(await postDesktopLAN("/api/sync/youthLanImportPair", {content})),
    sync: async (decisions) => parseBridgeResult<TLANResult>(await postDesktopLAN("/api/sync/youthLanSync", {decisionsJson: JSON.stringify(decisions)})),
    readRecovery: async (ticket) => parseBridgeResult<TLANRecovery>(await postDesktopLAN("/api/sync/youthLanReadRecovery", {ticket})),
};

export const getYouthLanBridge = (): TLANBridge => mobileBridge() || desktopBridge;

export const refreshYouthLanPair = async () => {
    try {
        const pair = await getYouthLanBridge().pairStatus();
        publish({pair, pairChecked: true});
        return pair;
    } catch (error) {
        const pair = {ok: false, error: errorText(error)};
        publish({pair, pairChecked: true});
        return pair;
    }
};

export const importYouthLanPair = async (content: string) => {
    try {
        const result = await getYouthLanBridge().importPair(content);
        if (!result.ok) {
            return result;
        }
        await refreshYouthLanPair();
        if (started) {
            scheduleNext(1000);
        }
        return result;
    } catch (error) {
        return {ok: false, error: errorText(error)};
    }
};

export const readYouthLanRecovery = (ticket: string) => getYouthLanBridge().readRecovery(ticket);

const describeSuccess = (result: TLANResult): string => {
    const messages = [`上传 ${result.Uploaded} 字节，下载 ${result.Downloaded} 字节，接收更新 ${result.Upserts} 项，删除 ${result.Removes} 项。`];
    if (result.Merged?.length) {
        messages.push(`已按行合并 ${result.Merged.length} 个账本。`);
    }
    if (result.Conflicts?.length) {
        messages.push(`另有 ${result.Conflicts.length} 项文档或附件冲突，请在数据历史中查看。`);
    }
    return messages.join("");
};

const applyFailure = (trigger: TLANTrigger, error: string) => {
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
        showMessage(`局域网自动同步失败：${error}`, 6000, "error");
    }
    if (trigger === "manual") {
        lastNotifiedError = "";
    }
};

/** 自动或手动执行一次同步。同一时刻只允许一个同步任务。 */
export const runYouthLanSync = async (trigger: TLANTrigger, decisions: string[] = []): Promise<TLANResult | null> => {
    if (state.running) {
        return null;
    }
    state = {
        ...state,
        running: true,
        trigger,
        lastAttemptAt: Date.now(),
        lastError: undefined,
        nextAttemptAt: undefined,
    };
    if (timer !== undefined) {
        window.clearTimeout(timer);
        timer = undefined;
    }
    notify();
    let result: TLANResult;
    try {
        result = await getYouthLanBridge().sync(decisions);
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
            lastError: undefined,
            consecutiveFailures: 1,
        };
        persistState();
        notify();
        const blockedKey = blocked.map((item) => item.Ticket).join(",");
        if (trigger === "auto" && blockedKey !== lastNotifiedBlocked) {
            lastNotifiedBlocked = blockedKey;
            const tab = mobileBridge() ? "账号同步" : "数据仓库";
            showMessage(`局域网同步发现 ${blocked.length} 个账本冲突，请在「设置 → ${tab} → 局域网同步（电脑）」选择采用版本。`, 8000, "error");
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
    if (state.running) {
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
    const bridge = getYouthLanBridge();
    let pair: TLANPairInfo;
    try {
        pair = await bridge.pairStatus();
    } catch (error) {
        applyFailure("auto", errorText(error));
        scheduleNext();
        return;
    }
    if (!pair.ok) {
        applyFailure("auto", pair.error || "读取配对状态失败");
        scheduleNext();
        return;
    }
    publish({pair, pairChecked: true});
    if (!pair.imported || pair.paused) {
        scheduleNext(AUTO_INTERVAL_MS);
        return;
    }
    await runYouthLanSync("auto");
    scheduleNext();
};

/** 应用就绪后启动：打开/切回、网络恢复和前台定时都会触发检查。 */
export const startYouthLanAutoSync = () => {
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
        scheduleNext(800);
    };
    document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "visible") {
            wakeIfReady(true);
        }
    });
    window.addEventListener("online", () => wakeIfReady(false));
    window.addEventListener("focus", () => wakeIfReady(true));
    if (state.autoEnabled) {
        scheduleNext(1200);
    }
};
