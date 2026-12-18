package dataapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"go.laravel.com/db"
)

// Query is one request of resources/js/utils/dataClient.ts, as PostgREST would have received it.
type Query struct {
	Table   string   `json:"table"`
	Method  string   `json:"method"`
	Select  string   `json:"select"`
	Filters []Filter `json:"filters"`
	Order   []Order  `json:"order"`
	Offset  *int     `json:"offset"`
	Limit   *int     `json:"limit"`
	// Single is "one" (exactly one row, as an object), "maybe" (at most one, or null) or empty (an array).
	Single string `json:"single"`
	// Count is "exact" to answer the number of matching rows as well.
	Count            string          `json:"count"`
	Values           json.RawMessage `json:"values"`
	OnConflict       string          `json:"onConflict"`
	IgnoreDuplicates bool            `json:"ignoreDuplicates"`
}

type Filter struct {
	// Column is a column of the table, or "embedded.column" for a column of an embedded table.
	Column   string          `json:"column"`
	Operator string          `json:"operator"`
	Value    json.RawMessage `json:"value"`
	Negate   bool            `json:"negate"`
}

type Order struct {
	Column          string `json:"column"`
	Ascending       bool   `json:"ascending"`
	NullsFirst      *bool  `json:"nullsFirst"`
	ReferencedTable string `json:"referencedTable"`
}

// Result is PostgREST's answer as supabase-js gave it to the app: data or error, and the count when asked for.
type Result struct {
	Data   json.RawMessage `json:"data"`
	Count  *int            `json:"count"`
	Error  *Error          `json:"error"`
	Status int             `json:"status"`
}

type Error struct {
	Message string `json:"message"`
	Code    string `json:"code"`
	Details string `json:"details"`
	Hint    string `json:"hint"`
}

const (
	methodSelect = "select"
	methodUpdate = "update"
	methodInsert = "insert"
	methodUpsert = "upsert"
	methodDelete = "delete"
)

// Parameter tokens hold a NUL, which neither a quoted identifier nor the SQL this package writes can contain.
const (
	parameterTokenPrefix = "\x00p"
	parameterTokenSuffix = "\x00"
)

var comparisonOperators = map[string]string{
	"eq": "=", "neq": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<=",
	"like": "like", "ilike": "ilike", "cs": "@>", "cd": "<@",
}

// Run answers the query on ctx's transaction, which rls.AsUser or rls.AsService has given its database role.
func Run(ctx context.Context, query Query) Result {
	loaded, err := schemaOf(ctx)
	if err != nil {
		return failure(err)
	}

	b := &builder{schema: loaded}
	switch query.Method {
	case "", methodSelect:
		return b.runSelect(ctx, query)
	case methodUpdate, methodInsert, methodUpsert, methodDelete:
		return b.runMutation(ctx, query)
	}

	return requestFailure("unknown method %q", query.Method)
}

// Read runs one select as the given user (the service role when userID is empty) and decodes its rows.
func Read[T any](ctx context.Context, userID string, query Query) (T, error) {
	return Rows[T](As(ctx, userID, func(ctx context.Context) Result { return Run(ctx, query) }))
}

// Rows decodes a successful result's data, or returns its error.
func Rows[T any](result Result) (T, error) {
	var rows T
	if result.Error != nil {
		return rows, fmt.Errorf("%s (%s)", result.Error.Message, result.Error.Code)
	}

	return rows, json.Unmarshal(result.Data, &rows)
}

type builder struct {
	schema     *schema
	parameters []any
	aliasCount int
}

func (b *builder) runSelect(ctx context.Context, query Query) Result {
	target, ok := b.schema.tables[query.Table]
	if !ok {
		return requestFailure("unknown table %q", query.Table)
	}
	items, err := parseSelect(query.Select)
	if err != nil {
		return requestFailureOf(err)
	}

	alias := b.nextAlias()
	list, where, err := b.selection(target, alias, items, query.Filters, query.Order)
	if err != nil {
		return requestFailureOf(err)
	}
	order, err := b.orderBy(target, alias, topLevelOrders(query.Order))
	if err != nil {
		return requestFailureOf(err)
	}

	inner := fmt.Sprintf("select %s from public.%s %s%s%s", list, quoteIdentifier(target.name), alias, whereClause(where), order)
	if query.Limit != nil {
		inner += " limit " + strconv.Itoa(max(*query.Limit, 0))
	}
	if query.Offset != nil {
		inner += " offset " + strconv.Itoa(max(*query.Offset, 0))
	}

	result := b.jsonResult(ctx, "select coalesce(json_agg(s), '[]'::json)::text from ("+inner+") s")
	if result.Error != nil {
		return result
	}

	if query.Count == "exact" {
		countBuilder := &builder{schema: b.schema}
		countAlias := countBuilder.nextAlias()
		_, countWhere, err := countBuilder.selection(target, countAlias, items, query.Filters, nil)
		if err != nil {
			return requestFailureOf(err)
		}
		count, err := countBuilder.queryText(ctx,
			fmt.Sprintf("select count(*)::text from public.%s %s%s", quoteIdentifier(target.name), countAlias, whereClause(countWhere)))
		if err != nil {
			return failure(err)
		}
		number, err := strconv.Atoi(*count)
		if err != nil {
			return failure(err)
		}
		result.Count = &number
	}

	return single(result, query.Single)
}

func (b *builder) runMutation(ctx context.Context, query Query) Result {
	target, ok := b.schema.tables[query.Table]
	if !ok {
		return requestFailure("unknown table %q", query.Table)
	}
	alias := b.nextAlias()

	var statement string
	var err error
	switch query.Method {
	case methodUpdate:
		statement, err = b.update(target, alias, query)
	case methodDelete:
		statement, err = b.delete(target, alias, query)
	default:
		statement, err = b.insert(target, alias, query)
	}
	if err != nil {
		return requestFailureOf(err)
	}

	returning, err := b.returning(target, query.Select)
	if err != nil {
		return requestFailureOf(err)
	}
	if returning == "" {
		if err := b.exec(ctx, statement); err != nil {
			return failure(err)
		}

		return Result{Data: json.RawMessage("null"), Status: http.StatusOK}
	}

	result := b.jsonResult(ctx, "with m as ("+statement+" returning "+returning+") select coalesce(json_agg(m), '[]'::json)::text from m")

	return single(result, query.Single)
}

// jsonResult answers the JSON text sql selects; a null answers JSON null.
func (b *builder) jsonResult(ctx context.Context, sql string) Result {
	data, err := b.queryText(ctx, sql)
	if err != nil {
		return failure(err)
	}
	if data == nil {
		return Result{Data: json.RawMessage("null"), Status: http.StatusOK}
	}

	return Result{Data: json.RawMessage(*data), Status: http.StatusOK}
}

func (b *builder) update(target *table, alias string, query Query) (string, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(query.Values, &values); err != nil || len(values) == 0 {
		return "", errors.New("update needs an object of values")
	}

	columns := sortedKeys(values)
	assignments := make([]string, 0, len(columns))
	for _, name := range columns {
		entry, ok := target.byName[name]
		if !ok {
			return "", fmt.Errorf("unknown column %q of %q", name, target.name)
		}
		assignments = append(assignments, quoteIdentifier(name)+" = "+b.value(entry.dataType, values[name]))
	}

	where, err := b.filters(target, alias, query.Filters)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("update public.%s as %s set %s%s",
		quoteIdentifier(target.name), alias, strings.Join(assignments, ", "), whereClause(where)), nil
}

func (b *builder) delete(target *table, alias string, query Query) (string, error) {
	where, err := b.filters(target, alias, query.Filters)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("delete from public.%s as %s%s", quoteIdentifier(target.name), alias, whereClause(where)), nil
}

func (b *builder) insert(target *table, alias string, query Query) (string, error) {
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(query.Values, &rows); err != nil {
		var row map[string]json.RawMessage
		if err := json.Unmarshal(query.Values, &row); err != nil {
			return "", errors.New("insert needs an object or an array of objects")
		}
		rows = []map[string]json.RawMessage{row}
	}
	if len(rows) == 0 {
		return "", errors.New("insert needs at least one row")
	}

	var columns []string
	for _, row := range rows {
		for _, name := range sortedKeys(row) {
			if !slices.Contains(columns, name) {
				columns = append(columns, name)
			}
		}
	}

	quotedColumns := make([]string, 0, len(columns))
	for _, name := range columns {
		if _, ok := target.byName[name]; !ok {
			return "", fmt.Errorf("unknown column %q of %q", name, target.name)
		}
		quotedColumns = append(quotedColumns, quoteIdentifier(name))
	}

	tuples := make([]string, 0, len(rows))
	for _, row := range rows {
		values := make([]string, 0, len(columns))
		for _, name := range columns {
			raw, ok := row[name]
			if !ok {
				raw = json.RawMessage("null")
			}
			values = append(values, b.value(target.byName[name].dataType, raw))
		}
		tuples = append(tuples, "("+strings.Join(values, ", ")+")")
	}

	statement := fmt.Sprintf("insert into public.%s as %s (%s) values %s",
		quoteIdentifier(target.name), alias, strings.Join(quotedColumns, ", "), strings.Join(tuples, ", "))
	if query.Method != methodUpsert {
		return statement, nil
	}

	var conflictColumns []string
	for _, name := range strings.Split(query.OnConflict, ",") {
		name = strings.TrimSpace(name)
		if _, ok := target.byName[name]; !ok {
			return "", fmt.Errorf("unknown conflict column %q of %q", name, target.name)
		}
		conflictColumns = append(conflictColumns, quoteIdentifier(name))
	}
	if query.IgnoreDuplicates {
		return statement + " on conflict (" + strings.Join(conflictColumns, ", ") + ") do nothing", nil
	}

	// The conflict columns already hold their values, and setting them would need an UPDATE grant on them, which a
	// table like user_recipe_preferences gives only for the columns that may change.
	updates := make([]string, 0, len(quotedColumns))
	for _, quoted := range quotedColumns {
		if !slices.Contains(conflictColumns, quoted) {
			updates = append(updates, quoted+" = excluded."+quoted)
		}
	}
	if len(updates) == 0 {
		return statement + " on conflict (" + strings.Join(conflictColumns, ", ") + ") do nothing", nil
	}

	return statement + " on conflict (" + strings.Join(conflictColumns, ", ") + ") do update set " + strings.Join(updates, ", "), nil
}

// returning is the column list a mutation answers with; a mutation answers plain columns only.
func (b *builder) returning(target *table, source string) (string, error) {
	if strings.TrimSpace(source) == "" {
		return "", nil
	}
	items, err := parseSelect(source)
	if err != nil {
		return "", err
	}

	var columns []string
	for _, item := range items {
		switch {
		case item.isEmbed:
			return "", errors.New("a change cannot embed other tables in its answer")
		case item.isStar:
			for _, entry := range target.columns {
				columns = append(columns, quoteIdentifier(entry.name))
			}
		default:
			if _, ok := target.byName[item.name]; !ok {
				return "", fmt.Errorf("unknown column %q of %q", item.name, target.name)
			}
			columns = append(columns, quoteIdentifier(item.name)+" as "+quoteIdentifier(item.key()))
		}
	}

	return strings.Join(columns, ", "), nil
}

// selection is the select list of items on target (as alias) and the conditions of its filters, including the
// existence of the !inner embeddings.
func (b *builder) selection(target *table, alias string, items []selectItem, filters []Filter, orders []Order) (string, []string, error) {
	ownFilters, embeddedFilters := splitFilters(filters)
	where, err := b.filters(target, alias, ownFilters)
	if err != nil {
		return "", nil, err
	}

	var list []string
	for _, item := range items {
		switch {
		case item.isStar:
			for _, entry := range target.columns {
				list = append(list, alias+"."+quoteIdentifier(entry.name))
			}
		case item.isEmbed:
			expression, condition, err := b.embed(target, alias, item, embeddedFilters[item.key()], embeddedOrders(orders, item.key()))
			if err != nil {
				return "", nil, err
			}
			list = append(list, expression+" as "+quoteIdentifier(item.key()))
			if item.isInner {
				where = append(where, condition)
			}
		default:
			if _, ok := target.byName[item.name]; !ok {
				return "", nil, fmt.Errorf("unknown column %q of %q", item.name, target.name)
			}
			list = append(list, alias+"."+quoteIdentifier(item.name)+" as "+quoteIdentifier(item.key()))
		}
	}

	for key := range embeddedFilters {
		if !slices.ContainsFunc(items, func(item selectItem) bool { return item.isEmbed && item.key() == key }) {
			return "", nil, fmt.Errorf("a filter names %q, which the select does not embed", key)
		}
	}

	return strings.Join(list, ", "), where, nil
}

// embed is the expression of an embedded table (an object for a many-to-one relationship, an array for a
// one-to-many one) and the condition that a matching row exists, for !inner.
func (b *builder) embed(parent *table, parentAlias string, item selectItem, filters []Filter, orders []Order) (string, string, error) {
	related, ok := b.schema.tables[item.name]
	if !ok {
		return "", "", fmt.Errorf("unknown table %q", item.name)
	}
	relationship, isToOne, err := b.relationship(parent, related, item.hint)
	if err != nil {
		return "", "", err
	}

	alias := b.nextAlias()
	join := make([]string, 0, len(relationship.columns))
	for index := range relationship.columns {
		if isToOne {
			join = append(join, alias+"."+quoteIdentifier(relationship.refColumns[index])+" = "+parentAlias+"."+quoteIdentifier(relationship.columns[index]))
		} else {
			join = append(join, alias+"."+quoteIdentifier(relationship.columns[index])+" = "+parentAlias+"."+quoteIdentifier(relationship.refColumns[index]))
		}
	}

	list, where, err := b.selection(related, alias, item.children, filters, orders)
	if err != nil {
		return "", "", err
	}
	where = append(join, where...)
	from := fmt.Sprintf("from public.%s %s%s", quoteIdentifier(related.name), alias, whereClause(where))
	condition := "exists (select 1 " + from + ")"

	if isToOne || relationship.isUnique {
		return fmt.Sprintf("(select row_to_json(s) from (select %s %s limit 1) s)", list, from), condition, nil
	}

	order, err := b.orderBy(related, alias, topLevelOrders(orders))
	if err != nil {
		return "", "", err
	}

	return fmt.Sprintf("(select coalesce(json_agg(s), '[]'::json) from (select %s %s%s) s)", list, from, order), condition, nil
}

// relationship finds the one foreign key between parent and related: parent's own (many-to-one) or related's
// (one-to-many). A hint names the key, or its column, when there are several.
func (b *builder) relationship(parent, related *table, hint string) (foreignKey, bool, error) {
	type candidate struct {
		key     foreignKey
		isToOne bool
	}
	var candidates []candidate
	for _, key := range b.schema.foreignKeys {
		matchesHint := hint == "" || key.name == hint || len(key.columns) == 1 && key.columns[0] == hint
		if !matchesHint {
			continue
		}
		if key.table == parent.name && key.refTable == related.name {
			candidates = append(candidates, candidate{key, true})
		} else if key.table == related.name && key.refTable == parent.name {
			candidates = append(candidates, candidate{key, false})
		}
	}

	switch len(candidates) {
	case 1:
		return candidates[0].key, candidates[0].isToOne, nil
	case 0:
		return foreignKey{}, false, fmt.Errorf("no relationship between %q and %q", parent.name, related.name)
	}

	return foreignKey{}, false, fmt.Errorf("more than one relationship between %q and %q: name one with !", parent.name, related.name)
}

func (b *builder) filters(target *table, alias string, filters []Filter) ([]string, error) {
	conditions := make([]string, 0, len(filters))
	for _, filter := range filters {
		entry, ok := target.byName[filter.Column]
		if !ok {
			return nil, fmt.Errorf("unknown column %q of %q", filter.Column, target.name)
		}
		column := alias + "." + quoteIdentifier(filter.Column)

		condition, err := b.condition(column, entry.dataType, filter)
		if err != nil {
			return nil, err
		}
		if filter.Negate {
			condition = "not (" + condition + ")"
		}
		conditions = append(conditions, condition)
	}

	return conditions, nil
}

func (b *builder) condition(column, dataType string, filter Filter) (string, error) {
	switch filter.Operator {
	case "is":
		switch strings.TrimSpace(string(filter.Value)) {
		case "null":
			return column + " is null", nil
		case "true":
			return column + " is true", nil
		case "false":
			return column + " is false", nil
		}

		return "", fmt.Errorf("is takes null, true or false, not %s", filter.Value)
	case "in":
		var values []json.RawMessage
		if err := json.Unmarshal(filter.Value, &values); err != nil {
			return "", errors.New("in takes an array")
		}

		return fmt.Sprintf("%s = any(array(select v::%s from jsonb_array_elements_text(%s::jsonb) v))",
			column, dataType, b.parameter(string(filter.Value))), nil
	}

	operator, ok := comparisonOperators[filter.Operator]
	if !ok {
		return "", fmt.Errorf("unknown operator %q", filter.Operator)
	}
	if operator == "like" || operator == "ilike" {
		return column + " " + operator + " " + b.parameter(textOf(filter.Value)) + "::text", nil
	}

	return column + " " + operator + " " + b.value(dataType, filter.Value), nil
}

// value binds a JSON value as a value of the column's type: a JSON array becomes a Postgres array for an array
// column, an object or array becomes json for a json column, and anything else is cast from its text.
func (b *builder) value(dataType string, raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "null" || trimmed == "" {
		return "null::" + dataType
	}
	if strings.HasSuffix(dataType, "[]") && strings.HasPrefix(trimmed, "[") {
		return fmt.Sprintf("array(select v::%s from jsonb_array_elements_text(%s::jsonb) v)::%s",
			strings.TrimSuffix(dataType, "[]"), b.parameter(trimmed), dataType)
	}
	if dataType == "json" || dataType == "jsonb" {
		return b.parameter(trimmed) + "::" + dataType
	}

	return b.parameter(textOf(raw)) + "::text::" + dataType
}

func (b *builder) orderBy(target *table, alias string, orders []Order) (string, error) {
	if len(orders) == 0 {
		return "", nil
	}

	terms := make([]string, 0, len(orders))
	for _, order := range orders {
		if _, ok := target.byName[order.Column]; !ok {
			return "", fmt.Errorf("unknown order column %q of %q", order.Column, target.name)
		}
		term := alias + "." + quoteIdentifier(order.Column)
		if order.Ascending {
			term += " asc"
		} else {
			term += " desc"
		}
		if order.NullsFirst != nil {
			if *order.NullsFirst {
				term += " nulls first"
			} else {
				term += " nulls last"
			}
		}
		terms = append(terms, term)
	}

	return " order by " + strings.Join(terms, ", "), nil
}

// parameter binds a value and returns its placeholder token. Fragments are built out of their final order (an
// embedding's filters appear both in its subquery and in the parent's exists condition), so tokens name the value
// and statement turns them into positional placeholders in the order the SQL text has them.
func (b *builder) parameter(value any) string {
	b.parameters = append(b.parameters, value)

	return parameterTokenPrefix + strconv.Itoa(len(b.parameters)-1) + parameterTokenSuffix
}

// queryText answers the single text value of sql, or nil.
func (b *builder) queryText(ctx context.Context, sql string) (*string, error) {
	text, parameters := b.statement(sql)

	return db.SelectOne[*string](ctx, text, parameters...)
}

func (b *builder) exec(ctx context.Context, sql string) error {
	text, parameters := b.statement(sql)
	_, err := db.Exec(ctx, text, parameters...)

	return err
}

// statement is sql with its parameter tokens as "?" placeholders, and their values in the same order.
func (b *builder) statement(sql string) (string, []any) {
	var text strings.Builder
	var ordered []any
	rest := sql
	for {
		before, after, found := strings.Cut(rest, parameterTokenPrefix)
		text.WriteString(before)
		if !found {
			break
		}
		number, remainder, _ := strings.Cut(after, parameterTokenSuffix)
		index, _ := strconv.Atoi(number)
		text.WriteString("?")
		ordered = append(ordered, b.parameters[index])
		rest = remainder
	}

	return text.String(), ordered
}

func (b *builder) nextAlias() string {
	b.aliasCount++

	return "a" + strconv.Itoa(b.aliasCount)
}

// splitFilters separates the table's own filters from those on embedded tables ("embedded.column"), which go to
// the embedding with the prefix removed.
func splitFilters(filters []Filter) ([]Filter, map[string][]Filter) {
	var own []Filter
	embedded := make(map[string][]Filter)
	for _, filter := range filters {
		if prefix, column, isEmbedded := strings.Cut(filter.Column, "."); isEmbedded {
			filter.Column = column
			embedded[prefix] = append(embedded[prefix], filter)
			continue
		}
		own = append(own, filter)
	}

	return own, embedded
}

func topLevelOrders(orders []Order) []Order {
	return filterOrders(orders, func(order Order) bool { return order.ReferencedTable == "" })
}

// embeddedOrders are the orders of an embedded table, with its name taken off, for its own embedding.
func embeddedOrders(orders []Order, key string) []Order {
	var result []Order
	for _, order := range orders {
		if order.ReferencedTable == key {
			order.ReferencedTable = ""
			result = append(result, order)
		} else if rest, isNested := strings.CutPrefix(order.ReferencedTable, key+"."); isNested {
			order.ReferencedTable = rest
			result = append(result, order)
		}
	}

	return result
}

func filterOrders(orders []Order, keep func(Order) bool) []Order {
	var kept []Order
	for _, order := range orders {
		if keep(order) {
			kept = append(kept, order)
		}
	}

	return kept
}

func whereClause(conditions []string) string {
	if len(conditions) == 0 {
		return ""
	}

	return " where " + strings.Join(conditions, " and ")
}

func sortedKeys(values map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	return keys
}

// textOf is a JSON scalar as Postgres reads it from text: a string without its quotes, anything else as written.
func textOf(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}

	return strings.TrimSpace(string(raw))
}

// single turns an array answer into one object for .single() and .maybeSingle(), with PostgREST's errors.
func single(result Result, mode string) Result {
	if mode == "" || result.Error != nil {
		return result
	}

	var rows []json.RawMessage
	if err := json.Unmarshal(result.Data, &rows); err != nil {
		return failure(err)
	}
	switch {
	case len(rows) == 1:
		result.Data = rows[0]
	case len(rows) == 0 && mode == "maybe":
		result.Data = json.RawMessage("null")
	default:
		return Result{
			Data:   json.RawMessage("null"),
			Status: http.StatusNotAcceptable,
			Error: &Error{
				Code:    "PGRST116",
				Message: "JSON object requested, multiple (or no) rows returned",
				Details: fmt.Sprintf("The result contains %d rows", len(rows)),
			},
		}
	}

	return result
}

func requestFailure(format string, arguments ...any) Result {
	return requestFailureOf(fmt.Errorf(format, arguments...))
}

func requestFailureOf(err error) Result {
	return Result{Data: json.RawMessage("null"), Status: http.StatusBadRequest, Error: &Error{Code: "PGRST100", Message: err.Error()}}
}

// failure is a database error as PostgREST reported it: the SQLSTATE as the code, and the message a function raised.
func failure(err error) Result {
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) {
		return Result{Data: json.RawMessage("null"), Status: http.StatusInternalServerError, Error: &Error{Code: "PGRST000", Message: err.Error()}}
	}

	status := http.StatusBadRequest
	switch pgError.Code {
	// 23001: PostgreSQL 18 reports an ON DELETE RESTRICT refusal as restrict_violation, not 23503.
	case "23505", "23503", "23001":
		status = http.StatusConflict
	case "42501":
		status = http.StatusForbidden
	}

	return Result{
		Data:   json.RawMessage("null"),
		Status: status,
		Error:  &Error{Code: pgError.Code, Message: pgError.Message, Details: pgError.Detail, Hint: pgError.Hint},
	}
}
