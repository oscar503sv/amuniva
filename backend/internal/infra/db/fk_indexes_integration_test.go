//go:build integration

package db_test

import (
	"regexp"
	"strings"
	"testing"
)

// fkIndexExceptions documenta las FK a las que se concede explícitamente una
// excepción a DBT-007 (doc 03, defecto 24: «cada FK necesita índice de soporte
// salvo justificación»). Cada entrada debe justificar por qué el coste de
// escritura o el patrón de acceso hace innecesario el índice. Una entrada
// huérfana (constraint inexistente) rompe la prueba: hay que retirarla al
// eliminar la FK.
//
// Toda FK nueva sin índice debe añadir aquí su justificación.
var fkIndexExceptions = map[string]string{
	// space_id es opcional y la auditoría se consulta por actor o recurso.
	// Los espacios no se eliminan (ON DELETE RESTRICT), así que el borrado
	// masivo que justificaría el índice no ocurre.
	"audit_events.audit_events_space_id_fkey": "space_id opcional; consultas por actor/recurso y espacios sin borrado",
}

// Un índice parcial soporta una FK solo si su predicado excluye justo las
// filas con columnas FK nulas (la FK no aplica a esas filas), es decir, una
// conjunción de términos `<columna> IS NOT NULL` sobre columnas FK anulables.
// Cualquier otro predicado parcial requiere excepción documentada.
var fkNotNullTerm = regexp.MustCompile(`^\(?([a-z_][a-z0-9_]*) IS NOT NULL\)?$`)

func TestForeignKeySupportingIndexes(t *testing.T) {
	conn := connect(t, "DB_TEST_MIGRATE_URL")

	type foreignKey struct {
		table   string
		name    string
		columns []string
		notNull []bool
		attnums []int16
	}

	fkRows, err := conn.Query(t.Context(), `
		SELECT c.relname AS table_name,
		       con.conname,
		       (SELECT array_agg(a.attname ORDER BY k)
		        FROM unnest(con.conkey) WITH ORDINALITY AS u(attnum, k)
		        JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = u.attnum) AS fk_columns,
		       (SELECT array_agg(a.attnotnull ORDER BY k)
		        FROM unnest(con.conkey) WITH ORDINALITY AS u(attnum, k)
		        JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = u.attnum) AS fk_notnull,
		       con.conkey::int2[] AS fk_attnums
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'amuniva' AND con.contype = 'f'
		ORDER BY c.relname, con.conname`)
	if err != nil {
		t.Fatal(err)
	}
	keys := make(map[string]foreignKey)
	for fkRows.Next() {
		var k foreignKey
		if err := fkRows.Scan(&k.table, &k.name, &k.columns, &k.notNull, &k.attnums); err != nil {
			t.Fatal(err)
		}
		keys[k.table+"."+k.name] = k
	}
	if err := fkRows.Err(); err != nil {
		t.Fatal(err)
	}
	fkRows.Close()
	if len(keys) == 0 {
		t.Fatal("no hay FK en el schema amuniva: ¿está migrada la base de pruebas?")
	}

	type supportIndex struct {
		name       string
		keyAttnums []int16
		predicate  *string
	}
	idxRows, err := conn.Query(t.Context(), `
		SELECT t.relname AS table_name,
		       i.relname AS index_name,
		       (SELECT array_agg(a ORDER BY o)
		        FROM unnest(x.indkey::int2[]) WITH ORDINALITY AS u(a, o)
		        WHERE o <= x.indnkeyatts) AS key_attnums,
		       pg_get_expr(x.indpred, x.indrelid) AS predicate
		FROM pg_index x
		JOIN pg_class i ON i.oid = x.indexrelid
		JOIN pg_class t ON t.oid = x.indrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = 'amuniva'`)
	if err != nil {
		t.Fatal(err)
	}
	defer idxRows.Close()
	indexes := make(map[string][]supportIndex)
	for idxRows.Next() {
		var table string
		var ix supportIndex
		if err := idxRows.Scan(&table, &ix.name, &ix.keyAttnums, &ix.predicate); err != nil {
			t.Fatal(err)
		}
		indexes[table] = append(indexes[table], ix)
	}
	if err := idxRows.Err(); err != nil {
		t.Fatal(err)
	}

	// Un índice parcial es aceptable solo si su predicado es una conjunción de
	// `<col> IS NOT NULL` sobre columnas FK anulables: las filas excluidas no
	// activan la FK.
	partialAcceptable := func(k foreignKey, predicate *string) bool {
		if predicate == nil {
			return true
		}
		for _, term := range strings.Split(*predicate, " AND ") {
			m := fkNotNullTerm.FindStringSubmatch(strings.TrimSpace(term))
			if m == nil {
				return false
			}
			pos := -1
			for i, name := range k.columns {
				if name == m[1] {
					pos = i
					break
				}
			}
			if pos < 0 || k.notNull[pos] {
				return false
			}
		}
		return true
	}

	for key, k := range keys {
		support, bestLen := "", 0
		for _, ix := range indexes[k.table] {
			// Coincidencia de prefijo: las primeras N columnas llave del índice
			// (sin INCLUDE ni expresiones) coinciden con las primeras N
			// columnas de la FK, en el mismo orden.
			n := 0
			for n < len(ix.keyAttnums) && n < len(k.attnums) && ix.keyAttnums[n] != 0 {
				if ix.keyAttnums[n] != k.attnums[n] {
					break
				}
				n++
			}
			if n == 0 || n <= bestLen || !partialAcceptable(k, ix.predicate) {
				continue
			}
			support, bestLen = ix.name, n
		}
		if support == "" {
			if reason, ok := fkIndexExceptions[key]; ok {
				t.Logf("FK %s sin índice de soporte (excepción documentada): %s", key, reason)
				continue
			}
			t.Errorf("DBT-007: la FK %s no tiene índice de soporte (columnas líderes: %v)", key, k.columns)
		}
	}

	// Las excepciones huérfanas rompen la prueba: documentación viva.
	for key := range fkIndexExceptions {
		if _, ok := keys[key]; !ok {
			t.Errorf("excepción huérfana de DBT-007: la FK %s no existe", key)
		}
	}
}
