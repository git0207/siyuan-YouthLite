import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, ScriptTarget, transpileModule} from "typescript";

const load = (android = false, storage: Record<string, unknown> = {}) => {
    let now = new Date(2026, 11, 30, 20, 59).getTime();
    const api: any = {};
    const events: Record<string, () => void> = {};
    const listen = (name: string, fn: () => void) => events[name] = fn;
    const doc = {visibilityState: "visible", addEventListener: listen};
    let timer: () => Promise<void>;
    const win = {siyuan: {config: {}, storage}, addEventListener: listen, setTimeout: (fn: () => Promise<void>) => {
        timer = fn;
        return 1;
    }, clearTimeout: () => {}};
    const networkState = {onLine: true};
    const status: any = {ok: true, vaultUnlocked: true, config: {repoID: "test"}, lastCheckedAt: 0};
    const network = {onWifi: false};
    const calls: string[] = [];
    const source = readFileSync("src/sync/youthDailyBackup.ts", "utf8");
    const code = transpileModule(source, {compilerOptions: {module: ModuleKind.CommonJS, target: ScriptTarget.ES2022}}).outputText;
    runInNewContext(code, {
        exports: api, window: win, document: doc, navigator: networkState,
        Date: class extends Date {
            static now() { return now; }
        },
        require: () => ({
            setStorageVal: () => {},
            getYouthOSSSyncBridge: () => ({status: async () => network}),
        }),
    });
    api.startYouthDailyBackup({
        isAndroid: android,
        status: async () => status,
        start: async (memo: string) => {
            calls.push(memo);
            status.running = true;
            return {ok: true, running: true};
        },
    });
    return {api, events, doc, status, calls, network, networkState, tick: () => timer(), now: () => now, advance: (minutes: number) => now += minutes * 60000};
};

test("startup and online wake respect the stored schedule, reconfiguration and the active vault", async () => {
    const storage = {};
    load(false, storage).api.setDailyBackup({enabled: true, time: "20:00"});
    const e = load(false, storage);
    e.networkState.onLine = false;
    await e.tick();
    assert.equal(e.calls.length, 0);
    e.networkState.onLine = true;
    e.events.online();
    e.status.lastCheckedAt = e.now();
    await e.tick();
    e.api.pauseDailyBackupForConfig(true);
    e.status.config.repoID = "second";
    e.status.lastCheckedAt = 0;
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 0);
    e.api.pauseDailyBackupForConfig(false);
    await e.tick();
    assert.equal(e.calls.length, 1);
});

test("daily backup is opt-in, runs once at local time and accepts an unchanged snapshot", async () => {
    const e = load();
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 0);
    e.api.setDailyBackup({enabled: true, time: "21:00"});
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 0);
    e.advance(1);
    await Promise.all([e.api.checkDailyBackup(), e.api.checkDailyBackup()]);
    assert.equal(e.calls.length, 1);
    e.status.running = false;
    e.status.lastCheckedAt = e.now();
    await e.api.checkDailyBackup();
    e.advance(90);
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 1);
    e.advance(1440);
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 2);
});

test("missed days collapse to one catch-up before today's scheduled time, including across New Year", async () => {
    const e = load();
    e.api.setDailyBackup({enabled: true, time: "21:00"});
    e.advance(36 * 60);
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 1);
    e.status.running = false;
    e.status.lastCheckedAt = e.now();
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 1);
    e.advance(13 * 60);
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 2);
});

test("Android waits for foreground and Wi-Fi, isolation and restore prevent starting", async () => {
    const e = load(true);
    e.api.setDailyBackup({enabled: true, time: "20:00"});
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 0);
    e.network.onWifi = true;
    e.doc.visibilityState = "hidden";
    await e.api.checkDailyBackup();
    e.doc.visibilityState = "visible";
    for (const key of ["lanIsolated", "restoreRunning", "running"]) {
        e.status[key] = true;
        await e.api.checkDailyBackup();
        e.status[key] = false;
    }
    assert.equal(e.calls.length, 0);
    e.network.onWifi = false;
    e.api.setDailyBackup({wifiOnly: false});
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 1);
});

test("asynchronous failure backs off and disabling stops retries", async () => {
    const e = load();
    e.api.setDailyBackup({enabled: true, time: "20:00"});
    await e.api.checkDailyBackup();
    e.status.running = false;
    e.status.lastError = "timeout";
    await e.api.checkDailyBackup();
    e.advance(4);
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 1);
    e.advance(1);
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 2);
    e.api.setDailyBackup({enabled: false});
    e.status.running = false;
    e.advance(120);
    await e.api.checkDailyBackup();
    assert.equal(e.calls.length, 2);
});
