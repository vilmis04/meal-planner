// Package dataapi answers the queries the app's pages send (resources/js/utils/dataClient.ts) the way Supabase's
// PostgREST answered them, for the subset of its query language the app uses: selecting columns and embedding related
// tables by their foreign keys, filters, order, ranges, counts, single rows, updates, upserts, deletes and calls of
// database functions.
//
// Every query runs inside rls.AsUser or rls.AsService, as the `authenticated` or `service_role` database role: the
// tables' grants and row level security policies decide what a person may read and change, exactly as they did with
// Supabase. This package only builds the SQL; names are checked against the database's own catalog and every value
// is bound as a parameter.
package dataapi

import (
	"context"
	"fmt"
	"sync"

	"go.laravel.com/db"
)

type column struct {
	name     string
	dataType string
}

type table struct {
	name    string
	columns []column
	byName  map[string]column
}

type foreignKey struct {
	name       string
	table      string
	columns    []string
	refTable   string
	refColumns []string
	// The key's columns are also the referencing table's primary key or a unique key, so each referenced row has at
	// most one: PostgREST embeds such a one-to-one relationship as an object from either side.
	isUnique bool
}

type function struct {
	name       string
	argNames   []string
	argTypes   []string
	returnsSet bool
	returnType string
	// The return type is a row (a table or composite type), so a single call answers an object.
	returnsRow  bool
	returnsVoid bool
}

// schema is the public schema's tables, views, foreign keys and functions, read from the catalog once per process:
// the migrations are the only thing that changes it, and the app restarts after them.
type schema struct {
	tables      map[string]*table
	foreignKeys []foreignKey
	functions   map[string]function
}

var (
	loadedSchema *schema
	schemaMutex  sync.Mutex
)

func schemaOf(ctx context.Context) (*schema, error) {
	schemaMutex.Lock()
	defer schemaMutex.Unlock()
	if loadedSchema != nil {
		return loadedSchema, nil
	}

	loaded, err := readSchema(ctx)
	if err != nil {
		return nil, err
	}
	loadedSchema = loaded

	return loaded, nil
}

type columnRow struct {
	TableName  string `db:"table_name"`
	ColumnName string `db:"column_name"`
	DataType   string `db:"data_type"`
}

type foreignKeyRow struct {
	Name       string   `db:"name"`
	TableName  string   `db:"table_name"`
	Columns    []string `db:"columns"`
	RefTable   string   `db:"ref_table"`
	RefColumns []string `db:"ref_columns"`
	IsUnique   bool     `db:"is_unique"`
}

type functionRow struct {
	Name        string   `db:"name"`
	ArgNames    []string `db:"arg_names"`
	ArgTypes    []string `db:"arg_types"`
	ReturnsSet  bool     `db:"returns_set"`
	ReturnType  string   `db:"return_type"`
	ReturnsRow  bool     `db:"returns_row"`
	ReturnsVoid bool     `db:"returns_void"`
}

func readSchema(ctx context.Context) (*schema, error) {
	columns, err := db.Select[columnRow](ctx, `
		select c.relname::text as table_name, a.attname::text as column_name,
		       format_type(a.atttypid, a.atttypmod) as data_type
		from pg_attribute a
		join pg_class c on c.oid = a.attrelid
		join pg_namespace n on n.oid = c.relnamespace
		where n.nspname = 'public' and c.relkind in ('r', 'v', 'p', 'm') and a.attnum > 0 and not a.attisdropped
		order by c.relname, a.attnum`)
	if err != nil {
		return nil, fmt.Errorf("dataapi: read columns: %w", err)
	}

	foreignKeys, err := db.Select[foreignKeyRow](ctx, `
		select con.conname::text as name, src.relname::text as table_name, ref.relname::text as ref_table,
		       array(select a.attname::text from unnest(con.conkey) with ordinality k(attnum, position)
		             join pg_attribute a on a.attrelid = con.conrelid and a.attnum = k.attnum order by k.position) as columns,
		       array(select a.attname::text from unnest(con.confkey) with ordinality k(attnum, position)
		             join pg_attribute a on a.attrelid = con.confrelid and a.attnum = k.attnum order by k.position) as ref_columns,
		       exists(select 1 from pg_constraint u
		              where u.conrelid = con.conrelid and u.contype in ('p', 'u')
		                and (select array_agg(x order by x) from unnest(u.conkey) x)
		                  = (select array_agg(x order by x) from unnest(con.conkey) x)) as is_unique
		from pg_constraint con
		join pg_class src on src.oid = con.conrelid
		join pg_class ref on ref.oid = con.confrelid
		join pg_namespace srcn on srcn.oid = src.relnamespace
		join pg_namespace refn on refn.oid = ref.relnamespace
		where con.contype = 'f' and srcn.nspname = 'public' and refn.nspname = 'public'
		order by con.conname`)
	if err != nil {
		return nil, fmt.Errorf("dataapi: read foreign keys: %w", err)
	}

	functions, err := db.Select[functionRow](ctx, `
		select p.proname::text as name,
		       coalesce(array(select coalesce(p.proargnames[i], '') from generate_series(1, p.pronargs) i
		                      where coalesce(p.proargmodes[i], 'i') in ('i', 'b', 'v')), '{}') as arg_names,
		       coalesce(array(select format_type(t, null) from unnest(p.proargtypes) t), '{}') as arg_types,
		       p.proretset as returns_set,
		       format_type(p.prorettype, null) as return_type,
		       (rt.typtype = 'c' or p.prorettype = 'record'::regtype) as returns_row,
		       p.prorettype = 'void'::regtype as returns_void
		from pg_proc p
		join pg_namespace n on n.oid = p.pronamespace
		join pg_type rt on rt.oid = p.prorettype
		where n.nspname = 'public' and p.prokind = 'f'`)
	if err != nil {
		return nil, fmt.Errorf("dataapi: read functions: %w", err)
	}

	loaded := &schema{tables: make(map[string]*table), functions: make(map[string]function)}
	for _, row := range columns {
		current, ok := loaded.tables[row.TableName]
		if !ok {
			current = &table{name: row.TableName, byName: make(map[string]column)}
			loaded.tables[row.TableName] = current
		}
		entry := column{name: row.ColumnName, dataType: row.DataType}
		current.columns = append(current.columns, entry)
		current.byName[row.ColumnName] = entry
	}
	for _, row := range foreignKeys {
		loaded.foreignKeys = append(loaded.foreignKeys, foreignKey{
			name: row.Name, table: row.TableName, columns: row.Columns, refTable: row.RefTable, refColumns: row.RefColumns,
			isUnique: row.IsUnique,
		})
	}
	for _, row := range functions {
		// Overloads are not used by the app; the API addresses a function by its name only, as PostgREST did...
		loaded.functions[row.Name] = function{
			name: row.Name, argNames: row.ArgNames, argTypes: row.ArgTypes, returnsSet: row.ReturnsSet,
			returnType: row.ReturnType, returnsRow: row.ReturnsRow, returnsVoid: row.ReturnsVoid,
		}
	}

	return loaded, nil
}
