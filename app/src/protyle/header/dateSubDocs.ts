interface IDateGroup {
    month: string;
    days: string[];
}

export const dateGroups = (mode: string, start: string, end: string, format: string): IDateGroup[] => {
    if (mode === "year") {
        end = start + "-12-31";
        start += "-01-01";
    } else if (mode === "month") {
        start += "-01";
        const last = new Date(start);
        if (!Number.isFinite(last.getTime())) {
            return [];
        }
        last.setUTCMonth(last.getUTCMonth() + 1, 0);
        end = last.toISOString().slice(0, 10);
    }
    const valid = (value: string) => /^\d{4}-\d\d-\d\d$/.test(value) && !value.startsWith("0000") &&
        Number.isFinite(Date.parse(value)) && new Date(value).toISOString().slice(0, 10) === value;
    const day = 86400000;
    if (!valid(start) || !valid(end) || start > end || Date.parse(end) - Date.parse(start) >= 366 * day) {
        return [];
    }
    const groups: IDateGroup[] = [];
    // 按 UTC 日期递增，避免夏令时切换造成重复或漏天。
    for (let time = Date.parse(start); time <= Date.parse(end); time += day) {
        const [y, m, d] = new Date(time).toISOString().slice(0, 10).split("-");
        const month = mode === "year" ? y + "." + m + " record" : "";
        if (groups.at(-1)?.month !== month) {
            groups.push({month, days: []});
        }
        groups[groups.length - 1].days.push(format.replace("YYYY", y).replace("MM", m).replace("DD", d));
    }
    return groups;
};

export const planDates = async (dates: IDateGroup[], children: Map<string, string>,
                                list: (path: string) => Promise<Map<string, string>>) => {
    let count = 0;
    let skipped = 0;
    const groups = [];
    for (const {month, days} of dates) {
        const path = month ? children.get(month) : undefined;
        const existing = path ? await list(path) : children;
        const pending = month && !path ? days : days.filter(name => !existing.has(name));
        count += pending.length + (month && !path ? 1 : 0);
        skipped += days.length - pending.length + (path ? 1 : 0);
        groups.push({month, path, days: pending});
    }
    return {groups, count, skipped};
};
