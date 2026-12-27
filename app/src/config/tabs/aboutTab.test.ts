import * as assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {test} from "node:test";
import {runInNewContext} from "node:vm";
import {ModuleKind, ScriptTarget, transpileModule} from "typescript";

const preprocess: (source: string, options: {BROWSER: boolean; MOBILE: boolean}) => string =
    require("ifdef-loader/preprocessor").parse;

test("about tab omits official update check, update channel and auto-download on desktop and mobile", () => {
    const source = readFileSync("src/config/tabs/aboutTab.ts", "utf8");
    for (const flags of [{BROWSER: false, MOBILE: false}, {BROWSER: true, MOBILE: true}]) {
        const compiled = transpileModule(preprocess(source, flags), {
            compilerOptions: {module: ModuleKind.CommonJS, target: ScriptTarget.ES2021},
        }).outputText;
        const exports = {} as {registerAboutTab: (tab: unknown) => void};
        const selects: string[] = [];
        const switches: string[] = [];
        let versionHtml = "";
        let versionKeywords: string[] = [];
        runInNewContext(compiled, {
            exports,
            window: {
                siyuan: {
                    config: {system: {container: "std", os: "windows", isMicrosoftStore: false}},
                    languages: {
                        currentVer: "Current version",
                        changelog: "Changelog",
                        runtimeInfo: "Runtime information",
                        siyuanNote: "SiYuan",
                        slogan: "Slogan",
                        about1: "About",
                        feedback: "Feedback",
                    },
                },
            },
            require: (id: string) => {
                if (id === "../../constants") return {Constants: {SIYUAN_VERSION: "3.9.0"}};
                return {};
            },
        });
        exports.registerAboutTab({
            group: () => ({
                slot: (slot: {key: string; html: () => string; keywords: string[]}) => {
                    if (slot.key === "version") {
                        versionHtml = slot.html();
                        versionKeywords = slot.keywords;
                    }
                },
                select: (id: string) => selects.push(id),
                switch: (id: string) => switches.push(id),
            }),
        });
        assert.deepEqual(selects, []);
        assert.deepEqual(switches, []);
        assert.match(versionHtml, /id="viewChangelogBtn"/);
        assert.match(versionHtml, /id="viewRuntimeInfoBtn"/);
        assert.doesNotMatch(versionHtml, /checkUpdateBtn|siyuan-note\/siyuan\/releases/);
        assert.deepEqual([...versionKeywords], ["Current version", "Changelog", "Runtime information"]);
    }
});

test("mobile main menu omits official cloud sync and inbox entries", () => {
    const source = readFileSync("src/mobile/menu/mainMenu.ts", "utf8");
    const compiled = transpileModule(source, {
        compilerOptions: {module: ModuleKind.CommonJS, target: ScriptTarget.ES2021},
    }).outputText;
    const exports = {} as {MOBILE_MAIN_MENU_GROUPS: Array<{entries: Array<string | {id: string}>}>};
    runInNewContext(compiled, {
        exports,
        window: {siyuan: {languages: {}, config: {readonly: false}}},
        require: (id: string) => id.endsWith("flashcardMenu") ? {flashcardMenuActions: []} : {},
    });
    const ids = exports.MOBILE_MAIN_MENU_GROUPS.flatMap(g => g.entries)
        .filter((e): e is {id: string} => typeof e !== "string")
        .map(e => e.id);
    assert.equal(ids.includes("menuSyncNow"), false);
    assert.equal(ids.includes("menuInbox"), false);
    assert.equal(ids.includes("menuHistory"), true);
});
