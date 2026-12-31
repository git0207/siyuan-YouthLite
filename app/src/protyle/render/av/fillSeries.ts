// 用本地日历时间计算间隔，跨夏令时仍保留相同的钟点。
const calendarTime = (timestamp: number) => {
    const date = new Date(timestamp);
    return timestamp - date.getTimezoneOffset() * 60000;
};

const shiftDate = (timestamp: number, offset: number) => {
    const date = new Date(calendarTime(timestamp) + offset);
    return new Date(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate(),
        date.getUTCHours(), date.getUTCMinutes(), date.getUTCSeconds(), date.getUTCMilliseconds()).getTime();
};

// 单值按默认步长延续，多值按最小二乘直线外推。
const trend = (values: number[], step = 1) => {
    const center = (values.length - 1) / 2;
    const mean = values.reduce((sum, value) => sum + value, 0) / values.length;
    const slope = values.length === 1 ? step :
        values.reduce((sum, value, i) => sum + (i - center) * (value - mean), 0) /
        values.reduce((sum, _, i) => sum + (i - center) ** 2, 0);
    return (index: number) => mean + (index - center) * slope;
};

export const createAVFillSeries = (values: IAVCellValue[]) => {
    const first = values[0];
    if (!first || !values.every(value => value?.type === first.type)) return;
    if (first.type === "number" && values.every(value => value.number?.isNotEmpty && Number.isFinite(value.number.content))) {
        const next = trend(values.map(value => value.number.content));
        return (index: number): IAVCellValue => {
            const content = Number(next(index).toPrecision(15));
            if (!Number.isFinite(content)) return;
            return {...first, number: {...first.number, content, formattedContent: String(content)}};
        };
    }
    if (first.type === "date" && values.every(value => value.date?.isNotEmpty && Number.isFinite(value.date.content))) {
        const day = 86400000;
        const start = calendarTime(first.date.content);
        const next = trend(values.map(value => calendarTime(value.date.content) - start), day);
        return (index: number): IAVCellValue => {
            const date = {...first.date};
            const offset = date.isNotTime === false ? Math.round(next(index)) : Math.round(next(index) / day) * day;
            date.content = shiftDate(date.content, offset);
            if (!Number.isFinite(date.content)) return;
            if (date.hasEndDate && date.isNotEmpty2 && Number.isFinite(date.content2)) {
                date.content2 = shiftDate(date.content2, offset);
                if (!Number.isFinite(date.content2)) return;
            }
            delete date.formattedContent;
            return {...first, date};
        };
    }
    if (first.type === "text" || first.type === "block") {
        const field = first.type;
        const parts = values.map(value => {
            const text = value[field];
            if (!text || text.rich || value.block?.richBlockDOM || (field === "block" && !value.isDetached)) return;
            return /^(.*?)(\d+)$/.exec(text.content);
        });
        if (!parts[0] || !parts.every(part => part && part[1] === parts[0][1] && Number.isSafeInteger(Number(part[2])))) return;
        const next = trend(parts.map(part => Number(part[2])));
        const width = parts[0][2].startsWith("0") ? parts[0][2].length : 0;
        return (index: number): IAVCellValue => {
            const number = Math.round(next(index));
            if (!Number.isSafeInteger(number)) return;
            const content = parts[0][1] + (number < 0 ? "-" : "") + String(Math.abs(number)).padStart(width, "0");
            return {...first, [field]: {...first[field], content}};
        };
    }
};
