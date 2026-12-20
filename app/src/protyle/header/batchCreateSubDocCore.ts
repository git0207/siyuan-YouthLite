import {createdDocumentID} from "../../util/documentCreate";

export const BATCH_CREATE_SUB_DOC_LIMIT = 50;

export const isSubDocBatchWithinLimit = (count: number) => count <= BATCH_CREATE_SUB_DOC_LIMIT;

export interface ISubDocNamePlan {
    names: string[];
    skipped: number;
}

export interface ISubDocCreateResponse {
    code: number;
    data?: unknown;
    msg?: string;
}

export interface ISubDocCreateFailure {
    name: string;
    message: string;
}

export interface ISubDocCreateResult {
    created: string[];
    failure?: ISubDocCreateFailure;
}

export const planSubDocNames = (input: string, existingNames: ReadonlySet<string>,
                                normalizeName: (name: string) => string): ISubDocNamePlan => {
    const names: string[] = [];
    const seen = new Set<string>();
    let skipped = 0;
    for (const line of input.split(/\r\n|[\n\r\u2028\u2029]/)) {
        const trimmed = line.trim();
        if (!trimmed) {
            continue;
        }
        const name = normalizeName(trimmed);
        if (!name) {
            continue;
        }
        if (seen.has(name) || existingNames.has(name)) {
            skipped++;
            continue;
        }
        seen.add(name);
        names.push(name);
    }
    return {names, skipped};
};

export const createSubDocBatch = async (names: string[], create: (name: string) => Promise<ISubDocCreateResponse>,
                                        fallbackMessage: string): Promise<ISubDocCreateResult> => {
    const created: string[] = [];
    for (const name of names) {
        let response: ISubDocCreateResponse;
        try {
            response = await create(name);
        } catch (error) {
            return {
                created,
                failure: {name, message: error instanceof Error && error.message ? error.message : fallbackMessage},
            };
        }
        const id = createdDocumentID(response?.data);
        if (response?.code !== 0 || !id) {
            if (id) {
                created.push(name);
            }
            return {created, failure: {name, message: response?.msg || fallbackMessage}};
        }
        created.push(name);
    }
    return {created};
};
