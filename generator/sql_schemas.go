package generator

import (
	"fmt"
	"strings"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
)

type SQLDialect string

const (
	PostgreSQL SQLDialect = "postgres"
	SQLite     SQLDialect = "sqlite"
	MySQL      SQLDialect = "mysql"
)

func GenerateSQL(
	ontologyName string,
	o *ontology.Ontology,
	dialect SQLDialect,
) string {
	var b strings.Builder

	// @HINT: A name on several lines would escape the `--` comment.
	title := ontology.CapitalizeWordsManual(strings.ToLower(ontologyName))
	fmt.Fprintf(&b, "-- %s Ontology SQL\n-- Dialect: %s\n\n", title, dialect)

	if dialect == SQLite {
		// @NOTE: SQLite ignores foreign keys unless each connection turns them on.
		b.WriteString("PRAGMA foreign_keys = ON;\n\n")
	}

	entityNames := ontology.SortedKeys(o.Entities)

	// @HINT: Base tables.
	for _, name := range entityNames {
		writeEntityTable(&b, o, o.Entities[name], dialect)
		b.WriteString("\n")
	}

	// @HINT: Junction tables.
	for _, link := range o.Links {
		if link.Kind == ontology.ManyToMany {
			writeJunctionTable(&b, o, link, dialect)
			b.WriteString("\n")
		}
	}

	/*!
	  @HINT:

	  Foreign keys come last, once every table exists: entities refer to each
	  other in cycles, so no order of CREATE TABLE statements would do.
	  SQLite can not add them later, but it does accept forward references.
	*/
	if dialect != SQLite {
		for _, link := range o.Links {
			if link.ForeignKey == "" {
				continue
			}
			table := ontology.NormalizeIdentifier(link.Owner)
			fmt.Fprintf(
				&b,
				"ALTER TABLE %s ADD CONSTRAINT %s %s;\n",
				quoteIdentifier(table, dialect),
				quoteIdentifier(ontology.JoinIdentifier("fk", table, link.ForeignKey), dialect),
				foreignKey(link, dialect),
			)
		}
	}

	return b.String()
}

func foreignKey(link *ontology.Link, dialect SQLDialect) string {
	clause := fmt.Sprintf(
		"FOREIGN KEY (%s) REFERENCES %s (%s)",
		quoteIdentifier(link.ForeignKey, dialect),
		quoteIdentifier(ontology.NormalizeIdentifier(link.Target), dialect),
		quoteIdentifier("id", dialect),
	)
	if link.Circular && dialect != MySQL {
		clause += " DEFERRABLE INITIALLY DEFERRED"
	}
	return clause
}

func writeEntityTable(
	b *strings.Builder,
	o *ontology.Ontology,
	entity *ontology.Entity,
	dialect SQLDialect,
) {
	table := ontology.NormalizeIdentifier(entity.Name)
	characteristic := o.Characteristics[entity.Name]

	var lines, indexes []string

	if entity.Property("id") == nil {
		lines = append(lines, fmt.Sprintf("%s %s NOT NULL", quoteIdentifier("id", dialect), idType(o, entity.Name, dialect)))
	}

	unique := func(column string) {
		indexes = append(indexes, fmt.Sprintf(
			"CREATE UNIQUE INDEX %s ON %s (%s);",
			quoteIdentifier(ontology.JoinIdentifier(table, column, "uk"), dialect),
			quoteIdentifier(table, dialect),
			quoteIdentifier(column, dialect),
		))
	}

	var checks []string
	for i := range entity.Properties {
		property := &entity.Properties[i]
		lines = append(lines, propertyColumn(entity, property, o, dialect))
		checks = append(checks, propertyChecks(table, property, o, dialect)...)

		// @INFO: The primary key is unique already.
		if property.Unique && property.Name != "id" {
			unique(ontology.NormalizeIdentifier(property.Name))
		}
	}

	// @HINT: Singular relationships become FK columns.
	for _, link := range o.Links {
		if link.Owner != entity.Name || link.ForeignKey == "" {
			continue
		}
		null := "NOT NULL"
		if link.Nullable {
			null = "NULL"
		}
		lines = append(lines, fmt.Sprintf(
			"%s %s %s",
			quoteIdentifier(link.ForeignKey, dialect),
			idType(o, link.Target, dialect),
			null,
		))
		if link.Kind == ontology.OneToOne {
			unique(link.ForeignKey)
		}
	}

	if characteristic != nil {
		for _, rule := range characteristic.Uniqueness {
			columns, statement := conditionalUnique(table, rule, o, entity, dialect)
			lines = append(lines, columns...)
			indexes = append(indexes, statement)
		}
	}

	lines = append(lines, "PRIMARY KEY ("+quoteIdentifier("id", dialect)+")")
	lines = append(lines, checks...)

	if characteristic != nil {
		for _, rule := range characteristic.Invariants {
			lines = append(lines, checkConstraint(
				ontology.JoinIdentifier("ck", table, rule.Name),
				sqlRule(rule.Expr, dialect),
				dialect,
			))
		}
	}

	if dialect == SQLite {
		for _, link := range o.Links {
			if link.Owner == entity.Name && link.ForeignKey != "" {
				lines = append(lines, foreignKey(link, dialect))
			}
		}
	}

	fmt.Fprintf(
		b,
		"CREATE TABLE %s (\n    %s\n);\n",
		quoteIdentifier(table, dialect),
		strings.Join(lines, ",\n    "),
	)

	// @HINT: Unique constraints.
	for _, index := range indexes {
		b.WriteString(index + "\n")
	}
}

/*
!

	@HINT:

	"A rider entity has at most one OPEN assignment" is a unique index over a part
	of the table. MySQL has no such index, but it does ignore NULL in unique
	indexes; so there the key is copied to a generated column, which is NULL
	for the rows that the rule is not about.
*/
func conditionalUnique(
	table string,
	rule ontology.UniquenessRule,
	o *ontology.Ontology,
	entity *ontology.Entity,
	dialect SQLDialect,
) (columns []string, statement string) {
	keys := rule.Columns
	where := ""

	if rule.When != nil {
		condition := sqlRule(rule.When.Expr, dialect)
		if dialect == MySQL {
			keys = nil
			for _, column := range rule.Columns {
				generated := ontology.JoinIdentifier(rule.Name, column)
				columns = append(columns, fmt.Sprintf(
					"%s %s GENERATED ALWAYS AS (CASE WHEN %s THEN %s END) VIRTUAL",
					quoteIdentifier(generated, dialect),
					columnType(o, entity, column, dialect),
					condition,
					quoteIdentifier(column, dialect),
				))
				keys = append(keys, generated)
			}
		} else {
			where = " WHERE " + condition
		}
	}

	quoted := make([]string, 0, len(keys))
	for _, key := range keys {
		quoted = append(quoted, quoteIdentifier(key, dialect))
	}
	return columns, fmt.Sprintf(
		"CREATE UNIQUE INDEX %s ON %s (%s)%s;",
		quoteIdentifier(ontology.JoinIdentifier(table, rule.Name, "uk"), dialect),
		quoteIdentifier(table, dialect),
		strings.Join(quoted, ", "),
		where,
	)
}

func columnType(o *ontology.Ontology, entity *ontology.Entity, column string, dialect SQLDialect) string {
	for i := range entity.Properties {
		if ontology.NormalizeIdentifier(entity.Properties[i].Name) == column {
			return sqlType(&entity.Properties[i], o, dialect)
		}
	}
	for _, link := range o.Links {
		if link.Owner == entity.Name && link.ForeignKey == column {
			return idType(o, link.Target, dialect)
		}
	}
	return "TEXT"
}

func writeJunctionTable(
	b *strings.Builder,
	o *ontology.Ontology,
	link *ontology.Link,
	dialect SQLDialect,
) {
	sourceTable := ontology.NormalizeIdentifier(link.Owner)
	targetTable := ontology.NormalizeIdentifier(link.Target)

	sourceColumn := ontology.LimitIdentifier(sourceTable + "_id")
	targetColumn := ontology.LimitIdentifier(targetTable + "_id")
	if sourceColumn == targetColumn {
		// @HINT: An entity related to itself, e.g. Person -- knows --> Person.
		targetColumn = ontology.LimitIdentifier(ontology.JoinIdentifier(link.Name, link.Target) + "_id")
	}

	reference := func(column, table string) string {
		return fmt.Sprintf(
			"FOREIGN KEY (%s) REFERENCES %s (%s)",
			quoteIdentifier(column, dialect),
			quoteIdentifier(table, dialect),
			quoteIdentifier("id", dialect),
		)
	}

	fmt.Fprintf(
		b,
		"CREATE TABLE %s (\n    %s\n);\n",
		quoteIdentifier(link.Junction, dialect),
		strings.Join([]string{
			fmt.Sprintf("%s %s NOT NULL", quoteIdentifier(sourceColumn, dialect), idType(o, link.Owner, dialect)),
			fmt.Sprintf("%s %s NOT NULL", quoteIdentifier(targetColumn, dialect), idType(o, link.Target, dialect)),
			fmt.Sprintf("PRIMARY KEY (%s, %s)", quoteIdentifier(sourceColumn, dialect), quoteIdentifier(targetColumn, dialect)),
			reference(sourceColumn, sourceTable),
			reference(targetColumn, targetTable),
		}, ",\n    "),
	)
}

func propertyColumn(
	entity *ontology.Entity,
	property *ontology.Property,
	o *ontology.Ontology,
	dialect SQLDialect,
) string {
	column := quoteIdentifier(ontology.NormalizeIdentifier(property.Name), dialect) +
		" " + sqlType(property, o, dialect)

	fieldType := o.EntityFieldType(entity, property)
	switch {
	case property.Name == "id" || !fieldType.Nullable:
		column += " NOT NULL"
	case property.Nullable != nil:
		column += " NULL"
	}

	value := property.Default
	if c := o.Characteristics[entity.Name]; value == nil && c != nil && c.Lifecycle != nil && c.Lifecycle.Property == property.Name {
		value = &c.Lifecycle.Initial
	}
	// @INFO: MySQL does not allow literal defaults on JSON and TEXT columns.
	if value != nil && fieldType.Kind != ontology.KindOpaque && !(dialect == MySQL && sqlType(property, o, dialect) == "TEXT") {
		column += " DEFAULT " + sqlLiteral(defaultValue(fieldType, *value), dialect)
	}

	return column
}

func checkConstraint(name, condition string, dialect SQLDialect) string {
	return fmt.Sprintf("CONSTRAINT %s CHECK (%s)", quoteIdentifier(name, dialect), condition)
}

// @HINT: A CHECK passes on NULL, so optional columns need no special care.
func propertyChecks(
	table string,
	property *ontology.Property,
	o *ontology.Ontology,
	dialect SQLDialect,
) []string {
	name := ontology.NormalizeIdentifier(property.Name)
	column := quoteIdentifier(name, dialect)

	var checks []string
	add := func(kind, condition string) {
		checks = append(checks, checkConstraint(ontology.JoinIdentifier("ck", table, name, kind), condition, dialect))
	}

	if enum, isEnum := o.Enums[property.Type]; isEnum {
		values := make([]string, 0, len(enum.Values))
		for _, value := range enum.Values {
			values = append(values, sqlLiteral(value, dialect))
		}
		add("enum", fmt.Sprintf("%s IN (%s)", column, strings.Join(values, ", ")))
	}

	length := map[SQLDialect]string{PostgreSQL: "char_length", MySQL: "CHAR_LENGTH", SQLite: "length"}[dialect]

	for _, constraint := range property.Constraints {
		switch constraint.Kind {
		case ontology.ConstraintRegex:
			pattern, flags := ontology.RegexParts(constraint.Value)
			if condition := sqlPattern(column, pattern, strings.Contains(flags, "i"), dialect); condition != "" {
				add("regex", condition)
			}
		case ontology.ConstraintE164:
			if condition := sqlPattern(column, ontology.PatternE164, false, dialect); condition != "" {
				add("e164", condition)
			}
		case ontology.ConstraintJSON:
			if dialect == SQLite {
				add("json", fmt.Sprintf("json_valid(%s)", column))
			}
		case ontology.ConstraintMin:
			add("min", column+" >= "+constraint.Value)
		case ontology.ConstraintMax:
			add("max", column+" <= "+constraint.Value)
		case ontology.ConstraintMinLength:
			add("min_length", fmt.Sprintf("%s(%s) >= %s", length, column, constraint.Value))
		case ontology.ConstraintMaxLength:
			add("max_length", fmt.Sprintf("%s(%s) <= %s", length, column, constraint.Value))
		}
	}

	return checks
}

func sqlPattern(column, pattern string, ignoreCase bool, dialect SQLDialect) string {
	switch dialect {
	case PostgreSQL:
		if ignoreCase {
			return column + " ~* " + sqlLiteral(pattern, dialect)
		}
		return column + " ~ " + sqlLiteral(pattern, dialect)
	case MySQL:
		// @NOTE: MySQL follows the collation, which ignores case unless told not to.
		if ignoreCase {
			return column + " REGEXP " + sqlLiteral("(?i)"+pattern, dialect)
		}
		return column + " REGEXP " + sqlLiteral("(?-i)"+pattern, dialect)
	default:
		// @INFO: SQLite has no REGEXP function of its own; the rule stays in the OpenAPI file.
		return ""
	}
}

func sqlType(
	property *ontology.Property,
	o *ontology.Ontology,
	dialect SQLDialect,
) string {
	pick := func(postgres, mysql, sqlite string) string {
		switch dialect {
		case PostgreSQL:
			return postgres
		case MySQL:
			return mysql
		default:
			return sqlite
		}
	}

	if enum, isEnum := o.Enums[property.Type]; isEnum {
		size := 64
		for _, value := range enum.Values {
			size = max(size, len(value))
		}
		return pick("TEXT", fmt.Sprintf("VARCHAR(%d)", size), "TEXT")
	}

	typeName := strings.ToLower(property.Type)

	if _, isJSON := property.Constraint(ontology.ConstraintJSON); isJSON || typeName == "object" || typeName == "json" {
		return pick("JSONB", "JSON", "TEXT")
	}

	if value, exists := property.Constraint(ontology.ConstraintPrecision); exists {
		precision, scale, _ := ontology.ParsePrecision(value) // @INFO: Already checked by the parser.
		return fmt.Sprintf("%s(%d, %d)", pick("NUMERIC", "DECIMAL", "NUMERIC"), precision, scale)
	}

	switch typeName {
	case "uuid":
		return pick("UUID", "BINARY(16)", "TEXT") // @NOTE: For MySQL inserts use `UUID_TO_BIN(...)`
	case "datetime", "timestamp":
		// @NOTE: TIMESTAMP in MySQL ends in the year 2038 and drops fractions of a second.
		// @CHECK: https://en.wikipedia.org/wiki/Year_2038_problem
		return pick("TIMESTAMPTZ", "DATETIME(6)", "TEXT")
	case "date":
		return pick("DATE", "DATE", "TEXT")
	case "time":
		return pick("TIME", "TIME(6)", "TEXT")
	case "text":
		// @INFO: MySQL can not put a unique index on TEXT.
		if property.Unique {
			return pick("TEXT", "VARCHAR(255)", "TEXT")
		}
		return "TEXT"
	case "integer", "int", "int32":
		return "INTEGER"
	case "int64":
		return pick("BIGINT", "BIGINT", "INTEGER")
	case "float":
		return pick("REAL", "FLOAT", "REAL")
	case "double":
		return pick("DOUBLE PRECISION", "DOUBLE", "REAL")
	case "decimal", "number":
		return pick("NUMERIC", "DECIMAL(38, 10)", "NUMERIC")
	case "boolean", "bool":
		return pick("BOOLEAN", "TINYINT(1)", "INTEGER")
	default:
		size := 255
		if value, exists := property.Constraint(ontology.ConstraintMaxLength); exists {
			fmt.Sscanf(value, "%d", &size)
			if size > 16000 {
				return pick("TEXT", "LONGTEXT", "TEXT")
			}
		}
		return pick("TEXT", fmt.Sprintf("VARCHAR(%d)", max(size, 1)), "TEXT")
	}
}

// @HINT: Foreign keys must have the same type as the `id` they point to.
func idType(o *ontology.Ontology, entity string, dialect SQLDialect) string {
	if id := o.Entities[entity].Property("id"); id != nil {
		return sqlType(id, o, dialect)
	}
	return sqlType(&ontology.Property{Type: "uuid"}, o, dialect)
}

func quoteIdentifier(
	value string,
	dialect SQLDialect,
) string {
	switch dialect {
	case MySQL:
		return "`" + value + "`"

	default:
		return `"` + value + `"`
	}
}
