// Package codegen 从数据库表结构生成 Go 实体代码。
//
// 支持 MySQL / PostgreSQL / SQLite，生成 gbatis struct tag 与 TableName 方法。
package codegen

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gitee.com/gbatis/gbatis/v2/dialect"
	"gitee.com/gbatis/gbatis/v2/engine"
)



// ColumnInfo 描述数据库中的一列。
type ColumnInfo struct {
	Name       string // 列名
	Type       string // 数据库类型（原生）
	Nullable   bool
	Default    string
	HasDefault bool
	PrimaryKey bool
	AutoIncr   bool
	Comment    string
	Length     int
}

// TableInfo 描述数据库中的一张表。
type TableInfo struct {
	Name    string
	Comment string
	Columns []ColumnInfo
}

// GeneratorConfig 是代码生成配置。
type Config struct {
	// Package 生成文件的包名。
	Package string
	// StructPrefix 结构体名前缀。
	StructPrefix string
	// StructSuffix 结构体名后缀。
	StructSuffix string
	// OutputDir 输出目录。
	OutputDir string
	// IncludeTables 只生成这些表（空表示全部）。
	IncludeTables []string
	// ExcludeTables 排除这些表。
	ExcludeTables []string
	// TagName 结构体标签名，默认 gbatis。
	TagName string
}

// Generator 从数据库表结构生成 Go 实体代码。
type Generator struct {
	eng    *engine.Engine
	cfg    Config
}

// NewGenerator 创建代码生成器。
func NewGenerator(e *engine.Engine, cfg Config) *Generator {
	if cfg.TagName == "" {
		cfg.TagName = "gbatis"
	}
	return &Generator{eng: e, cfg: cfg}
}

// Tables 读取数据库中的表结构。
func (g *Generator) Tables(ctx context.Context) ([]TableInfo, error) {
	switch g.eng.Dialect().(type) {
	case dialect.PostgresDialect:
		return g.tablesPostgres(ctx)
	case dialect.SQLiteDialect:
		return g.tablesSQLite(ctx)
	default:
		return g.tablesMySQL(ctx)
	}
}

// tablesMySQL 读取 MySQL 表结构。
func (g *Generator) tablesMySQL(ctx context.Context) ([]TableInfo, error) {
	const q = `SELECT TABLE_NAME, TABLE_COMMENT, COLUMN_NAME, DATA_TYPE, IS_NULLABLE,
		COLUMN_DEFAULT, COLUMN_KEY, EXTRA, COLUMN_COMMENT, CHARACTER_MAXIMUM_LENGTH
		FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() ORDER BY TABLE_NAME, ORDINAL_POSITION`
	rows, err := g.eng.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("gbatis: 读取表结构失败: %w", err)
	}
	defer rows.Close()

	var out []TableInfo
	idx := map[string]int{}
	for rows.Next() {
		var t, tc, col, dtype, nullable, def, key, extra, comment string
		var maxLen sqlNullInt64
		if err := rows.Scan(&t, &tc, &col, &dtype, &nullable, &def, &key, &extra, &comment, &maxLen); err != nil {
			return nil, fmt.Errorf("gbatis: 扫描表结构失败: %w", err)
		}
		i, ok := idx[t]
		if !ok {
			out = append(out, TableInfo{Name: t, Comment: tc})
			i = len(out) - 1
			idx[t] = i
		}
		out[i].Columns = append(out[i].Columns, ColumnInfo{
			Name:       col,
			Type:       dtype,
			Nullable:   strings.EqualFold(nullable, "YES"),
			Default:    def,
			HasDefault: def != "",
			PrimaryKey: key == "PRI",
			AutoIncr:   strings.Contains(strings.ToLower(extra), "auto_increment"),
			Comment:    comment,
			Length:     int(maxLen.Int64),
		})
	}
	return out, rows.Err()
}

// tablesPostgres 读取 PostgreSQL 表结构。
func (g *Generator) tablesPostgres(ctx context.Context) ([]TableInfo, error) {
	const q = `SELECT c.table_name, c.column_name, c.data_type, c.is_nullable,
		c.column_default, c.is_generated, c.character_maximum_length,
		(SELECT pgd.description FROM pg_description pgd
		 JOIN pg_class pc ON pc.oid = pgd.objoid
		 JOIN pg_attribute pa ON pa.attrelid = pc.oid AND pa.attnum = pgd.objsubid
		 WHERE pc.relname = c.table_name AND pa.attname = c.column_name) AS comment
		FROM information_schema.columns c
		WHERE c.table_schema = 'public' ORDER BY c.table_name, c.ordinal_position`
	rows, err := g.eng.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("gbatis: 读取表结构失败: %w", err)
	}
	defer rows.Close()

	var out []TableInfo
	idx := map[string]int{}
	for rows.Next() {
		var t, col, dtype, nullable, def, gen, comment string
		var maxLen sqlNullInt64
		if err := rows.Scan(&t, &col, &dtype, &nullable, &def, &gen, &maxLen, &comment); err != nil {
			return nil, fmt.Errorf("gbatis: 扫描表结构失败: %w", err)
		}
		i, ok := idx[t]
		if !ok {
			out = append(out, TableInfo{Name: t})
			i = len(out) - 1
			idx[t] = i
		}
		out[i].Columns = append(out[i].Columns, ColumnInfo{
			Name:       col,
			Type:       dtype,
			Nullable:   strings.EqualFold(nullable, "YES"),
			Default:    def,
			HasDefault: def != "",
			AutoIncr:   strings.Contains(strings.ToLower(gen), "always") || strings.Contains(def, "nextval"),
			Length:     int(maxLen.Int64),
			Comment:    comment,
		})
	}
	return out, rows.Err()
}

// tablesSQLite 读取 SQLite 表结构。
func (g *Generator) tablesSQLite(ctx context.Context) ([]TableInfo, error) {
	rows, err := g.eng.QueryContext(ctx,
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("gbatis: 读取表清单失败: %w", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 读取建表 SQL 以识别 AUTOINCREMENT（PRAGMA table_info 不返回该信息）
	sqls := map[string]string{}
	srows, err := g.eng.QueryContext(ctx,
		"SELECT name, sql FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err == nil {
		for srows.Next() {
			var n, sq string
			if err := srows.Scan(&n, &sq); err == nil {
				sqls[n] = sq
			}
		}
		srows.Close()
	}

	var out []TableInfo
	for _, name := range names {
		info := TableInfo{Name: name}
		cr, err := g.eng.QueryContext(ctx, "PRAGMA table_info("+quoteIdent(name)+")")
		if err != nil {
			return nil, fmt.Errorf("gbatis: 读取列信息失败: %w", err)
		}
		for cr.Next() {
			var cid int
			var cname, ctype string
			var notnull sqlNullInt64
			var dflt sqlNullString
			var pk int
			if err := cr.Scan(&cid, &cname, &ctype, &notnull, &dflt, &pk); err != nil {
				cr.Close()
				return nil, err
			}
			ci := ColumnInfo{
				Name:       cname,
				Type:       ctype,
				Nullable:   notnull.Int64 == 0,
				Default:    dflt.String,
				HasDefault: dflt.Valid,
				PrimaryKey: pk > 0,
			}
			if pk > 0 && strings.Contains(strings.ToUpper(sqls[name]), "AUTOINCREMENT") {
				ci.AutoIncr = true
			}
			info.Columns = append(info.Columns, ci)
		}
		cr.Close()
		out = append(out, info)
	}
	return out, nil
}

// Generate 生成实体代码，返回「文件名 → 代码内容」。
func (g *Generator) Generate(ctx context.Context) (map[string]string, error) {
	tables, err := g.Tables(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, t := range tables {
		if !g.shouldGenerate(t.Name) {
			continue
		}
		code := g.renderTable(t)
		out[g.fileName(t.Name)] = code
	}
	return out, nil
}

// shouldGenerate 判断表是否需要生成。
func (g *Generator) shouldGenerate(name string) bool {
	for _, e := range g.cfg.ExcludeTables {
		if strings.EqualFold(e, name) {
			return false
		}
	}
	if len(g.cfg.IncludeTables) == 0 {
		return true
	}
	for _, i := range g.cfg.IncludeTables {
		if strings.EqualFold(i, name) {
			return true
		}
	}
	return false
}

// fileName 生成文件名。
func (g *Generator) fileName(table string) string {
	return camelCase(table) + ".go"
}

// renderTable 渲染单个表的实体代码。
func (g *Generator) renderTable(t TableInfo) string {
	var b strings.Builder
	structName := g.cfg.StructPrefix + camelCase(t.Name) + g.cfg.StructSuffix

	b.WriteString("// Code generated by gbatis generator. DO NOT EDIT.\n\n")
	b.WriteString("package " + g.cfg.Package + "\n\n")
	if t.Comment != "" {
		b.WriteString("// " + t.Comment + "\n")
	}
	b.WriteString("type " + structName + " struct {\n")

	for _, c := range t.Columns {
		fieldName := camelCase(c.Name)
		if fieldName == "" {
			continue
		}
		goType, tag := g.columnField(c)
		b.WriteString("\t" + fieldName + " " + goType + " `" + tag + "`\n")
	}
	b.WriteString("}\n")

	// 表名方法（避免默认推导不一致时出错）
	b.WriteString("\n// TableName 返回表名。\n")
	b.WriteString("func (" + lowerFirst(structName) + " *" + structName + ") TableName() string {\n")
	b.WriteString("\treturn \"" + t.Name + "\"\n")
	b.WriteString("}\n")

	return b.String()
}

// columnField 推导字段的 Go 类型与标签。
func (g *Generator) columnField(c ColumnInfo) (string, string) {
	goType, sizeTag := goTypeOf(c.Type, c.Length)

	parts := []string{"column:" + c.Name}
	if c.PrimaryKey {
		parts = append(parts, "primaryKey")
		if c.AutoIncr {
			parts = append(parts, "autoIncrement")
		}
	}
	if !c.Nullable {
		parts = append(parts, "notNull")
	}
	if sizeTag != "" {
		parts = append(parts, sizeTag)
	}
	if c.HasDefault && c.Default != "" {
		parts = append(parts, "default:"+c.Default)
	}
	if c.Comment != "" {
		parts = append(parts, "comment:"+c.Comment)
	}
	return goType, g.cfg.TagName + `:"` + strings.Join(parts, ";") + `"`
}

// goTypeOf 把数据库类型映射为 Go 类型。
func goTypeOf(dbType string, length int) (string, string) {
	t := strings.ToLower(dbType)
	sizeTag := ""
	switch {
	case strings.Contains(t, "tinyint"), strings.Contains(t, "smallint"):
		return "int32", sizeTag
	case strings.Contains(t, "bigint"), strings.Contains(t, "int"), strings.Contains(t, "serial"):
		return "int64", sizeTag
	case strings.Contains(t, "bool"), strings.Contains(t, "bit"):
		return "bool", sizeTag
	case strings.Contains(t, "decimal"), strings.Contains(t, "numeric"):
		return "float64", sizeTag
	case strings.Contains(t, "float"), strings.Contains(t, "double"), strings.Contains(t, "real"):
		return "float64", sizeTag
	case strings.Contains(t, "timestamp"), strings.Contains(t, "datetime"), strings.Contains(t, "date"):
		return "time.Time", sizeTag
	case strings.Contains(t, "json"):
		return "string", sizeTag
	case strings.Contains(t, "blob"), strings.Contains(t, "bytea"):
		return "[]byte", sizeTag
	case strings.Contains(t, "text"), strings.Contains(t, "jsonb"):
		return "string", sizeTag
	case strings.Contains(t, "char"), strings.Contains(t, "varchar"):
		if length > 0 {
			sizeTag = "size:" + strconv.Itoa(length)
		}
		return "string", sizeTag
	default:
		return "string", sizeTag
	}
}

// commonInitialisms 是 Go 社区约定的缩写词，生成时保留全大写。
var commonInitialisms = map[string]bool{
	"id": true, "url": true, "api": true, "http": true, "https": true,
	"json": true, "xml": true, "sql": true, "uuid": true, "ip": true,
	"db": true, "uri": true, "cpu": true, "gpu": true, "acl": true,
	"css": true, "dns": true, "html": true, "ssl": true, "tls": true,
}

// camelCase 把下划线/连字符风格转为驼峰，常见缩写保留全大写（id → ID）。
func camelCase(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(capitalizeWord(parts[0]))
	for _, p := range parts[1:] {
		if p == "" {
			continue
		}
		b.WriteString(capitalizeWord(p))
	}
	return b.String()
}

// capitalizeWord 首字母大写，缩写词整体大写。
func capitalizeWord(w string) string {
	if w == "" {
		return w
	}
	lower := strings.ToLower(w)
	if commonInitialisms[lower] {
		return strings.ToUpper(lower)
	}
	return strings.ToUpper(w[:1]) + w[1:]
}

// lowerFirst 把首字母转小写。
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// quoteIdent 给标识符加引号。
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// sqlNullInt64 是可空的整型，用于扫描数据库元数据。
type sqlNullInt64 struct {
	Int64 int64
	Valid bool
}

// Scan 实现 sql.Scanner。
func (n *sqlNullInt64) Scan(v any) error {
	switch t := v.(type) {
	case nil:
		n.Int64, n.Valid = 0, false
	case int64:
		n.Int64, n.Valid = t, true
	case int:
		n.Int64, n.Valid = int64(t), true
	case float64:
		n.Int64, n.Valid = int64(t), true
	case []byte:
		i, err := strconv.ParseInt(string(t), 10, 64)
		if err != nil {
			return err
		}
		n.Int64, n.Valid = i, true
	case string:
		i, err := strconv.ParseInt(t, 10, 64)
		if err != nil {
			return err
		}
		n.Int64, n.Valid = i, true
	default:
		return fmt.Errorf("无法扫描为整数: %T", v)
	}
	return nil
}

// sqlNullString 是可空的字符串。
type sqlNullString struct {
	String string
	Valid  bool
}

// Scan 实现 sql.Scanner。
func (s *sqlNullString) Scan(v any) error {
	switch t := v.(type) {
	case nil:
		s.String, s.Valid = "", false
	case string:
		s.String, s.Valid = t, true
	case []byte:
		s.String, s.Valid = string(t), true
	default:
		return fmt.Errorf("无法扫描为字符串: %T", v)
	}
	return nil
}

// SortedTableNames 返回排序后的表名，便于稳定输出。
func SortedTableNames(tables []TableInfo) []string {
	out := make([]string, 0, len(tables))
	for _, t := range tables {
		out = append(out, t.Name)
	}
	sort.Strings(out)
	return out
}

// DialectFor 按数据库名返回对应方言（覆盖 MySQL / PostgreSQL / SQLite）。
func DialectFor(name string) (dialect.Dialect, error) {
	switch name {
	case "mysql", "oceanbase", "tidb":
		return dialect.MySQLDialect{}, nil
	case "postgres", "pgx", "pq", "kingbase", "opengauss":
		return dialect.PostgresDialect{}, nil
	case "sqlite", "sqlite3":
		return dialect.SQLiteDialect{}, nil
	case "clickhouse":
		return nil, fmt.Errorf("gbatis-codegen: 请改用 gbatis-driver 的 clickhouse 方言")
	}
	return nil, fmt.Errorf("gbatis-codegen: 不支持的数据库 %q", name)
}
