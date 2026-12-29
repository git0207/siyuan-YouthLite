import type {CloudBackupBridge} from "../config/tabs/youthCloudBackup";
import {setStorageVal} from "../protyle/util/compatibility";
import {getYouthOSSSyncBridge} from "./youthOSSAuto";

const key = "youthDailyBackup";
const minute = 60000;
const validTime = /^(?:[01]\d|2[0-3]):[0-5]\d$/;

export const AUTO_BACKUP_INTERVAL_OPTIONS = [
    {days: 1, label: "每天"},
    {days: 2, label: "每 2 天"},
    {days: 3, label: "每 3 天"},
    {days: 4, label: "每 4 天"},
    {days: 5, label: "每 5 天"},
    {days: 6, label: "每 6 天"},
    {days: 7, label: "每周"},
] as const;

export const normalizeBackupInterval = (days: unknown) => {
    const n = Number(days);
    return Number.isInteger(n) && n >= 1 && n <= 7 ? n : 1;
};

export const formatBackupInterval = (days: number) => {
    const normalized = normalizeBackupInterval(days);
    return AUTO_BACKUP_INTERVAL_OPTIONS.find(item => item.days === normalized)?.label || "每天";
};

type Settings = {enabled: boolean; time: string; intervalDays: number; wifiOnly: boolean};
let plan = {enabled: false, time: "21:00", intervalDays: 1, wifiOnly: true, since: 0, failures: 0, retryAt: 0, retryRepo: ""};
let bridge: CloudBackupBridge;
let timer: number;
let checking = false;
let activeRepo = "";
let completedDue = 0;
let completedUntil = 0;
let configuring = false;
let message = "";
let revision = 0;

export const getDailyBackup = () => ({...plan, message, revision});

const persist = () => {
    window.siyuan.storage ??= {};
    window.siyuan.storage[key] = {...plan};
    setStorageVal(key, window.siyuan.storage[key]);
};

const wake = (delay = 1000) => {
    window.clearTimeout(timer);
    if (bridge && plan.enabled) {
        timer = window.setTimeout(checkDailyBackup, delay);
    }
};

const clearRetry = () => {
    plan.failures = 0;
    plan.retryAt = 0;
    plan.retryRepo = "";
};

export const pauseDailyBackupForConfig = (paused: boolean) => {
    configuring = paused;
    if (!paused) {
        completedDue = 0;
        completedUntil = 0;
        wake();
    }
};

export const setDailyBackup = (settings: Partial<Settings>) => {
    if (settings.time !== undefined && !validTime.test(settings.time)) {
        return;
    }
    if (settings.intervalDays !== undefined) {
        const n = Number(settings.intervalDays);
        if (!Number.isInteger(n) || n < 1 || n > 7) {
            return;
        }
        settings = {...settings, intervalDays: n};
    }
    if (settings.enabled !== undefined || settings.time !== undefined || settings.intervalDays !== undefined) {
        const today = new Date(Date.now());
        plan.since = today.setHours(0, 0, 0, 0);
        clearRetry();
    }
    plan = {...plan, ...settings};
    completedDue = 0;
    completedUntil = 0;
    if (!plan.enabled) {
        activeRepo = "";
    }
    message = "";
    persist();
    wake();
};

// 只补最近一个到期时段。按本地日历推算昨天，避免跨月、跨年或夏令时影响。
const latestDue = (now: number) => {
    const [hour, minuteOfHour] = plan.time.split(":").map(Number);
    const due = new Date(now);
    due.setHours(hour, minuteOfHour, 0, 0);
    if (due.getTime() > now) {
        due.setDate(due.getDate() - 1);
    }
    return due.getTime();
};

const nextIntervalDue = (lastCheckedAt: number, intervalDays: number) => {
    const [hour, minuteOfHour] = plan.time.split(":").map(Number);
    const next = new Date(lastCheckedAt);
    next.setHours(hour, minuteOfHour, 0, 0);
    next.setDate(next.getDate() + intervalDays);
    return next.getTime();
};

const clock = (time: number) => new Date(time).toLocaleString("zh-CN", {month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit"});

export const checkDailyBackup = async () => {
    if (!bridge || checking || configuring || !plan.enabled) {
        return;
    }
    checking = true;
    let delay = minute;
    let repo = "";
    const current = plan;
    try {
        if (window.siyuan.config.readonly || window.siyuan.isPublish || (bridge.isAndroid && document.visibilityState !== "visible")) {
            return;
        }
        const now = Date.now();
        const due = latestDue(now);
        const intervalDays = normalizeBackupInterval(plan.intervalDays);
        delay = minute - now % minute;
        if (!activeRepo && ((intervalDays <= 1 && completedDue === due) || (intervalDays > 1 && now < completedUntil))) {
            return;
        }
        if (due < plan.since && !activeRepo) {
            message = "等待本次计划备份时间。";
            return;
        }
        if (!plan.retryRepo && plan.retryAt > now) {
            return;
        }
        const st = await bridge.status();
        if (current !== plan || configuring) {
            return;
        }
        if (!st.ok) {
            throw new Error(st.error || "读取备份状态失败");
        }
        repo = st.config?.repoID || "";
        if (!st.vaultUnlocked || !repo || st.lanIsolated || st.restoreRunning) {
            message = st.lanIsolated ? "恢复副本隔离中，自动备份已暂停。" : st.restoreRunning ? "等待恢复完成。" : "等待解锁云端仓库。";
            return;
        }
        if (st.running) {
            message = "正在备份，等待完成。";
            delay = 3000;
            return;
        }
        const finished = activeRepo === repo;
        activeRepo = "";
        if (finished) {
            revision++;
        }
        const cycleDone = Boolean(st.lastCheckedAt && !st.hasPending && (
            intervalDays <= 1 ? st.lastCheckedAt >= due : now < nextIntervalDue(st.lastCheckedAt, intervalDays)
        ));
        if (cycleDone) {
            if (intervalDays <= 1) {
                completedDue = due;
                completedUntil = 0;
            } else {
                completedDue = 0;
                completedUntil = nextIntervalDue(st.lastCheckedAt, intervalDays);
            }
            if (plan.failures) {
                clearRetry();
                persist();
            }
            message = `最近检查 ${clock(st.lastCheckedAt)}，${st.lastCheckedAt === st.lastPublishedAt ? "已备份" : "无变化，已跳过上传"}。`;
            return;
        }
        if (finished) {
            throw new Error(st.lastError || "备份未完成");
        }
        if (plan.retryAt > now && (!plan.retryRepo || plan.retryRepo === repo)) {
            message = `备份未完成，将于 ${clock(plan.retryAt)} 重试。`;
            return;
        }
        if (navigator.onLine === false) {
            message = "等待网络恢复后补备份。";
            return;
        }
        if (bridge.isAndroid && plan.wifiOnly) {
            const network = await getYouthOSSSyncBridge().status();
            if (!network.onWifi) {
                message = "等待连接 Wi-Fi 后补备份。";
                return;
            }
        }
        if (current !== plan || configuring || (bridge.isAndroid && document.visibilityState !== "visible")) {
            return;
        }
        const result = await bridge.start("自动加密备份");
        if (!result.ok) {
            throw new Error(result.error || "启动备份失败");
        }
        activeRepo = repo;
        message = "正在执行自动加密备份。";
        revision++;
        delay = 3000;
    } catch (error) {
        if (current !== plan) {
            return;
        }
        if (plan.retryRepo !== repo) {
            clearRetry();
        }
        plan.failures++;
        plan.retryAt = Date.now() + Math.min(60, 5 * 2 ** (plan.failures - 1)) * minute;
        plan.retryRepo = repo;
        persist();
        message = `${error instanceof Error ? error.message : String(error)}，将于 ${clock(plan.retryAt)} 重试。`;
    } finally {
        checking = false;
        wake(current === plan ? delay : 1000);
    }
};

export const startYouthDailyBackup = (client: CloudBackupBridge) => {
    if (bridge || window.siyuan.config.readonly || window.siyuan.isPublish) {
        return;
    }
    bridge = client;
    const saved = window.siyuan.storage?.[key];
    if (saved && validTime.test(saved.time)) {
        plan = {...plan, ...saved, intervalDays: normalizeBackupInterval(saved.intervalDays)};
    }
    document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "visible") {
            wake();
        }
    });
    window.addEventListener("online", () => wake());
    wake(3000);
};
