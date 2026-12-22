package generator

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
)

func sqlLiteral(value any, dialect SQLDialect) string {
	switch v := value.(type) {
	case nil:
		return "NULL"
	case bool:
		if dialect == SQLite {
			if v {
				return "1"
			}
			return "0"
		}
		return strings.ToUpper(strconv.FormatBool(v))
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		text := strings.ReplaceAll(fmt.Sprint(v), "'", "''")
		if dialect == MySQL {
			// @NOTE: Only MySQL treats a backslash inside a string as special.
			text = strings.ReplaceAll(text, `\`, `\\`)
		}
		return "'" + text + "'"
	}
}

/*
!

	@INFO:

	SQL answers "unknown" when it compares with NULL, and a CHECK lets
	"unknown" pass. Our rules are only ever true or false, so comparisons on
	nullable columns are forced to be one of those two.
*/
func sqlRule(e *ontology.Expr, dialect SQLDialect) string {
	switch e.Kind {
	case ontology.ExprAnd, ontology.ExprOr:
		word := " AND "
		if e.Kind == ontology.ExprOr {
			word = " OR "
		}
		parts := make([]string, 0, len(e.Args))
		for _, arg := range e.Args {
			parts = append(parts, sqlRule(arg, dialect))
		}
		return "(" + strings.Join(parts, word) + ")"
	case ontology.ExprNot:
		return "NOT (" + sqlRule(e.Args[0], dialect) + ")"
	case ontology.ExprIsNull:
		return sqlOperand(e.Args[0], dialect) + " IS NULL"
	}

	left, right := sqlOperand(e.Args[0], dialect), sqlOperand(e.Args[1], dialect)
	op := map[string]string{"==": "=", "!=": "<>"}[e.Op]
	if op == "" {
		op = e.Op
	}
	plain := left + " " + op + " " + right

	leftNull, rightNull := e.Args[0].Type.Nullable, e.Args[1].Type.Nullable
	switch {
	case !leftNull && !rightNull:
		return plain
	case leftNull && rightNull && (e.Op == "==" || e.Op == "!="):
		same := map[SQLDialect]string{
			PostgreSQL: left + " IS NOT DISTINCT FROM " + right,
			MySQL:      left + " <=> " + right,
			SQLite:     left + " IS " + right,
		}[dialect]
		if e.Op == "!=" {
			return "NOT (" + same + ")"
		}
		return same
	default:
		// @HINT: null != 'x' is true; every other comparison with null is false.
		return fmt.Sprintf("COALESCE(%s, %s)", plain, sqlLiteral(e.Op == "!=", dialect))
	}
}

func sqlOperand(e *ontology.Expr, dialect SQLDialect) string {
	if e.Kind == ontology.ExprLiteral {
		return sqlLiteral(e.Value, dialect)
	}
	return quoteIdentifier(ontology.NormalizeIdentifier(e.Field), dialect)
}
