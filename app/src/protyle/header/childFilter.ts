export const MOBILE_CHILD_FILTER_THRESHOLD = 6;

export const shouldShowChildFilter = (visibleCount: number, mobile: boolean) =>
    mobile && visibleCount >= MOBILE_CHILD_FILTER_THRESHOLD;

export const matchesChildFilter = (title: string, query: string) => {
    const normalized = query.trim().toLowerCase();
    if (!normalized) {
        return true;
    }
    return title.toLowerCase().includes(normalized);
};

export const mountMobileChildFilter = (list: HTMLElement) => {
    const wrapper = document.createElement("div");
    wrapper.className = "protyle-children__filter";
    const input = document.createElement("input");
    input.type = "search";
    input.className = "b3-text-field protyle-children__filter-input";
    input.placeholder = "筛选子文档...";
    input.setAttribute("aria-label", "筛选子文档");
    input.setAttribute("autocomplete", "off");
    wrapper.append(input);

    const empty = document.createElement("div");
    empty.className = "protyle-children__empty fn__none";
    empty.textContent = "没有匹配的子文档";

    input.addEventListener("input", () => {
        const query = input.value;
        let matched = 0;
        list.querySelectorAll<HTMLElement>(".protyle-children__line").forEach((line) => {
            const button = line.querySelector<HTMLButtonElement>(".b3-list-item");
            const visible = matchesChildFilter(button?.title || button?.textContent || "", query);
            line.classList.toggle("fn__none", !visible);
            if (visible) {
                matched++;
            }
        });
        empty.classList.toggle("fn__none", matched > 0);
    });
    input.addEventListener("click", (event) => {
        event.stopPropagation();
    });

    list.prepend(wrapper);
    list.append(empty);
};
