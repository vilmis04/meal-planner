/*
 * The part of supabase-js's query builder the composables use, sent to the server's data gateway (POST /data/query
 * and /data/rpc/{name}), which runs each query as the signed-in user under the same row level security policies
 * PostgREST did. The answers have supabase-js's shape ({ data, error, count, status }), so the composables kept their
 * queries and their error handling.
 */
import { sendJsonRequest } from "./fetch";

type FilterOperator = "eq" | "neq" | "gt" | "gte" | "lt" | "lte" | "like" | "ilike" | "in" | "is" | "cs" | "cd";
type QueryMethod = "select" | "insert" | "upsert" | "update" | "delete";

export interface DataError {
  message: string;
  code: string;
  details: string;
  hint: string;
}

// The composables check each answer's shape themselves (with zod or by hand), as they did with untyped supabase-js.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type UncheckedData = any;

export interface DataResponse {
  data: UncheckedData;
  error: DataError | null;
  count: number | null;
  status: number;
}

interface Filter {
  column: string;
  operator: FilterOperator;
  value: unknown;
  negate: boolean;
}

interface Order {
  column: string;
  ascending: boolean;
  nullsFirst?: boolean;
  referencedTable?: string;
}

interface QueryBody {
  table: string;
  method: QueryMethod;
  select: string;
  filters: Filter[];
  order: Order[];
  offset?: number;
  limit?: number;
  single?: "one" | "maybe";
  count?: "exact";
  values?: unknown;
  onConflict?: string;
  ignoreDuplicates?: boolean;
}

interface OrderOptions {
  ascending?: boolean;
  nullsFirst?: boolean;
  referencedTable?: string;
}

interface SelectOptions {
  count?: "exact";
}

interface UpsertOptions {
  onConflict?: string;
  ignoreDuplicates?: boolean;
}

const QUERY_URL = "/data/query";
const RPC_URL_PREFIX = "/data/rpc/";
const OPERATOR_ALIASES: Partial<Record<string, FilterOperator>> = { contains: "cs", containedBy: "cd" };

export class QueryBuilder implements PromiseLike<DataResponse> {
  private readonly body: QueryBody;

  constructor(table: string) {
    this.body = { table, method: "select", select: "", filters: [], order: [] };
  }

  // Before insert, update, upsert or delete: the columns to read. After them: the changed rows to answer with.
  select(columns = "*", { count }: SelectOptions = {}): this {
    this.body.select = columns;
    if (count) {
      this.body.count = count;
    }
    return this;
  }

  insert(values: unknown): this {
    return this.mutate("insert", values);
  }

  upsert(values: unknown, { onConflict, ignoreDuplicates }: UpsertOptions = {}): this {
    this.mutate("upsert", values);
    this.body.onConflict = onConflict;
    this.body.ignoreDuplicates = ignoreDuplicates;
    return this;
  }

  update(values: unknown): this {
    return this.mutate("update", values);
  }

  delete(): this {
    return this.mutate("delete", undefined);
  }

  eq(column: string, value: unknown): this {
    return this.where(column, "eq", value);
  }

  neq(column: string, value: unknown): this {
    return this.where(column, "neq", value);
  }

  gt(column: string, value: unknown): this {
    return this.where(column, "gt", value);
  }

  gte(column: string, value: unknown): this {
    return this.where(column, "gte", value);
  }

  lt(column: string, value: unknown): this {
    return this.where(column, "lt", value);
  }

  lte(column: string, value: unknown): this {
    return this.where(column, "lte", value);
  }

  like(column: string, pattern: string): this {
    return this.where(column, "like", pattern);
  }

  ilike(column: string, pattern: string): this {
    return this.where(column, "ilike", pattern);
  }

  in(column: string, values: readonly unknown[]): this {
    return this.where(column, "in", values);
  }

  is(column: string, value: null | boolean): this {
    return this.where(column, "is", value);
  }

  contains(column: string, value: unknown): this {
    return this.where(column, "cs", value);
  }

  containedBy(column: string, value: unknown): this {
    return this.where(column, "cd", value);
  }

  // supabase-js's .not(column, operator, value): the operator by its PostgREST name ("eq", "is", "cs").
  not(column: string, operator: string, value: unknown): this {
    const resolved = OPERATOR_ALIASES[operator] ?? (operator as FilterOperator);
    this.body.filters.push({ column, operator: resolved, value, negate: true });
    return this;
  }

  order(column: string, { ascending = true, nullsFirst, referencedTable }: OrderOptions = {}): this {
    this.body.order.push({ column, ascending, nullsFirst, referencedTable });
    return this;
  }

  range(from: number, to: number): this {
    this.body.offset = from;
    this.body.limit = to - from + 1;
    return this;
  }

  limit(count: number): this {
    this.body.limit = count;
    return this;
  }

  single(): this {
    this.body.single = "one";
    return this;
  }

  maybeSingle(): this {
    this.body.single = "maybe";
    return this;
  }

  then<TResult1 = DataResponse, TResult2 = never>(
    onFulfilled?: ((value: DataResponse) => TResult1 | PromiseLike<TResult1>) | null,
    onRejected?: ((reason: unknown) => TResult2 | PromiseLike<TResult2>) | null,
  ): PromiseLike<TResult1 | TResult2> {
    return sendToGateway(QUERY_URL, this.body).then(onFulfilled, onRejected);
  }

  private mutate(method: QueryMethod, values: unknown): this {
    this.body.method = method;
    this.body.values = values;
    return this;
  }

  private where(column: string, operator: FilterOperator, value: unknown): this {
    this.body.filters.push({ column, operator, value, negate: false });
    return this;
  }
}

export const dataClient = {
  from: (table: string) => new QueryBuilder(table),
  rpc: (name: string, args: Record<string, unknown> = {}): Promise<DataResponse> =>
    sendToGateway(`${RPC_URL_PREFIX}${encodeURIComponent(name)}`, args),
};

export type DataClient = typeof dataClient;

// The gateway answers 200 with the result in the body; anything else (no network, an expired CSRF token, a crash) is
// turned into an error answer here, so callers never see a rejected promise.
async function sendToGateway(url: string, body: unknown): Promise<DataResponse> {
  try {
    const response = await sendJsonRequest(url, { method: "POST", body });
    const result: unknown = await response.json();
    if (response.ok && isDataResponse(result)) {
      return { data: result.data, error: result.error, count: result.count ?? null, status: result.status };
    }
    return failure(response.status, `Unexpected answer from ${url}`);
  } catch (error) {
    return failure(0, error instanceof Error ? error.message : String(error));
  }
}

function isDataResponse(value: unknown): value is DataResponse {
  return typeof value === "object" && value !== null && "data" in value && "error" in value && "status" in value;
}

function failure(status: number, message: string): DataResponse {
  return { data: null, error: { message, code: "", details: "", hint: "" }, count: null, status };
}
