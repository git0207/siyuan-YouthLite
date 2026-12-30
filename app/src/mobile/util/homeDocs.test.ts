import {test} from "node:test";
import assert from "node:assert/strict";
import {DatabaseSync} from "node:sqlite";
import {applyHomeDatabaseFlags, homeQuery, resolveHomeDocIcon, splitHomeDocs} from "./homeDocs";

test("home lists existing annual directories, not month, day or paragraph matches", () => {
    const db = new DatabaseSync(":memory:");
    db.exec("CREATE TABLE blocks(id TEXT, box TEXT, content TEXT, hpath TEXT, type TEXT)");
    const add = db.prepare("INSERT INTO blocks VALUES (?, ?, ?, ?, ?)");
    for (const [i, title] of ["2023年 record", "2026.12 record", "备忘录", "2026年 Record", "2026.12.18", "随写",
        "2025年记账", "2026年终总结", "备忘录", "2026 年 记录", "2024年"].entries()) {
        add.run(String(i), "book", title, "/目录/" + title, "d");
    }
    add.run("p", "book", "备忘录", "/目录", "p");
    const rows = db.prepare(homeQuery).all();
    const {common, years} = splitHomeDocs(rows as unknown as Parameters<typeof splitHomeDocs>[0]);
    assert.deepEqual(common.map(doc => doc.id), ["2", "8", "5"]);
    assert.deepEqual(years.map(doc => doc.title), ["2026年 Record", "2026 年 记录", "2025年记账", "2024年", "2023年 record"]);
    db.close();
});

test("empty workspace does not generate placeholder documents", () => {
    assert.deepEqual(splitHomeDocs([]), {common: [], years: []});
});

test("home resolves database page icons independently from normal docs and year directories", () => {
    assert.equal(resolveHomeDocIcon("iconFile", false), "iconFile");
    assert.equal(resolveHomeDocIcon("iconCalendar", false), "iconCalendar");
    assert.equal(resolveHomeDocIcon("iconFile", true), "iconTablePage");
    assert.equal(resolveHomeDocIcon("iconCalendar", true), "iconTablePage");

    const docs = [
        {id: "doc-memo", box: "book", title: "备忘录", hpath: "/备忘录"},
        {id: "doc-perf", box: "book", title: "绩效合计", hpath: "/绩效合计"},
        {id: "doc-year", box: "book", title: "2026年记账", hpath: "/2026年记账"},
    ];
    const flagged = applyHomeDatabaseFlags(docs, [
        {id: "doc-memo", isDatabase: false},
        {rootID: "doc-perf", isDatabase: true},
    ]);
    assert.deepEqual(flagged.map(doc => ({id: doc.id, isDatabase: Boolean(doc.isDatabase)})), [
        {id: "doc-memo", isDatabase: false},
        {id: "doc-perf", isDatabase: true},
        {id: "doc-year", isDatabase: false},
    ]);
});

test("home uses page content and children without overriding database icons", () => {
    const docs = ["blank", "text", "parent", "table"].map(id => ({id, box: "book", title: id, hpath: id}));
    const result = applyHomeDatabaseFlags(docs, [{id: "blank"}, {id: "text", hasContent: true},
        {id: "parent", subFileCount: 1}, {id: "table", isDatabase: true, hasContent: true}]);
    assert.deepEqual(result.map(doc => resolveHomeDocIcon("iconCalendar", doc.isDatabase, doc.hasContent)),
        ["iconFile", "iconFileText", "iconFileText", "iconTablePage"]);
});
