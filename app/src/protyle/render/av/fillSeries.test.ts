import * as assert from "node:assert/strict";
import {test} from "node:test";
import {createAVFillSeries} from "./fillSeries";

test("calendar days preserve range times across year and daylight saving boundaries", () => {
    for (const [year, month, day] of [[2024, 11, 31], [2024, 2, 9], [2024, 10, 2]]) {
        const at = (offset: number, hour: number) => new Date(year, month, day + offset, hour, 30).getTime();
        const date = {content: at(0, 9), content2: at(1, 12), isNotEmpty: true, isNotEmpty2: true,
            isNotTime: false, hasEndDate: true};
        const source = {...date, formattedContent: "old"};
        const next = createAVFillSeries([{type: "date", date: source}]);
        assert.deepEqual(next(1).date, {...date, content: at(1, 9), content2: at(2, 12)});
        assert.equal(source.content, at(0, 9));
        assert.equal(source.formattedContent, "old");
    }
});

test("two dates establish the interval and numeric series follow the linear trend", () => {
    const date = (day: number): IAVCellValue => ({type: "date",
        date: {content: new Date(2024, 0, day).getTime(), isNotEmpty: true}});
    assert.deepEqual(createAVFillSeries([date(23), date(30)])(2), date(37));
    const number = (content: number): IAVCellValue => ({type: "number", number: {content, isNotEmpty: true}});
    assert.equal(createAVFillSeries([number(0)])(1).number.content, 1);
    assert.equal(createAVFillSeries([number(0.1), number(0.2)])(2).number.content, 0.3);
    assert.equal(createAVFillSeries([number(1), number(2), number(6)])(3).number.content, 8);
});

test("numbered text preserves padding and unsupported values fall back to copying", () => {
    const text = (content: string): IAVCellValue => ({type: "text", text: {content}});
    assert.deepEqual(createAVFillSeries([text("Item009")])(1), text("Item010"));
    assert.equal(createAVFillSeries([text("Item")]), undefined);
    assert.equal(createAVFillSeries([{type: "date", date: {isNotEmpty: false}}]), undefined);
    assert.equal(createAVFillSeries([{type: "block", block: {content: "Page1"}}]), undefined);
});
