import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {resolve} from "node:path";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, transpileModule} from "typescript";

type Timer = {fn: () => void; delay: number};
type AUTO = {
    startYouthLanAutoSync: () => void;
    runYouthLanSync: (trigger: "auto" | "manual", decisions?: string[]) => Promise<any>;
    refreshYouthLanPair: () => Promise<any>;
    importYouthLanPair: (content: string) => Promise<any>;
    setYouthLanAutoEnabled: (enabled: boolean) => void;
    getYouthLanBridge: () => {sync: (decisions: string[]) => Promise<any>};
    getYouthLanState: () => any;
};

const success: any = {Upserts: 1, Removes: 0, Conflicts: [], Uploaded: 10, Downloaded: 20, Merged: [], Blocked: []};
const ticket = "a".repeat(64);
const blocked: any = {Upserts: 0, Removes: 0, Conflicts: [], Uploaded: 0, Downloaded: 0,
    Blocked: [{Path: "/storage/av/test.json", Backup: "backup", Ticket: ticket, Rows: ["row"]}]};

const tick = async () => {
    for (let i = 0; i < 8; i++) {
        await Promise.resolve();
    }
    await new Promise<void>((done) => setImmediate(done));
};

const loadModule = (options: {syncResults?: any[], cloudSync?: boolean, mobile?: boolean} = {}) => {
    const source = readFileSync(resolve(process.cwd(), "src/sync/youthLanAuto.ts"), "utf8");
    const code = transpileModule(source, {compilerOptions: {module: ModuleKind.CommonJS}}).outputText;
    const timers = new Map<number, Timer>();
    let timerID = 0;
    const windowListeners: Record<string, Array<() => void>> = {};
    const documentListeners: Record<string, Array<() => void>> = {};
    const messages: string[] = [];
    const calls: string[] = [];
    const storeWrites: any[] = [];
    const results = [...(options.syncResults || [])];
    const syncCalls: string[][] = [];
    const pairStatus = {ok: true, imported: true, address: "192.168.1.2:19420"};
    const win: any = {
        siyuan: {config: {readonly: false, sync: {enabled: Boolean(options.cloudSync)}}, isPublish: false, storage: {}},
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
            lanPairStatus: () => JSON.stringify(pairStatus),
            lanImportPair: () => JSON.stringify(pairStatus),
            lanSyncWorkspace: (decisions: string) => {
                calls.push("sync");
                syncCalls.push(JSON.parse(decisions));
                return JSON.stringify(results.length ? results.shift() : success);
            },
            lanReadRecovery: () => JSON.stringify({base: {keyValues: []}, local: {keyValues: []}, remote: {keyValues: []}}),
        };
    }
    const doc: any = {
        visibilityState: "visible",
        addEventListener(type: string, fn: () => void) {
            (documentListeners[type] ||= []).push(fn);
        },
    };
    const exports = {} as AUTO;
    const fetchSyncPost = async (url: string, data: any) => {
        calls.push(url);
        if (url.endsWith("youthLanPairStatus")) {
            return {code: 0, data: JSON.stringify(pairStatus)};
        }
        if (url.endsWith("youthLanSync")) {
            syncCalls.push(JSON.parse(data.decisionsJson));
            return {code: 0, data: JSON.stringify(results.length ? results.shift() : success)};
        }
        if (url.endsWith("youthLanReadRecovery")) {
            return {code: 0, data: JSON.stringify({base: {keyValues: []}, local: {keyValues: []}, remote: {keyValues: []}})};
        }
        if (url.endsWith("youthLanImportPair")) {
            return {code: 0, data: JSON.stringify(pairStatus)};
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
            if (name === "../protyle/util/compatibility") {
                return {setStorageVal: (key: string, value: any) => storeWrites.push([key, value])};
            }
            if (name === "../dialog/message") {
                return {showMessage: (message: string) => messages.push(message)};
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
    return {exports, timers, win, doc, messages, calls, syncCalls, storeWrites, nextTimer, windowListeners, documentListeners};
};

test("auto sync runs at startup and every minute while visible", async () => {
    const env = loadModule();
    env.exports.startYouthLanAutoSync();
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [1200]);
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);
    const state = env.exports.getYouthLanState();
    assert.equal(state.running, false);
    assert.equal(state.lastError, undefined);
    assert.equal(typeof state.lastSuccessAt, "number");
    assert.match(state.lastSummary, /上传 10 字节/);
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [60_000]);
    assert.equal(env.messages.length, 0);
});

test("online, foreground and visibility wake auto sync early", async () => {
    const env = loadModule();
    env.exports.startYouthLanAutoSync();
    env.windowListeners.online[0]();
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [800]);
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);
    env.windowListeners.focus[0]();
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [800]);
});

test("blocked auto sync stops retrying until a manual conflict decision succeeds", async () => {
    const env = loadModule({syncResults: [blocked, success]});
    env.exports.startYouthLanAutoSync();
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);
    assert.equal(env.exports.getYouthLanState().blocked[0].Ticket, ticket);
    assert.match(env.messages[0], /冲突/);
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1, "blocked state must not retry automatically");
    await env.exports.runYouthLanSync("manual", ["local:" + ticket]);
    assert.equal(env.syncCalls.length, 2);
    assert.deepEqual(env.syncCalls[1], ["local:" + ticket]);
    assert.equal(env.exports.getYouthLanState().blocked, undefined);
    assert.equal(typeof env.exports.getYouthLanState().lastSuccessAt, "number");
});

test("failed auto sync records the reason, applies backoff and notifies once", async () => {
    const env = loadModule({syncResults: [{Error: "LAN session: 423 Locked"}, success]});
    env.exports.startYouthLanAutoSync();
    await env.nextTimer();
    let state = env.exports.getYouthLanState();
    assert.equal(state.lastError, "LAN session: 423 Locked");
    assert.equal(state.consecutiveFailures, 1);
    assert.match(env.messages[0], /423 Locked/);
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [60_000]);
    await env.nextTimer();
    state = env.exports.getYouthLanState();
    assert.equal(state.lastError, undefined);
    assert.equal(state.consecutiveFailures, 0);
});

test("a paused desktop host skips automatic attempts until it resumes", async () => {
    const env = loadModule();
    const original = env.win.JSAndroid.lanPairStatus;
    env.win.JSAndroid.lanPairStatus = () => JSON.stringify({ok: true, imported: true, paused: true});
    env.exports.startYouthLanAutoSync();
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 0);
    env.win.JSAndroid.lanPairStatus = original;
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);
});

test("cloud sync enabled suppresses automatic attempts", async () => {
    const env = loadModule({cloudSync: true});
    env.exports.startYouthLanAutoSync();
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 0);
    assert.equal(env.exports.getYouthLanState().lastAttemptAt, undefined);
});

test("desktop bridge calls the local kernel HTTP endpoints", async () => {
    const env = loadModule({mobile: false});
    const pair = await env.exports.refreshYouthLanPair();
    assert.equal(pair.imported, true);
    const result = await env.exports.getYouthLanBridge().sync(["remote:" + ticket]);
    assert.equal(result.Uploaded, 10);
    assert.deepEqual(env.syncCalls, [["remote:" + ticket]]);
    assert.deepEqual(env.calls.filter((url) => url.startsWith("/api/sync/")),
        ["/api/sync/youthLanPairStatus", "/api/sync/youthLanSync"]);
});

test("disabling auto sync cancels timers and suppresses focus, visibility and online retries", async () => {
    const env = loadModule();
    env.exports.startYouthLanAutoSync();
    env.exports.setYouthLanAutoEnabled(false);
    assert.equal(env.exports.getYouthLanState().autoEnabled, false);
    assert.equal(env.timers.size, 0);
    env.windowListeners.focus[0]();
    env.windowListeners.online[0]();
    env.documentListeners.visibilitychange[0]();
    assert.equal(env.timers.size, 0);
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 0);

    env.exports.setYouthLanAutoEnabled(true);
    assert.equal(env.exports.getYouthLanState().autoEnabled, true);
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [1000]);
    await env.nextTimer();
    assert.equal(env.syncCalls.length, 1);
});

test("mobile async bridge uses lanSyncWorkspaceAsync without blocking JS", async () => {
    const env = loadModule();
    let asyncCalled = 0;
    env.win.JSAndroid.lanSyncWorkspaceAsync = (reqId: string, decisions: string) => {
        asyncCalled++;
        env.syncCalls.push(JSON.parse(decisions));
        setImmediate(() => {
            env.win.__youthLanSyncResolve(reqId, JSON.stringify(success));
        });
    };
    const res = await env.exports.getYouthLanBridge().sync([]);
    assert.equal(asyncCalled, 1);
    assert.equal(res.Uploaded, 10);
});

test("focus and visibilitychange respect failure backoff when desktop host is unreachable", async () => {
    const env = loadModule({syncResults: [{Error: "connection refused"}, success]});
    env.exports.startYouthLanAutoSync();
    await env.nextTimer();
    assert.equal(env.exports.getYouthLanState().consecutiveFailures, 1);
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [60_000]);
    env.windowListeners.focus[0]();
    env.documentListeners.visibilitychange[0]();
    assert.deepEqual([...env.timers.values()].map((timer) => timer.delay), [60_000]);
});
