import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, ScriptTarget, transpileModule} from "typescript";

const source = readFileSync("src/config/tabs/youthCloudBackup.ts", "utf8");
const code = transpileModule(source, {compilerOptions: {module: ModuleKind.CommonJS, target: ScriptTarget.ES2022}}).outputText;

for (const android of [false, true]) {
    test(`retention bridge passes exact vault and snapshot identity on ${android ? "Android" : "Windows"}`, async () => {
        const api: any = {};
        const request = JSON.stringify({repoID: "vault-A", action: "delete", deviceID: "phone", snapshotID: "snapshot-1"});
        const result = JSON.stringify({ok: true, report: {deleted: 1}});
        const calls: string[] = [];
        const win: any = {setTimeout, clearTimeout};
        if (android) {
            win.JSAndroid = {
                cloudBackupStatus: () => "",
                cloudRetentionAsync: (id: string, payload: string) => {
                    calls.push(payload);
                    win.__youthCloudBackupResolve(id, result);
                },
            };
        }
        const fetchSyncPost = async (url: string, body: {payload: string}) => {
            assert.equal(url, "/api/sync/youthCloudRetention");
            calls.push(body.payload);
            return {code: 0, data: result};
        };
        runInNewContext(code, {exports: api, window: win, require: () => ({fetchSyncPost})});
        const bridge = api.createCloudBackupBridge();
        assert.equal(bridge.isAndroid, android);
        assert.equal((await bridge.retention(request)).report.deleted, 1);
        assert.deepEqual(calls, [request]);
    });
}
