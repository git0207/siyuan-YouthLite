export const updateMenuGroupsOnMutation = (records: MutationRecord[]) => {
    const containers = new Set<Element>();
    records.forEach((record) => {
        const target = record.target as Element;
        if (record.type === "childList" && target.classList?.contains("b3-menu__items")) {
            containers.add(target);
        }
    });
    containers.forEach(updateMenuItemGroupClasses);
};

export const updateMenuItemGroupClasses = (itemsElement: Element) => {
    const itemElements = Array.from(itemsElement.children).filter((element) =>
        element.classList.contains("b3-menu__item")) as HTMLElement[];
    // 仅写入实际变化，避免与内嵌控件的属性观察器互相触发。
    const setClass = (element: Element, name: string, enabled: boolean) => {
        if (element.classList.contains(name) === enabled) { return; }
        if (enabled) { element.classList.add(name); } else { element.classList.remove(name); }
    };
    if (itemsElement.closest(".b3-menu--compact-icons")) {
        const hasLeadingIcon = itemElements.some(item => !item.classList.contains("fn__none") &&
            !item.classList.contains("b3-menu__title") && Array.from(item.children).some(icon =>
            icon.classList.contains("b3-menu__icon") && !icon.classList.contains("b3-menu__icon--small") &&
            !icon.classList.contains("b3-menu__icon--placeholder") && !icon.classList.contains("fn__none")));
        setClass(itemsElement, "b3-menu__items--no-leading-icons", !hasLeadingIcon);
    }
    setClass(itemsElement, "b3-menu__items--menu", itemElements.length > 0);
    if (itemElements.length === 0) {
        return;
    }
    const firstItems = new Set<HTMLElement>();
    const lastItems = new Set<HTMLElement>();
    let groupElements: HTMLElement[] = [];
    const updateGroup = () => {
        if (groupElements.length === 0) {
            return;
        }
        firstItems.add(groupElements[0]);
        lastItems.add(groupElements[groupElements.length - 1]);
        groupElements = [];
    };
    Array.from(itemsElement.children).forEach((element: HTMLElement) => {
        if (element.classList.contains("fn__none")) {
            return;
        }
        if (element.classList.contains("b3-menu__separator") || element.classList.contains("b3-menu__title")) {
            updateGroup();
        } else if (element.classList.contains("b3-menu__item")) {
            groupElements.push(element);
        }
    });
    updateGroup();
    itemElements.forEach(element => {
        setClass(element, "b3-menu__item--group-first", firstItems.has(element));
        setClass(element, "b3-menu__item--group-last", lastItems.has(element));
    });
};

// 简洁方案只把高频块操作留在第一层，其余常用操作收进「更多」。
const SIMPLE_BLOCK_MENU_COMMON_ACTIONS: ReadonlySet<string> = new Set([
    "turnInto",
    "copy",
    "cut",
    "move",
    "delete",
    "insertBefore",
    "insertAfter",
    "attr",
    "appearance",
    "listBlock",
    "tabs",
    "superBlock",
    "code",
    "table",
    "database",
    "assetVideo",
    "assetAudio",
    "assetIFrame",
    "html",
    "blockEmbed",
]);

export interface ISimpleBlockMenuEntry {
    id: string;
    separator: boolean;
    advanced: boolean;
}

export interface ISimpleBlockMenuPlan {
    commonGroups: number[][];
    advancedGroups: number[][];
}

// 按原有分隔线分组，使「更多」中的操作仍保持原来的分组顺序。
export const planSimpleBlockMenu = (entries: ISimpleBlockMenuEntry[]): ISimpleBlockMenuPlan => {
    const groups: Array<{common: number[]; advanced: number[]}> = [{common: [], advanced: []}];
    entries.forEach((entry, index) => {
        if (entry.separator) {
            const current = groups[groups.length - 1];
            if (current.common.length > 0 || current.advanced.length > 0) {
                groups.push({common: [], advanced: []});
            }
            return;
        }
        const current = groups[groups.length - 1];
        (entry.advanced ? current.advanced : current.common).push(index);
    });
    return {
        commonGroups: groups.map((group) => group.common).filter((group) => group.length > 0),
        advancedGroups: groups.map((group) => group.advanced).filter((group) => group.length > 0),
    };
};

const isSimpleEntryVisibilityActive = () => {
    if (typeof window === "undefined") {
        return false;
    }
    const visibility = window.siyuan?.config?.appearance?.entryVisibility;
    if (!visibility) {
        return false;
    }
    if (visibility.active === "simple") {
        return true;
    }
    if (visibility.active === "full") {
        return false;
    }
    return visibility.profiles?.find((profile) => profile.id === visibility.active)?.defaults === "simple";
};

const createMenuSeparator = () => {
    const separator = document.createElement("button");
    separator.className = "b3-menu__separator";
    return separator;
};

const createMoreMenuItem = () => {
    const more = document.createElement("button");
    more.className = "b3-menu__item";
    more.dataset.id = "youth-lite-more";
    more.setAttribute("data-youth-lite-more", "true");
    more.setAttribute("aria-haspopup", "menu");
    more.innerHTML = '<svg class="b3-menu__icon"><use xlink:href="#iconMore"></use></svg>' +
        '<span class="b3-menu__label"></span>' +
        '<svg class="b3-menu__icon b3-menu__icon--small"><use xlink:href="#iconRight"></use></svg>' +
        '<div class="b3-menu__submenu"><div class="b3-menu__items"></div></div>';
    (more.querySelector(".b3-menu__label") as HTMLElement).textContent = window.siyuan.languages.more || "More";
    return more;
};

// 简洁方案下仅调整块菜单的第一层布局；显隐仍由入口显隐配置决定，完整方案不受影响。
export const groupSimpleBlockMenu = (menuElement: HTMLElement, scope: string): boolean => {
    if (!isSimpleEntryVisibilityActive()) {
        return false;
    }
    const itemsElement = (menuElement.querySelector(":scope > .b3-menu__items") ||
        menuElement.lastElementChild) as HTMLElement | null;
    if (!itemsElement || itemsElement.querySelector(":scope > .b3-menu__item[data-youth-lite-more]")) {
        return false;
    }
    const children = Array.from(itemsElement.children) as HTMLElement[];
    if (children.length === 0) {
        return false;
    }
    const entries = children.map((child) => {
        const id = child.getAttribute("data-id") || "";
        const separator = child.classList.contains("b3-menu__separator");
        const plugin = id === "plugin" || id.startsWith("plugin:");
        const advanced = !separator && child.classList.contains("b3-menu__item") && !!id && !plugin &&
            !SIMPLE_BLOCK_MENU_COMMON_ACTIONS.has(id);
        return {id, separator, advanced};
    });
    const plan = planSimpleBlockMenu(entries);
    if (plan.commonGroups.length === 0 || plan.advancedGroups.length === 0) {
        return false;
    }
    const resolveGroups = (groups: number[][]) => groups.map((group) => group.map((index) => children[index]));
    const commonGroups = resolveGroups(plan.commonGroups);
    const advancedGroups = resolveGroups(plan.advancedGroups);
    advancedGroups.forEach((group) => group.forEach((item) => {
        const id = item.getAttribute("data-id");
        if (id) {
            item.setAttribute("data-youth-lite-entry-path", `${scope}.${id}`);
        }
    }));
    const more = createMoreMenuItem();
    const advancedItems = more.querySelector(".b3-menu__submenu > .b3-menu__items") as HTMLElement;
    advancedGroups.forEach((group, index) => {
        if (index > 0) {
            advancedItems.append(createMenuSeparator());
        }
        group.forEach((item) => advancedItems.append(item));
    });
    itemsElement.replaceChildren();
    commonGroups.forEach((group, index) => {
        if (index > 0) {
            itemsElement.append(createMenuSeparator());
        }
        group.forEach((item) => itemsElement.append(item));
    });
    itemsElement.append(createMenuSeparator());
    itemsElement.append(more);
    return true;
};
