import {pageSVG, type PageState} from "../../emoji/pageIcon";

export interface HomeDoc extends PageState {
    id: string;
    title: string;
    box: string;
    hpath: string;
}

const commonTitles = ["备忘录", "随写", "记账", "账本", "绩效", "绩效合计", "收支统计"];

// Only fixed document titles are matched. A month or a diary entry is not a year directory.
export const homeQuery = `SELECT id, box, content AS title, hpath FROM blocks
WHERE type = 'd' AND (content IN ('${commonTitles.join("','")}')
OR (content GLOB '[12][0-9][0-9][0-9]*'
AND lower(replace(substr(content, 5), ' ', '')) IN ('年','年record','年记录','年记账','年账本','年收支')))
ORDER BY content DESC, box, hpath, id LIMIT 128`;

export const resolveHomeDocIcon = (defaultIcon: string, isDatabase?: boolean, hasContent?: boolean) =>
    !isDatabase && hasContent === undefined ? defaultIcon : pageSVG({isDatabase, hasContent});

export const applyHomeDatabaseFlags = (
    docs: HomeDoc[],
    infos?: ReadonlyArray<PageState & {id?: string, rootID?: string}>,
): HomeDoc[] => {
    const states = new Map<string, PageState>();
    for (const info of infos || []) {
        if (!info) continue;
        const state = {isDatabase: info.isDatabase, hasContent: !!info.hasContent || info.subFileCount > 0};
        if (info.id) states.set(info.id, state);
        if (info.rootID) states.set(info.rootID, state);
    }
    return docs.map(doc => states.has(doc.id) ? {...doc, ...states.get(doc.id)} : doc);
};

export const splitHomeDocs = (docs: HomeDoc[]) => {
    const common = docs.filter(doc => commonTitles.includes(doc.title));
    common.sort((a, b) => commonTitles.indexOf(a.title) - commonTitles.indexOf(b.title));
    const years = docs.filter(doc => !commonTitles.includes(doc.title));
    return {common, years};
};
