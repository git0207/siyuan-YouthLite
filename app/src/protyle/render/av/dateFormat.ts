import {isAVDateType} from "./capabilities";
import {formatLunarDate, lunarToSolar, parseLunarDate, solarToLunar} from "./lunarCalendar";
const pad = (value: number) => value.toString().padStart(2, "0");

const getMonths = (): string[] => window.siyuan.languages._attrView.dateMonths.split("|");

export const getDefaultDateFormat = (type: TAVCol): TAVDateFormat =>
    isAVDateType(type) ? "full" : "";

export const formatDateDisplay = (content: number, format: TAVDateFormat = "", isNotTime = true) => {
    const date = new Date(content);
    const year = date.getFullYear();
    const month = date.getMonth() + 1;
    const day = date.getDate();
    let formatted: string;
    if (format === "lunar") {
        const lunar = solarToLunar(content);
        formatted = lunar ? formatLunarDate(lunar) : `${year.toString().padStart(4, "0")}-${pad(month)}-${pad(day)} (${window.siyuan.languages._attrView.lunarRange})`;
    } else if (format === "full") {
        formatted = window.siyuan.languages._attrView.dateFormatFullTemplate
            .replaceAll("${year}", year.toString())
            .replaceAll("${month}", getMonths()[month - 1] || date.toLocaleString(undefined, {month: "long"}))
            .replaceAll("${day}", day.toString());
    } else if (format === "month-day-year") {
        formatted = `${pad(month)}/${pad(day)}/${year}`;
    } else if (format === "day-month-year") {
        formatted = `${pad(day)}/${pad(month)}/${year}`;
    } else if (format === "year-month-day") {
        formatted = `${year}/${pad(month)}/${pad(day)}`;
    } else {
        formatted = `${year}-${pad(month)}-${pad(day)}`;
    }
    if (!isNotTime) {
        formatted += ` ${pad(date.getHours())}:${pad(date.getMinutes())}`;
    }
    return formatted;
};

export const formatDateValue = (value: IAVCellDateValue, format: TAVDateFormat = "") => {
    if (!value?.isNotEmpty || !value.content) {
        return "";
    }
    let formatted = formatDateDisplay(value.content, format, value.isNotTime);
    if (value.hasEndDate && value.isNotEmpty2 && value.content2) {
        formatted += ` → ${formatDateDisplay(value.content2, format, value.isNotTime)}`;
    }
    return formatted;
};

const escapeRegExp = (value: string) => value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

const parseFullDate = (value: string, locale?: string) => {
    const template = typeof window === "undefined" ? undefined : window.siyuan?.languages?._attrView?.dateFormatFullTemplate;
    if (!template) {
        return;
    }
    const normalize = (text: string) => locale ? text.toLocaleLowerCase(locale) : text;
    const tokens = normalize(template).split(/(\$\{year}|\$\{month}|\$\{day})/);
    const captures: string[] = [];
    const months = getMonths().map(normalize);
    const pattern = tokens.map((token: string) => {
        if (token === "${year}") {
            captures.push("year");
            return "(\\d{4})";
        }
        if (token === "${month}") {
            captures.push("month");
            return `(${months.map(escapeRegExp).sort((a, b) => b.length - a.length).join("|")})`;
        }
        if (token === "${day}") {
            captures.push("day");
            return "(\\d{1,2})";
        }
        return escapeRegExp(token);
    }).join("");
    const match = normalize(value).match(new RegExp(`^${pattern}$`, "i"));
    if (!match) {
        // 土耳其语月份允许带点与不带点 I 的本地大小写，已匹配的通用输入保持原解释。
        if (!locale && window.siyuan?.config?.lang === "tr") {
            return parseFullDate(value, "tr");
        }
        return;
    }
    const parts: Record<string, string> = {};
    captures.forEach((capture, index) => {
        parts[capture] = match[index + 1];
    });
    return {
        year: Number(parts.year),
        month: months.findIndex((month) => new RegExp(`^${escapeRegExp(month)}$`, "i").test(parts.month)) + 1,
        day: Number(parts.day),
    };
};

const parseDateEndpoint = (value: string, format: TAVDateFormat, allowLunar: boolean): {content: number, isNotTime: boolean} | undefined => {
    const trimmed = value.trim();
    const timeMatch = trimmed.match(/\s+(\d{1,2}):(\d{2})$/);
    const hour = timeMatch ? Number(timeMatch[1]) : 0;
    const minute = timeMatch ? Number(timeMatch[2]) : 0;
    const dateText = timeMatch ? trimmed.substring(0, timeMatch.index).trim() : trimmed;
    const lunar = allowLunar && parseLunarDate(dateText);
    if (lunar) {
        const content = lunarToSolar(lunar, hour, minute);
        return content === undefined ? undefined : {content, isNotTime: !timeMatch};
    }
    let year: number;
    let month: number;
    let day: number;
    if (format === "lunar" || format === "full") {
        const parts = parseFullDate(dateText);
        if (!parts) {
            return parseDateEndpoint(value, "", allowLunar);
        }
        ({year, month, day} = parts);
    } else {
        let match: RegExpMatchArray;
        if (format === "month-day-year") {
            match = dateText.match(/^(\d{1,2})\/(\d{1,2})\/(\d{4})$/);
            if (match) {
                month = Number(match[1]);
                day = Number(match[2]);
                year = Number(match[3]);
            }
        } else if (format === "day-month-year") {
            match = dateText.match(/^(\d{1,2})\/(\d{1,2})\/(\d{4})$/);
            if (match) {
                day = Number(match[1]);
                month = Number(match[2]);
                year = Number(match[3]);
            }
        } else if (format === "year-month-day") {
            match = dateText.match(/^(\d{4})\/(\d{1,2})\/(\d{1,2})$/);
            if (match) {
                year = Number(match[1]);
                month = Number(match[2]);
                day = Number(match[3]);
            }
        } else {
            match = dateText.match(/^(\d{4})-(\d{1,2})-(\d{1,2})$/);
            if (match) {
                year = Number(match[1]);
                month = Number(match[2]);
                day = Number(match[3]);
            }
        }
        if (!match) {
            if (format !== "") {
                return parseDateEndpoint(value, "", allowLunar);
            }
            const parts = parseFullDate(dateText);
            if (!parts) {
                return;
            }
            ({year, month, day} = parts);
        }
    }
    if (hour > 23 || minute > 59 || month < 1 || month > 12 || day < 1 || day > 31) {
        return;
    }
    const parsed = new Date(0);
    parsed.setFullYear(year, month - 1, day);
    parsed.setHours(hour, minute, 0, 0);
    if (parsed.getFullYear() !== year || parsed.getMonth() !== month - 1 || parsed.getDate() !== day ||
        parsed.getHours() !== hour || parsed.getMinutes() !== minute) {
        return;
    }
    return {content: parsed.valueOf(), isNotTime: !timeMatch};
};

export const parseDateValue = (value: string, format: TAVDateFormat = "", allowLunar = true): IAVCellDateValue => {
    const range = typeof window === "undefined" ? undefined : window.siyuan?.languages?._attrView?.lunarRange;
    const normalized = range && allowLunar ? value.replaceAll(` (${range})`, "") : value;
    const endpoints = normalized.split(/\s*→\s*|\s+[~-]\s+/);
    if (endpoints.length > 2) {
        return {content: null, isNotEmpty: false, content2: null, isNotEmpty2: false, hasEndDate: false, isNotTime: true};
    }
    const start = parseDateEndpoint(endpoints[0], format, allowLunar);
    const end = endpoints.length === 2 ? parseDateEndpoint(endpoints[1], format, allowLunar) : undefined;
    if (!start || (endpoints.length === 2 && !end)) {
        return {content: null, isNotEmpty: false, content2: null, isNotEmpty2: false, hasEndDate: false, isNotTime: true};
    }
    return {
        content: start.content,
        isNotEmpty: true,
        content2: end?.content || 0,
        isNotEmpty2: !!end,
        hasEndDate: !!end,
        isNotTime: start.isNotTime && (!end || end.isNotTime),
        formattedContent: "",
    };
};

// 年份在末尾时，只有月日都不超过 12 且不相等的日期需要指定顺序。
export const parseAVPastedDate = (text: string, format: TAVDateFormat): IAVCellDateValue | undefined => {
    const match = text.trim().match(/^(\d{1,4})([-/.年])(\d{1,2})([-/.月])(\d{1,4})(日?)(?:[\sT]+(\d{1,2}):(\d{2})(?::(\d{2}))?)?$/);
    if (!match) return;
    const [, first, sep, middle, secondSep, last, suffix, hour, minute, second] = match;
    if (sep === "年" ? secondSep !== "月" || !suffix : sep !== secondSep || suffix) return;
    let year = first;
    let month = middle;
    let day = last;
    if (first.length !== 4) {
        if (last.length !== 4 || sep === "年") return;
        year = last;
        if (Number(first) === Number(middle) || Number(middle) > 12 || (Number(first) <= 12 && format === "month-day-year")) {
            month = first;
            day = middle;
        } else if (format === "day-month-year" || Number(first) > 12) {
            day = first;
        } else {
            return;
        }
    }
    const date = parseDateValue(year + "-" + month + "-" + day + (hour ? " " + hour + ":" + minute : ""), "", false);
    if (!date.isNotEmpty || Number(second) > 59) return;
    if (second) date.content += Number(second) * 1000;
    return date;
};

export type TAVPasteDateOrder = "month-day-year" | "day-month-year";

export const getAVPasteDateOrder = (values: (string | IAVCellValue)[], excelDates: string[] = []):
    {order?: TAVPasteDateOrder, sample?: string} => {
    let sample: string;
    const orders = new Set<TAVPasteDateOrder>();
    values.forEach((value, index) => {
        if (typeof value !== "string") return;
        const match = value.trim().match(/^(\d{1,2})([-/.])(\d{1,2})\2(\d{4})(?:$|[\sT])/);
        if (!match || Number(match[1]) === Number(match[3])) return;
        const excelDate = excelDates[index];
        if (excelDate) {
            // 底层日期直接用于写入，同时可用来推断同列中只有显示文本的日期。
            const month = Number(excelDate.slice(5, 7));
            const day = Number(excelDate.slice(8, 10));
            if (excelDate.slice(0, 4) !== match[4]) return;
            if (Number(match[1]) === month && Number(match[3]) === day) orders.add("month-day-year");
            if (Number(match[1]) === day && Number(match[3]) === month) orders.add("day-month-year");
            return;
        }
        if (!parseAVPastedDate(value, "month-day-year")) return;
        if (Number(match[1]) > 12) orders.add("day-month-year");
        else if (Number(match[3]) > 12) orders.add("month-day-year");
        else sample ||= value.trim();
    });
    if (!sample) return {};
    return orders.size === 1 ? {order: orders.values().next().value} : {sample};
};

export const getLabelByDateFormat = (format: TAVDateFormat = "") => {
    if (format === "lunar") {
        return window.siyuan.languages._attrView.lunarCalendar;
    }
    if (format === "full") {
        return window.siyuan.languages._attrView.fullDate;
    }
    if (format === "month-day-year") {
        return "MM/DD/YYYY";
    }
    if (format === "day-month-year") {
        return "DD/MM/YYYY";
    }
    if (format === "year-month-day") {
        return "YYYY/MM/DD";
    }
    return "YYYY-MM-DD";
};
