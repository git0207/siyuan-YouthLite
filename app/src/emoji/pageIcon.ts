export interface PageState {
    isDatabase?: boolean;
    hasContent?: boolean;
    subFileCount?: number;
}

export const pageIcon = (page: PageState, children = page?.subFileCount) =>
    page?.isDatabase ? "database" : page?.hasContent || children > 0 ? "folder" : "file";

export const pageSVG = (page: PageState) =>
    ({database: "iconTablePage", folder: "iconFileText", file: "iconFile"})[pageIcon(page)];
