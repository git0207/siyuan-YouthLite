import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {resolve} from "node:path";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, transpileModule} from "typescript";

type Timer = {fn: () => void; delay: number};
type OSSAUTO = {
    beginYouthOSSConfigure: () => boolean;
    endYouthOSSConfigure: (switched: boolean) => void;
    startYouthOSSAutoSync: () => void;
    runYouthOSSSync: (trigger: "auto" | "manual", decisions?: string[]) => Promise<any>;
    refreshYouthOSSSyncStatus: () => Promise<any>;
    setYouthOSSAutoEnabled: (enabled: boolean) => void;
    setYouthOSSWifiOnly: (wifiOnly: boolean) => void;
    getYouthOSSSyncBridge: () => {sync: (decisions: string[]) => Promise<any>};
    getYouthOSSSyncState: () => any;
};

const success: any = {Upserts: 2, Removes: 0, Conflicts: [], Uploaded: 120, Downloaded: 340, HeadSeq: 5, Merged: [], Blocked: []};
const ticket = "b".repeat(64);
const blocked: any = {
    Upserts: 0, Removes: 0, Conflicts: [], Uploaded: 0, Downloaded: 0, HeadSeq: 5,
    Blocked: [{Path: "/storage/av/test.json", Backup: "backup", Ticket: ticket, Rows: ["r1"]}],
};

const tick = async () => {
    for (let i = 0; i < 8; i++) {
        await Promise.resolve();
    }
    await new Promise<void>((done) => setImmediate(done));
};

const loadModule = (options: {
    syncResults?: any[];
    mobile?: boolean;
    onWifi?: boolean;
    isolated?: boolean;
    savedAutoEnabled?: boolean;
    lanAutoEnabled?: boolean;
} = {}) => {
    const source = readFileSync(resolve(process.cwd(), "src/sync/youthOSSAuto.ts"), "utf8");
    const code = transpileModule(source, {compilerOptions: {module: ModuleKind.CommonJS}}).outputText;
    const timers = new Map<number, Timer>();
    let timerID = 0;
    const windowListeners: Record<string, Array<() => void>> = {};
    const documentListeners: Record<string, Array<() => void>> = {};
    const messages: string[] = [];
    const calls: string[] = [];
    const syncCalls: string[][] = [];
    let flushEditorCalls = 0;
    let flushSaveCalls = 0;
    const results = [...(options.syncResults || [])];
    let lanAuto = options.lanAutoEnabled ?? true;
    let lanSetCalls = 0;

    const statusInfo = {
        ok: true,
        supported: true,
        configured: true,
        vaultUnlocked: true,
        isolated: Boolean(options.isolated),
        onWifi: options.onWifi ?? true,
        repoID: "repo-31",
        headSeq: 4,
    };

    const win: any = {
        siyuan: {
            config: {readonly: false, sync: {enabled: false}},
            isPublish: false,
            storage: options.savedAutoEnabled !== undefined ? {youthOSSSyncAutoState: {autoEnabled: options.savedAutoEnabled, wifiOnly: true}} : {},
        },
        addEventListener(type: string, fn: () => void) {
            (windowListeners[type] ||= []).push(fn);
        },
        setTimeout(fn: () => void, delay: number) {
            timers.set(++timerID, {fn, delay});
            return timerID;
        },
        clearTimeout(id: number) {
            timers.delete(id);
        },
    };
    if (options.mobile !== false) {
        win.JSAndroid = {
            ossSyncStatus: () => JSON.stringify(statusInfo),
            ossSyncWorkspaceAsync: (reqId: string, decisions: string) => {
                calls.push("mobile-async-sync");
                syncCalls.push(JSON.parse(decisions));
                const next = results.length ? results.shift() : success;
                setImmediate(() => {
                    win.__youthOSSSyncResolve(reqId, JSON.stringify(next));
                });
            },
            ossSyncReadRecovery: () => JSON.stringify({base: {keyValues: []}, local: {keyValues: []}, remote: {keyValues: []}}),
        };
    }
    const doc: any = {
        visibilityState: "visible",
        addEventListener(type: string, fn: () => void) {
            (documentListeners[type] ||= []).push(fn);
        },
    };
    const exports = {} as OSSAUTO;
    const fetchSyncPost = async (url: string, data: any) => {
        calls.push(url);
        if (url.endsWith("youthOSSSyncStatus")) {
            return {code: 0, data: JSON.stringify(statusInfo)};
        }
        if (url.endsWith("youthOSSSyncRun")) {
            syncCalls.push(JSON.parse(data.decisionsJson));
            return {code: 0, data: JSON.stringify(results.length ? results.shift() : success)};
        }
        if (url.endsWith("youthOSSSyncReadRecovery")) {
            return {code: 0, data: JSON.stringify({base: {keyValues: []}, local: {keyValues: []}, remote: {keyValues: []}})};
        }
        throw new Error("unexpected request " + url);
    };
    runInNewContext(code, {
        exports,
        window: win,
        document: doc,
        console,
        require: (name: string) => {
            if (name === "../util/fetch") {
                return {fetchSyncPost};
            }
            if (name === "../layout/getAll") {
                return {
                    getAllEditor: () => [{
                        protyle: {wysiwyg: {}},
                        flushPendingTransactions: async () => { flushEditorCalls++; },
                    }],
                };
            }
            if (name === "../protyle/util/editorSave") {
                return {
                    getEditorSaveFailureVersion: () => 0,
                    flushPendingEditorSaves: async () => { flushSaveCalls++; },
                };
            }
            if (name === "../protyle/util/compatibility") {
                return {setStorageVal: () => {}};
            }
            if (name === "../dialog/message") {
                return {showMessage: (msg: string) => messages.push(msg)};
            }
            if (name === "./youthLanAuto") {
                return {
                    getYouthLanState: () => ({autoEnabled: lanAuto}),
                    setYouthLanAutoEnabled: (v: boolean) => {
                        lanAuto = v;
                        lanSetCalls++;
                    },
                };
            }
            throw new Error("unexpected import " + name);
        },
    });
    const nextTimer = async (): Promise<number[]> => {
        const due = [...timers.entries()];
        timers.clear();
        const delays = due.map(([, timer]) => timer.delay);
        for (const [, timer] of due) {
            timer.fn();
        }
        await tick();
        return delays;
    };
    return {
        exports, timers, win, doc, messages, calls, syncCalls, nextTimer, windowListeners, documentListeners,
        getFlushEditorCalls: () => flushEditorCalls,
        getFlushSaveCalls: () => flushSaveCalls,
        getLanAuto: () => lanAuto,
        getLanSetCalls: () => lanSetCalls,
    };
};

test("successful edits debounce and leave a single periodic timer", async () => {
    const e = loadModule({savedAutoEnabled: true});
    e.exports.startYouthOSSAutoSync();
    await e.nextTimer();
    e.win.__youthOSSChanged(5000);
    e.win.__youthOSSChanged(5000);
    assert.deepEqual([...e.timers.values()].map(t => t.delay), [5000]);
    e.win.__youthOSSChanged(3000);
    assert.deepEqual(await e.nextTimer(), [3000]);
    assert.equal(e.syncCalls.length, 2);
    assert.deepEqual([...e.timers.values()].map(t => t.delay), [90000]);
});

test("Android background drains saves once, ignores duplicate stop, and stops polling", async () => {
    const e = loadModule({savedAutoEnabled: true});
    e.exports.startYouthOSSAutoSync();
    e.doc.visibilityState = "hidden";
    e.documentListeners.visibilitychange[0]();
    e.win.__youthOSSBackground();
    await tick();
    await tick();
    assert.equal(e.getFlushEditorCalls(), 1);
    assert.equal(e.getFlushSaveCalls(), 1);
    assert.equal(e.syncCalls.length, 1);
    assert.equal(e.timers.size, 0);
    e.doc.visibilityState = "visible";
    e.documentListeners.visibilitychange[0]();
    assert.deepEqual(await e.nextTimer(), [1200]);
});

test("hidden desktop syncs on hide, every five minutes and before normal exit", async () => {
    const e = loadModule({savedAutoEnabled: true, mobile: false});
    e.exports.startYouthOSSAutoSync();
    e.doc.visibilityState = "hidden";
    e.documentListeners.visibilitychange[0]();
    await tick();
    assert.equal(e.syncCalls.length, 1);
    assert.deepEqual(await e.nextTimer(), [300000]);
    await e.win.__youthOSSBeforeExit();
    assert.equal(e.syncCalls.length, 3);
});

test("Android background and exit respect Wi-Fi, isolation and the auto switch", async () => {
    for (const options of [{onWifi: false}, {isolated: true}, {savedAutoEnabled: false}]) {
        const e = loadModule({savedAutoEnabled: true, ...options});
        e.exports.startYouthOSSAutoSync();
        e.doc.visibilityState = "hidden";
        e.documentListeners.visibilitychange[0]();
        await e.win.__youthOSSBeforeExit();
        assert.equal(e.syncCalls.length, 0);
    }
});

test("changes during upload get a follow-up; new changes do not defeat failure backoff", async () => {
    const e = loadModule({savedAutoEnabled: true, syncResults: [success, {Error: "offline"}]});
    e.exports.startYouthOSSAutoSync();
    const first = e.exports.runYouthOSSSync("manual");
    e.win.__youthOSSChanged(3000);
    await first;
    assert.deepEqual(await e.nextTimer(), [3000]);
    e.win.__youthOSSChanged(5000);
    assert.deepEqual([...e.timers.values()].map(t => t.delay), [90000]);
});

test("auto sync is opt-in by default and enabling auto-pauses LAN auto sync", async () => {
    const env = loadModule({lanAutoEnabled: true});
    env.exports.startYouthOSSAutoSync();
    assert.equal(env.exports.getYouthOSSSyncState().autoEnabled, false);
    assert.equal(env.timers.size, 0);

    env.exports.setYouthOSSAutoEnabled(true);
    assert.equal(env.getLanAuto(), false);
    assert.equal(env.getLanSetCalls(), 1);
    assert.deepEqual([...env.timers.values()].map((t) => t.delay), [1000]);

    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);
    assert.equal(env.exports.getYouthOSSSyncState().headSeq, 5);
    assert.deepEqual([...env.timers.values()].map((t) => t.delay), [90_000]);
});

test("Android wifiOnly skips auto sync on cellular while manual sync still works", async () => {
    const env = loadModule({mobile: true, onWifi: false, savedAutoEnabled: true});
    env.exports.startYouthOSSAutoSync();
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 0);
    assert.equal(env.exports.getYouthOSSSyncState().wifiPaused, true);

    await env.exports.runYouthOSSSync("manual");
    assert.equal(env.syncCalls.length, 1);
    assert.equal(env.exports.getYouthOSSSyncState().wifiPaused, false);
});

test("ledger conflict pauses auto retries until manual decision resolves it", async () => {
    const env = loadModule({savedAutoEnabled: true, syncResults: [blocked, success]});
    env.exports.startYouthOSSAutoSync();
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);
    assert.equal(env.exports.getYouthOSSSyncState().blocked[0].Ticket, ticket);
    assert.match(env.messages[0], /账本冲突/);

    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);

    await env.exports.runYouthOSSSync("manual", ["local:" + ticket]);
    assert.equal(env.syncCalls.length, 2);
    assert.deepEqual(env.syncCalls[1], ["local:" + ticket]);
    assert.equal(env.exports.getYouthOSSSyncState().blocked, undefined);
});

test("isolated restored workspace skips automatic OSS sync", async () => {
    const env = loadModule({savedAutoEnabled: true, isolated: true});
    env.exports.startYouthOSSAutoSync();
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 0);
});

test("switching vaults pauses sync and clears only the previous vault state on success", async () => {
    const env = loadModule({syncResults: [blocked]});
    const api = env.exports;
    await api.runYouthOSSSync("manual");
    assert.equal(api.beginYouthOSSConfigure(), true);
    assert.equal(await api.runYouthOSSSync("auto"), null);
    api.endYouthOSSConfigure(false);
    assert.equal(api.getYouthOSSSyncState().blocked[0].Ticket, ticket);
    assert.equal(api.beginYouthOSSConfigure(), true);
    api.endYouthOSSConfigure(true);
    assert.equal(api.getYouthOSSSyncState().blocked, undefined);
    assert.equal(api.getYouthOSSSyncState().headSeq, undefined);
});

test("desktop bridge calls local kernel HTTP endpoints", async () => {
    const env = loadModule({mobile: false});
    const st = await env.exports.refreshYouthOSSSyncStatus();
    assert.equal(st.vaultUnlocked, true);
    const res = await env.exports.getYouthOSSSyncBridge().sync(["remote:" + ticket]);
    assert.equal(res.HeadSeq, 5);
    assert.deepEqual(env.calls, ["/api/sync/youthOSSSyncStatus", "/api/sync/youthOSSSyncRun"]);
});
